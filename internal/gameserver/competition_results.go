package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"rf4server/internal/i18n"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

type competitionStanding = store.CompetitionStanding
type competitionMatchResults = store.CompetitionMatchResults

type competitionSpeciesStats struct {
	total, count int64
	min, max     store.CompetitionCatch
}

type competitionScorecard struct {
	fish map[string]competitionSpeciesStats
	all  competitionSpeciesStats
}

func (st *competitionSpeciesStats) add(r store.CompetitionCatch) {
	st.total += r.WeightG
	st.count++
	if st.min.WeightG == 0 || r.WeightG < st.min.WeightG {
		st.min = r
	}
	if r.WeightG > st.max.WeightG {
		st.max = r
	}
}

func (s *competitionScorecard) add(r store.CompetitionCatch) {
	if s.fish == nil {
		s.fish = make(map[string]competitionSpeciesStats)
	}
	st := s.fish[r.Species]
	st.add(r)
	s.fish[r.Species] = st
	s.all.add(r)
}

var competitionRodPowers = [...]string{"", "UL", "L", "ML", "M", "MH", "H", "XH"}

func competitionEligible(r store.CompetitionRules, c store.CompetitionCatch) bool {
	if c.WeightG <= 0 || c.Species == "" || (len(r.Species) > 0 && !slices.Contains(r.Species, c.Species)) {
		return false
	}
	if (r.Rod != 0 && r.Rod != c.Rod) || (r.Rig != 0 && r.Rig != c.Rig) {
		return false
	}
	if r.Power != 0 && (r.Power >= int64(len(competitionRodPowers)) || !strings.EqualFold(competitionRodPowers[r.Power], c.Power)) {
		return false
	}
	tackle := c.Tackle
	if tackle == 11 && r.Tackle == 4 {
		tackle = 4
	}
	return r.Tackle == 0 || r.Tackle == tackle
}

func scoreCompetitionCard(r store.CompetitionRules, s competitionScorecard, maxima map[string]int64, st *competitionStanding) {
	st.Best = s.all.max
	if s.all.count == 0 {
		return
	}
	switch r.WinCond {
	case 1, 2:
		st.Score = s.all.max.WeightG
	case 5:
		st.Score = s.all.count
	case 6:
		st.Score = int64(len(s.fish))
	case 8:
		st.Score = s.all.total
	case 10, 11:
		st.Score = s.all.min.WeightG
		if r.WinCond == 10 && len(r.Species) == 0 {
			var selected string
			for key, f := range s.fish {
				if selected == "" || f.count > s.fish[selected].count || (f.count == s.fish[selected].count && key < selected) {
					selected = key
				}
			}
			st.Score = s.fish[selected].min.WeightG
			st.Highlights = []store.CompetitionCatch{s.fish[selected].min}
		} else {
			st.Highlights = []store.CompetitionCatch{s.all.min}
		}
	case 3, 9:
		limit := 3
		if r.WinCond == 9 {
			limit = 2
		}
		for _, f := range s.fish {
			st.Highlights = append(st.Highlights, f.max)
		}
		sort.Slice(st.Highlights, func(i, j int) bool {
			a, b := st.Highlights[i], st.Highlights[j]
			p, q := a.WeightG*maxima[b.Species], b.WeightG*maxima[a.Species]
			if p != q {
				return p > q
			}
			return a.Species < b.Species
		})
		st.Highlights = st.Highlights[:min(limit, len(st.Highlights))]
		var value float64
		for _, f := range st.Highlights {
			value += float64(f.WeightG) / float64(maxima[f.Species])
		}
		st.Score = int64(math.Round(value * 1000))
	case 4, 7:
		for _, f := range s.fish {
			score := f.total
			if r.WinCond == 4 {
				score = f.count
			}
			if score > st.Score || (score == st.Score && f.max.Species < st.Highlights[0].Species) {
				st.Score = score
				st.Highlights = []store.CompetitionCatch{f.max}
			}
		}
	default:
		st.Score = s.all.max.WeightG
	}
	if len(st.Highlights) == 0 {
		st.Highlights = []store.CompetitionCatch{st.Best}
	}
}

func rankCompetitionStandings(condition int64, players []competitionStanding) {
	ascending := condition == 10 || condition == 11
	sort.Slice(players, func(i, j int) bool {
		a, b := players[i], players[j]
		if a.Score == b.Score {
			return a.UID < b.UID
		}
		if a.Score == 0 || b.Score == 0 {
			return a.Score != 0
		}
		if ascending {
			return a.Score < b.Score
		}
		return a.Score > b.Score
	})
	for i := range players {
		if players[i].Score == 0 {
			break
		}
		players[i].Rank = int64(i + 1)
		if i > 0 && players[i].Score == players[i-1].Score {
			players[i].Rank = players[i-1].Rank
		}
	}
}

func calculateCompetitionResults(c *store.Competition, catches []store.CompetitionCatch) competitionMatchResults {
	r := c.Rules()
	teams := map[int64]int64{}
	cards := map[int64]*competitionScorecard{}
	teamCards := [2]competitionScorecard{}
	out := competitionMatchResults{Players: make([]competitionStanding, 0, len(c.Members))}
	for _, m := range c.Members {
		cards[m.UID] = &competitionScorecard{}
		teams[m.UID] = m.Team
	}
	maxima := map[string]int64{}
	for _, catch := range catches {
		card := cards[catch.UID]
		if card == nil || !competitionEligible(r, catch) {
			continue
		}
		card.add(catch)
		if team := teams[catch.UID]; team >= 1 && team <= 2 {
			teamCards[team-1].add(catch)
		}
		maxima[catch.Species] = max(maxima[catch.Species], catch.WeightG)
	}
	for _, m := range c.Members {
		st := competitionStanding{UID: m.UID, Team: m.Team}
		scoreCompetitionCard(r, *cards[m.UID], maxima, &st)
		out.Players = append(out.Players, st)
	}
	rankCompetitionStandings(r.WinCond, out.Players)
	if r.Teams() {
		ranked := []competitionStanding{{UID: 1, Team: 1}, {UID: 2, Team: 2}}
		for i := range ranked {
			scoreCompetitionCard(r, teamCards[i], maxima, &ranked[i])
		}
		rankCompetitionStandings(r.WinCond, ranked)
		for _, st := range ranked {
			out.Teams[st.Team-1] = st
		}
		for i := range out.Players {
			if team := out.Players[i].Team; team >= 1 && team <= 2 {
				out.Players[i].Rank = out.Teams[team-1].Rank
			}
		}
		sort.SliceStable(out.Players, func(i, j int) bool {
			a, b := out.Players[i].Rank, out.Players[j].Rank
			return a != 0 && (b == 0 || a < b)
		})
	}
	return out
}

func buildCompetitionScoreBlock(st competitionStanding) *proto.Value {
	fish := proto.Args(proto.S("9"))
	for _, f := range st.Highlights {
		// The result label reads the fish weight as kilograms. The score block still uses grams.
		weightKg := float32(float64(f.WeightG) / 1000)
		fish.Items = append(fish.Items, wiregen.MustMakeObj("pdoehjijlah", map[int]*proto.Value{
			0: proto.StrVal(f.Species), 1: proto.U32(uint32(f.UID)), 3: proto.U32(uint32(f.Grade)),
			4: proto.F32(weightKg), 5: proto.F32(float32(f.WeightG)), 6: proto.StrVal(f.Water),
			8: proto.U32(uint32(f.Tackle)), 9: proto.U32(uint32(f.Rod)), 10: proto.U32(uint32(f.Rig)),
		}))
	}
	return wiregen.MustMakeObj("fnjglfejkeg", map[int]*proto.Value{
		0: fish, 1: proto.U32(uint32(min(st.Score, math.MaxInt32))),
	})
}

func buildCompetitionResultsObject(c *store.Competition, result competitionMatchResults, selfUID int64) *proto.Value {
	entries := proto.Args(proto.S("8"))
	var team uint32
	for _, st := range result.Players {
		if st.UID == selfUID {
			team = uint32(st.Team)
		}
		status := uint32(1)
		if st.Score > 0 {
			status = 2
		}
		// The stock results screen uses f1 to show the trophy and prize for this row.
		winner := boolU32(st.Rank == 1)
		entries.Items = append(entries.Items, wiregen.MustMakeObj("dfilcinmdha", map[int]*proto.Value{
			0: proto.U32(uint32(st.Rank)), 1: proto.U32(winner),
			2: proto.U64(uint64(st.Prize)), 3: proto.U32(winner),
			4: buildCompetitionScoreBlock(st), 5: proto.U32(uint32(st.UID)), 6: proto.U32(uint32(st.Team)), 7: proto.U32(status),
		}))
	}
	a, b := proto.Null(), proto.Null()
	if c != nil && c.Rules().Teams() {
		a, b = buildCompetitionScoreBlock(result.Teams[0]), buildCompetitionScoreBlock(result.Teams[1])
	}
	return wiregen.MustMakeObj("kabpkpdlcbc", map[int]*proto.Value{
		0: entries, 1: proto.U32(team), 2: a, 3: b,
	})
}

func (s *Server) competitionResults(ctx context.Context, c *store.Competition) (competitionMatchResults, error) {
	if c == nil {
		return competitionMatchResults{}, nil
	}
	if c.State == store.CompetitionFinished {
		raw, err := s.DB.CompetitionFinal(ctx, c.ID)
		if err != nil {
			return competitionMatchResults{}, err
		}
		if raw != "" {
			var result competitionMatchResults
			err = json.Unmarshal([]byte(raw), &result)
			return result, err
		}
	}
	if c.State != store.CompetitionRunning && c.State != store.CompetitionFinished {
		return calculateCompetitionResults(c, nil), nil
	}
	cutoff := min(competitionNow(), c.StartedTS+float64(c.DurationSec))
	if c.FinishedTS > 0 {
		cutoff = min(cutoff, c.FinishedTS)
	}
	catches, err := store.ReadCompetitionCatches(ctx, s.DB.SQL, c, cutoff)
	if err != nil {
		return competitionMatchResults{}, err
	}
	return calculateCompetitionResults(c, catches), nil
}

func (s *Server) settleCompetition(ctx context.Context, tx *sql.Tx, c *store.Competition) (string, []store.CompetitionResult, error) {
	fish, err := store.ReadCompetitionCatches(ctx, tx, c, c.FinishedTS)
	if err != nil {
		return "", nil, err
	}
	result := calculateCompetitionResults(c, fish)
	r := c.Rules()
	if r.Fee > 0 {
		var collected int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM competition_ticket
			WHERE comp_id=? AND currency=? AND refunded_ts=0`, c.ID, r.Currency).Scan(&collected); err != nil {
			return "", nil, err
		}
		pool := competitionPrizePool(collected, r.Currency)
		var winners []int
		for i, st := range result.Players {
			if st.Rank == 1 {
				winners = append(winners, i)
			}
		}
		sort.Slice(winners, func(i, j int) bool { return result.Players[winners[i]].UID < result.Players[winners[j]].UID })
		if len(winners) > 0 && pool > 0 {
			count := int64(len(winners))
			for position, index := range winners {
				st := &result.Players[index]
				st.Prize = pool / count
				if int64(position) < pool%count {
					st.Prize++
				}
				if st.Prize > 0 {
					if err := store.CompetitionWalletTx(ctx, tx, st.UID, r.Currency, st.Prize, c.ID, "competition_prize"); err != nil {
						return "", nil, err
					}
				}
			}
		}
	}
	rows := make([]store.CompetitionResult, 0, len(result.Players))
	for _, st := range result.Players {
		rows = append(rows, store.CompetitionResult{CompID: c.ID, UID: st.UID, Rank: st.Rank, Score: st.Score,
			WeightG: st.Best.WeightG, Grade: st.Best.Grade})
	}
	raw, err := json.Marshal(result)
	return string(raw), rows, err
}

func (s *Server) finishCompetition(ctx context.Context, id string, now float64) (bool, error) {
	changed, err := s.DB.FinalizeCompetition(ctx, id, now, s.settleCompetition)
	if err != nil || !changed {
		return changed, err
	}
	c, err := s.DB.GetCompetition(ctx, id)
	if err != nil {
		return true, err
	}
	results, err := s.competitionResults(ctx, c)
	if err != nil {
		return true, err
	}
	s.sendCompetitionRoom(c.ID)
	s.sendCompetitionResults(c, results)
	for _, st := range results.Players {
		if st.Prize > 0 {
			if session := s.liveSessionByUID(st.UID); session != nil {
				session.Push2_1()
			}
		}
	}
	return true, nil
}

func (s *Server) sendCompetitionResults(c *store.Competition, result competitionMatchResults) {
	room := buildCompetitionObject(c)
	for _, m := range c.Members {
		if session := s.liveSessionByUID(m.UID); session != nil {
			session.Push(6, 18, proto.Args524(room, buildCompetitionResultsObject(c, result, m.UID)))
		}
	}
}

func hCompetitionResults(ctx *Ctx) ([]byte, bool) {
	s := ctx.Sess.Srv
	c, err := s.DB.CompetitionForUser(ctx.Sess.pushCtx(), ctx.Sess.Userid)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	now := competitionNow()
	if c != nil && c.State == store.CompetitionRunning && c.StartedTS+float64(c.DurationSec) <= now {
		if _, err := s.finishCompetition(ctx.Sess.pushCtx(), c.ID, now); err != nil {
			return competitionFailure(ctx, err)
		}
		c, err = s.DB.GetCompetition(ctx.Sess.pushCtx(), c.ID)
		if err != nil {
			return competitionFailure(ctx, err)
		}
	}
	result, err := s.competitionResults(ctx.Sess.pushCtx(), c)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	return encodeCompetitionValue(ctx, buildCompetitionResultsObject(c, result, ctx.Sess.Userid))
}

// RunCompetitions closes overdue rooms even when everyone has disconnected.
func (s *Server) RunCompetitions(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		now := competitionNow()
		ids, err := s.DB.DueCompetitions(ctx, now)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Error("查询到期比赛失败", "err", err)
			}
		} else {
			for _, id := range ids {
				if _, err := s.finishCompetition(ctx, id, now); err != nil && ctx.Err() == nil {
					s.log.Error("比赛自动结算失败", "id", id, "err", err)
				}
			}
		}
		s.flushCompetitionCatches(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type competitionCatchNotice struct {
	catch store.CompetitionCatch
	name  string
}

// Multiple catches in one tick only trigger one standings calculation per room.
func (s *Server) queueCompetitionCatches(session *Session, rig int64, fish *RolledFish, extras []*RolledFish, results []*settleXpResult) {
	id, err := s.DB.RunningCompetitionID(session.pushCtx(), session.Userid, competitionNow())
	if err != nil || id == "" {
		return
	}
	notices := make([]competitionCatchNotice, 0, 1+len(extras))
	add := func(f *RolledFish) {
		if f == nil || f.LeaderboardExcluded {
			return
		}
		entry := store.CompetitionCatch{UID: session.Userid, Species: f.Species, WeightG: f.WeightG,
			Water: f.LocLevel, Grade: f.Grade, Tackle: tackleCatForRig(rig), Rig: rig}
		if f.LeaderboardTackle != nil {
			entry.Rod, entry.Power = f.LeaderboardTackle.RodType, f.LeaderboardTackle.RodPower
		}
		notices = append(notices, competitionCatchNotice{catch: entry, name: f.Name})
	}
	add(fish)
	for i, f := range extras {
		if i < len(results) && results[i] != nil && !results[i].replayed {
			add(f)
		}
	}
	if len(notices) == 0 {
		return
	}
	s.competitionMu.Lock()
	if s.competitionDirty == nil {
		s.competitionDirty = make(map[string][]competitionCatchNotice)
	}
	s.competitionDirty[id] = append(s.competitionDirty[id], notices...)
	s.competitionMu.Unlock()
}

func (s *Server) flushCompetitionCatches(ctx context.Context) {
	s.competitionMu.Lock()
	rooms := s.competitionDirty
	s.competitionDirty = nil
	s.competitionMu.Unlock()
	for id, notices := range rooms {
		c, err := s.DB.GetCompetition(ctx, id)
		if err != nil || c.State != store.CompetitionRunning || competitionNow() >= c.StartedTS+float64(c.DurationSec) {
			continue
		}
		result, err := s.competitionResults(ctx, c)
		if err != nil {
			s.log.Warn("比赛实时成绩读取失败", "comp", id, "err", err)
			continue
		}
		if competitionNow() < c.StartedTS+float64(c.DurationSec) {
			rules := c.Rules()
			for _, n := range notices {
				if (c.MapKey == "" || c.MapKey == n.catch.Water) && competitionEligible(rules, n.catch) {
					species, name := n.catch.Species, n.name
					if name == "" || name == species {
						name = s.speciesZhName(ctx, species)
						if name == species {
							name = ""
						}
						name = i18n.FishName(s.chatLanguage(), species, name)
					}
					s.sendCompetitionChat(c, n.catch.UID, fmt.Sprintf("计入比赛：%s %.3f 千克", name, float64(n.catch.WeightG)/1000))
				}
			}
			s.sendCompetitionResults(c, result)
		}
	}
}
