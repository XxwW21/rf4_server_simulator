package gameserver

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func (s *Server) captureLeaderboardTackle(ctx context.Context, uid int64, gear string) *store.LeaderboardTackle {
	if s.DB == nil || gear == "" {
		return nil
	}
	rod, power, testMax := s.qualificationRod(ctx, gear)
	if rod == 0 {
		return nil
	}
	if power == "" && testMax > 0 && testMax <= 5 {
		power = "UL"
	}
	tackle := &store.LeaderboardTackle{RodType: rod, RodPower: power}
	switch rod {
	case rodTypePicker, rodTypeFeeder, rodTypeCarp:
		ids := s.rigGearIDs(ctx, uid, gear)
		if ids.ReelGUID != "" {
			reel, _ := s.DB.GetItemByGUID(ctx, ids.ReelGUID)
			_, tackle.ReelSize, _ = s.castReelSpoolStats(ctx, reel, "")
		}
	}
	return tackle
}

func leaderboardWeekStart(now time.Time) time.Time {
	now = now.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return midnight.AddDate(0, 0, -((int(now.Weekday()) + 6) % 7))
}

// The stock client can open the global tab before the China tab is selected.
// Keep that entry point working and leave explicitly selected foreign tabs empty.
func requestsChinaLeaderboard(v *proto.Value) bool {
	if v == nil || v.Kind == proto.KindNull {
		return true
	}
	switch v.Kind {
	case proto.KindU32, proto.KindU64:
		return v.Num == 0 || v.Num == chinaRegionCode
	case proto.KindStr:
		name := strings.ToUpper(strings.TrimSpace(v.StrOr()))
		return name == "" || name == "GL" || name == config.PlayerRegion
	default:
		return false
	}
}

func leaderboardArg(tree *proto.Value, index int, fallback string) string {
	value := tree.ArgItem(index)
	if value != nil && value.Kind == proto.KindStr && value.Str != nil && *value.Str != "" && len(*value.Str) <= 128 {
		return *value.Str
	}
	return fallback
}

func leaderboardArchiveYear(v *proto.Value) int64 {
	if v == nil || v.Kind != proto.KindDateTime || v.Num > math.MaxInt64 {
		return 0
	}
	return int64(proto.FiletimeToTime(int64(v.Num)).Year())
}

type leaderboardReference struct {
	ID string `json:"id"`
}

type leaderboardUser struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

type leaderboardFishFields struct {
	User   leaderboardUser `json:"user"`
	Weight int64           `json:"weight"`
	XP     int64           `json:"exp"`
	Date   int64           `json:"date"`
	Skin   string          `json:"skin"`
}

func leaderboardFish(c store.LeaderboardCatch) leaderboardFishFields {
	return leaderboardFishFields{
		User: leaderboardUser{ID: c.UID, Name: c.Name}, Weight: c.WeightG,
		XP: min(max(c.XP, 0), math.MaxInt32), Date: int64(c.TS),
	}
}

type leaderboardFishRow struct {
	leaderboardFishFields
	Location leaderboardReference `json:"location"`
	Bait     leaderboardReference `json:"bait_lure"`
}

type leaderboardFishGroup struct {
	Fish    leaderboardReference `json:"fish"`
	Records []leaderboardFishRow `json:"records"`
}

type leaderboardFishResponse struct {
	Success  bool                   `json:"success"`
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Locale   string                 `json:"locale"`
	Region   string                 `json:"region"`
	Modified int64                  `json:"modified"`
	Records  []leaderboardFishGroup `json:"records"`
}

type leaderboardWinner struct {
	User    leaderboardUser   `json:"user"`
	Records int               `json:"records"`
	XP      int64             `json:"exp"`
	Prizes  []json.RawMessage `json:"prizes"`
}

type leaderboardWinnerFish struct {
	leaderboardFishFields
	ID     string            `json:"id"`
	Prizes []json.RawMessage `json:"prizes"`
}

type leaderboardWeekResponse struct {
	ID       string                  `json:"id"`
	Region   string                  `json:"region"`
	Modified int64                   `json:"modified"`
	Winners  []leaderboardWinner     `json:"winners"`
	Records  []leaderboardWinnerFish `json:"records"`
}

func hFishLeaderboard(ctx *Ctx) ([]byte, bool) {
	callCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var db *store.DB
	if ctx.Sess.Srv != nil {
		db = ctx.Sess.Srv.DB
	}
	raw, err := fishLeaderboardJSON(callCtx, db, ctx.Sub, ctx.Tree, time.Now())
	if err != nil {
		ctx.Log.Error("排行榜加载失败", "cmd", ctx.Key(), "err", err)
		ctx.ReplyFailure("System.IO.IOException", "排行榜加载失败")
		return nil, true
	}
	return encodeSocialTree(ctx, proto.BytesOf(raw))
}

func fishLeaderboardJSON(ctx context.Context, db *store.DB, sub int, tree *proto.Value, now time.Time) ([]byte, error) {
	board := store.LeaderboardKey{Kind: strings.ToUpper(leaderboardArg(tree, 2, "DEF")), Region: config.PlayerRegion}
	if !requestsChinaLeaderboard(tree.ArgItem(1)) {
		db = nil
	}
	if sub == 23 {
		id := leaderboardArg(tree, 0, "weekly")
		board.Scope, board.Period = "weekly", leaderboardWeekStart(now).Unix()
		switch id {
		case "weekly":
			return buildLeaderboardWeek(ctx, db, board, id, false)
		case "weekly_last":
			board.Period -= 7 * 24 * 60 * 60
			return buildLeaderboardWeek(ctx, db, board, id, true)
		default:
			return json.Marshal(leaderboardWeekResponse{ID: id, Region: board.Region, Winners: []leaderboardWinner{}, Records: []leaderboardWinnerFish{}})
		}
	}

	id := leaderboardArg(tree, 0, "absolute")
	response := leaderboardFishResponse{Success: true, ID: id, Type: board.Kind, Locale: leaderboardArg(tree, 3, "zh-CN"),
		Region: board.Region, Records: []leaderboardFishGroup{}}
	if db == nil || !isLeaderboardKind(board.Kind) {
		return json.Marshal(response)
	}
	switch {
	case sub == 25:
		board.Scope, board.Period = "absolute", leaderboardArchiveYear(tree.ArgItem(4))
		if id != "absolute" || board.Period < 1970 || board.Period >= int64(now.UTC().Year()) {
			return json.Marshal(response)
		}
	case id == "weekly":
		board.Scope, board.Period = "weekly", leaderboardWeekStart(now).Unix()
		response.Modified = board.Period
	case id == "absolute":
		board.Scope, board.Period = "absolute", int64(now.UTC().Year())
	default:
		board.Scope = strings.ToLower(strings.TrimSpace(id))
	}
	return buildLeaderboardFish(ctx, db, board, response, sub == 25)
}

func isLeaderboardKind(kind string) bool {
	switch kind {
	case "DEF", "TL", "UL", "L", "BL", "SEA":
		return true
	default:
		return false
	}
}

func buildLeaderboardFish(ctx context.Context, db *store.DB, board store.LeaderboardKey, response leaderboardFishResponse, archive bool) ([]byte, error) {
	water := ""
	var catches []store.LeaderboardCatch
	var err error
	if board.Scope == "weekly" || board.Scope == "absolute" {
		catches, err = db.LeaderboardCatches(ctx, board)
	} else {
		water = board.Scope
		catches, err = db.WaterLeaderboardCatches(ctx, board)
	}
	if err != nil {
		return nil, err
	}
	groups := make(map[string][]leaderboardFishRow)
	if !archive {
		keys, err := db.LeaderboardFishKeys(ctx, water)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			groups[key] = []leaderboardFishRow{}
		}
	}
	for _, c := range catches {
		fish := leaderboardFish(c)
		response.Modified = max(response.Modified, fish.Date)
		groups[c.FishKey] = append(groups[c.FishKey], leaderboardFishRow{leaderboardFishFields: fish,
			Location: leaderboardReference{ID: c.Water}, Bait: leaderboardReference{ID: c.Bait}})
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		response.Records = append(response.Records, leaderboardFishGroup{Fish: leaderboardReference{ID: key}, Records: groups[key]})
	}
	return json.Marshal(response)
}

func buildLeaderboardWeek(ctx context.Context, db *store.DB, board store.LeaderboardKey, id string, closed bool) ([]byte, error) {
	response := leaderboardWeekResponse{ID: id, Region: board.Region, Modified: board.Period, Winners: []leaderboardWinner{}, Records: []leaderboardWinnerFish{}}
	if db == nil || !isLeaderboardKind(board.Kind) {
		return json.Marshal(response)
	}
	if closed {
		return db.CloseLeaderboardWeek(ctx, board, func(catches []store.LeaderboardCatch) ([]byte, error) {
			return encodeLeaderboardWeek(response, catches, board.Period+7*24*60*60)
		})
	}
	catches, err := db.LeaderboardCatches(ctx, board)
	if err != nil {
		return nil, err
	}
	return encodeLeaderboardWeek(response, catches, 0)
}

func encodeLeaderboardWeek(response leaderboardWeekResponse, catches []store.LeaderboardCatch, closedAt int64) ([]byte, error) {
	byUser := make(map[int64]*leaderboardWinner)
	lastFish := ""
	for _, c := range catches {
		if c.FishKey == lastFish {
			continue
		}
		lastFish = c.FishKey
		fish := leaderboardFish(c)
		response.Modified = max(response.Modified, fish.Date)
		response.Records = append(response.Records, leaderboardWinnerFish{leaderboardFishFields: fish, ID: c.FishKey, Prizes: []json.RawMessage{}})
		winner := byUser[c.UID]
		if winner == nil {
			winner = &leaderboardWinner{User: fish.User, Prizes: []json.RawMessage{}}
			byUser[c.UID] = winner
		}
		winner.Records++
		winner.XP = min(winner.XP+fish.XP, math.MaxInt32)
	}
	for _, winner := range byUser {
		response.Winners = append(response.Winners, *winner)
	}
	sort.Slice(response.Winners, func(i, j int) bool {
		a, b := response.Winners[i], response.Winners[j]
		if a.XP != b.XP {
			return a.XP > b.XP
		}
		if a.Records != b.Records {
			return a.Records > b.Records
		}
		return a.User.ID < b.User.ID
	})
	if closedAt != 0 {
		response.Modified = closedAt
	}
	return json.Marshal(response)
}
