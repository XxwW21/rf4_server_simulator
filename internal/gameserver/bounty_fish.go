package gameserver

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"rf4server/internal/store"
)

const bountyPlaceSuffix = "~bounty1"
const bountyAnnouncement = "【奖赏鱼】"

func (s *Server) ensureBountyWeek(ctx context.Context, week int64, level string) error {
	ready, err := s.DB.HasBountyWeek(ctx, week, level)
	if err != nil || ready {
		return err
	}
	loc := s.DB.ResolveStatLoc(ctx, level)
	if loc == "" {
		return nil
	}
	roster, err := s.DB.LocRoster(ctx, loc)
	if err != nil {
		return err
	}
	overrides, err := s.DB.FishWeightOverrides(ctx, loc)
	if err != nil {
		return err
	}
	weights := make(map[string]float64, len(roster))
	for _, fish := range roster {
		weights[fish.FishKey] = fish.Catches
	}
	for species, override := range overrides {
		weights[species] = 0
		if override.Enabled {
			weights[species] = override.Weight
		}
	}
	var keys []string
	var total float64
	for species, weight := range weights {
		if weight > 0 {
			keys = append(keys, species)
			total += weight
		}
	}
	sort.Strings(keys)
	rand.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })

	var slate []store.BountyFish
	for _, species := range keys {
		_, trophy, blue := s.DB.GradeLines(ctx, species)
		if trophy == nil || *trophy < 1 {
			continue
		}
		f := store.BountyFish{ID: newFishGUID(), Species: species, Grade: 3}
		minimum := *trophy
		if blue != nil && *blue > minimum && rand.IntN(5) == 0 {
			f.Grade = 4
			minimum = *blue
		}
		// Keep the listed weight near the lower end of its grade. Normal rolls
		// must still reach it, which preserves all gear limits.
		upper := minimum + max(int64(1), minimum/20)
		if f.Grade == 3 && blue != nil && *blue > minimum {
			upper = min(upper, *blue-1)
		}
		f.WeightG = minimum + rand.Int64N(upper-minimum+1)
		k, p := s.cachedSpeciesLengthKP(ctx, fishRollContext{}, species)
		f.LengthM = speciesLengthM(species, k, p, float64(f.WeightG))
		mixed, err := s.bountyBaitCompetition(ctx, loc, species)
		if err != nil {
			return err
		}
		f.Gold = bountyReward(weights[species]/total, mixed)
		slate = append(slate, f)
		if len(slate) == 3 {
			break
		}
	}
	if len(slate) == 0 {
		return nil
	}
	return s.DB.CreateBountyWeek(ctx, week, level, slate)
}

func bountyReward(share, mixed float64) int64 {
	rarity := 1.0
	if share > 0 {
		rarity = min(1, max(0, -math.Log10(share)/3))
	}
	return 20 + int64(math.Round(280*(0.7*rarity+0.3*min(1, max(0, mixed)))))
}

// Average the competing catch share and species breadth of the three most
// selective proven baits on the same map. A player never changes the bounty
// by bringing an intentionally unsuitable bait.
func (s *Server) bountyBaitCompetition(ctx context.Context, loc, species string) (float64, error) {
	var score sql.NullFloat64
	err := s.DB.SQL.QueryRowContext(ctx, `SELECT AVG(0.8*(1-share)+0.2*MIN(1.0,others/10.0))
		FROM (SELECT 1.0*SUM(CASE WHEN fish_key=? THEN catches ELSE 0 END)/SUM(catches) AS share,
		             COUNT(*)-1 AS others
		      FROM loc_bait_fish WHERE loc=? AND catches>0 GROUP BY bait
		      HAVING SUM(CASE WHEN fish_key=? THEN catches ELSE 0 END)>=3
		      ORDER BY share DESC,bait LIMIT 3)`, species, loc, species).Scan(&score)
	if !score.Valid {
		return 0.5, err
	}
	return score.Float64, err
}

// selectBountyLocked is called with the rod locked after normal fish selection.
// Reservation commits the pending snapshot before any 14/14 packet is sent.
func (s *Server) selectBountyLocked(st *FishState, f *RolledFish, now time.Time) {
	if s.DB == nil || f.LocLevel == "" || f.Grade < 3 {
		return
	}
	ctx := s.dbCtx()
	week := leaderboardWeekStart(now).Unix()
	if err := s.ensureBountyWeek(ctx, week, f.LocLevel); err != nil {
		s.log.Warn("读取奖赏鱼名单失败", "level", f.LocLevel, "err", err)
		return
	}
	target, err := s.DB.AvailableBountyFish(ctx, week, now.Unix(), f.LocLevel, f.Species, f.Grade, f.WeightG)
	if err == sql.ErrNoRows {
		return
	}
	if err != nil {
		s.log.Warn("查找奖赏鱼失败", "level", f.LocLevel, "err", err)
		return
	}
	promoted := *f
	promoted.WeightG, promoted.LengthM, promoted.BountyID = target.WeightG, target.LengthM, target.ID
	s.applyHookBiteQuality(&promoted, f.bountyHook)
	snapshot := fishingStateSnapshot(st)
	snapshot.Pending = rolledFishToStore(&promoted)
	reserved, err := s.DB.ReserveBountyFish(ctx, snapshot, now.Unix())
	if err != nil {
		s.log.Warn("奖赏鱼占用失败", "id", target.ID, "err", err)
	}
	if reserved {
		*f = promoted
	}
}

type bountyPageFish struct {
	ID      string            `json:"id"`
	Species string            `json:"systemID"`
	Name    string            `json:"name"`
	History []bountyPageCatch `json:"history"`
	WeightG int64             `json:"bountyWeightG"`
	LengthM float64           `json:"bountyLengthM"`
}

type bountyPageCatch struct {
	Player   int64   `json:"id"`
	CaughtAt int64   `json:"catched"`
	WeightKG float64 `json:"weight"`
	LengthM  float64 `json:"length"`
	Bait     string  `json:"baitID"`
}

func bountyDisplayName(raw string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', '<', '>', '[', ']':
			return ' '
		default:
			return r
		}
	}, raw))
}

func bountyPageRows(fish []store.BountyFish, week, viewer int64) []bountyPageFish {
	out := make([]bountyPageFish, 0, len(fish))
	for _, f := range fish {
		state := "待捕获"
		var history = []bountyPageCatch{}
		if f.CaughtUID != 0 {
			name := bountyDisplayName(f.CaughtName)
			if name == "" {
				name = "玩家"
			}
			state = "已被 " + name + " 钓获"
			if f.CaughtUID == viewer {
				state = "你已钓获"
			}
			history = append(history, bountyPageCatch{f.CaughtUID, f.CaughtAt, float64(f.WeightG) / 1000, f.LengthM, f.Bait})
		}
		if f.Week < week {
			state = "往期 · " + state
		}
		grade := "奖杯"
		if f.Grade == 4 {
			grade = "蓝冠"
		}
		out = append(out, bountyPageFish{
			ID: f.ID, Species: f.Species, Name: fmt.Sprintf("%s · %s · %d 金币", state, grade, f.Gold),
			History: history, WeightG: f.WeightG, LengthM: f.LengthM,
		})
	}
	return out
}

func (s *Server) broadcastBountyCatch(ctx context.Context, f store.BountyFish) {
	loc := s.DB.ResolveStatLoc(ctx, f.Level)
	species := s.speciesZhName(ctx, f.Species)
	text := fmt.Sprintf("%s %s在%s钓获%s %s，获得%d金币",
		bountyAnnouncement, bountyDisplayName(f.CaughtName), loc, species, formatWeightG(f.WeightG), f.Gold)
	s.mu.Lock()
	peers := make([]*Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if sess != nil && !sess.Closed() && sess.Userid > 0 {
			peers = append(peers, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range peers {
		sess.pushFishBroadcast(100, 0, text, nil)
	}
}
