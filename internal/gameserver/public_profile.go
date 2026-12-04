package gameserver

import (
	"context"
	"database/sql"
	"math"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

func publicProfileCount(n int64) *proto.Value {
	return proto.U32(uint32(min(max(n, 0), math.MaxInt32)))
}

func (s *Server) publicProfileStats(ctx context.Context, uid int64) (main, fishStats, waters *proto.Value, err error) {
	var seconds, rods, reels, cafe, entered, won, escapes int64
	err = s.DB.SQL.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT seconds FROM public_profile_playtime WHERE uid=:uid),0),
		       COALESCE((SELECT value FROM player_counters WHERE uid=:uid AND key='rod_breaks'),0),
		       COALESCE((SELECT value FROM player_counters WHERE uid=:uid AND key='reel_breaks'),0),
		       (SELECT COUNT(*) FROM cafe_order_completion WHERE uid=:uid),
		       (SELECT COUNT(*) FROM competition_result WHERE uid=:uid),
		       (SELECT COUNT(*) FROM competition_result WHERE uid=:uid AND rank=1),
		       COALESCE((SELECT value FROM player_counters WHERE uid=:uid AND key='escapes'),0)`,
		sql.Named("uid", uid)).Scan(&seconds, &rods, &reels, &cafe, &entered, &won, &escapes)
	if err != nil {
		return nil, nil, nil, err
	}
	// 公档的 322.f0 是游戏内累计分钟，客户端除以 1440 后显示天数。
	main = wiregen.MustMakeObj("kkmhfbeldpg", map[int]*proto.Value{
		0: publicProfileCount(int64(float64(seconds) * gameMinutesPerRealSecond)),
		2: publicProfileCount(rods), 3: publicProfileCount(reels),
		5: publicProfileCount(cafe), 6: publicProfileCount(entered), 7: publicProfileCount(won),
	})

	scanAll := s.tunableF("fish_pull_ln_slope", fishPullLnSlope) < 0 && (!s.fightLegacyModel() || s.fightOfficialStrength())
	rows, candidates, err := s.DB.PublicProfileCatchStats(ctx, uid, scanAll)
	if err != nil {
		return nil, nil, nil, err
	}
	var total, trophy, blue int64
	fish := proto.Args(proto.S("129"))
	waters = proto.Args(proto.S("132"))
	baits := make([]string, 0, len(rows)+len(candidates))
	for _, r := range rows {
		baits = append(baits, r.Bait)
	}
	records := make([]catchStatRow, 0, len(candidates))
	for _, r := range candidates {
		baits = append(baits, r.Bait)
		records = append(records, catchStatRow{
			TS: r.TS, Loc: r.Loc, LocLevel: r.LocLevel, FishKey: r.FishKey, WeightG: r.WeightG,
			LengthM: r.LengthM, XP: r.XP, Silver: r.Silver, Bait: r.Bait, Grade: r.Grade, GUID: r.GUID,
			TackleCat: r.TackleCat,
		})
	}
	lures := s.baitLureFlags(ctx, baits)
	isLure := func(bait string) bool { return lures[bait] }
	fields := s.recordCardFields(records, isLure)
	whitelist := map[string]map[string]struct{}{}
	var water string
	var waterFish *proto.Value
	for _, r := range rows {
		if r.Water == "" {
			total += r.Total
			trophy += r.Trophy
			blue += r.Blue
			if r.FishKey == "" {
				continue
			}
			card := s.recordCard320(catchStatRow{
				TS: r.TS, Loc: r.Loc, LocLevel: r.LocLevel, FishKey: r.FishKey, WeightG: r.WeightG,
				LengthM: r.LengthM, XP: r.XP, Bait: r.Bait, Grade: r.Grade, GUID: r.GUID,
			}, true, isLure)
			if fields[7] == nil {
				// 只有旧档无饵记录时，继续展示公开档案已有的最重渔获。
				copyCard := *card
				copyCard.Fields = append([]proto.Field(nil), card.Fields...)
				fields[7] = &copyCard
			}
			setRecordCard320Counts(card, r.Total, r.Trophy, r.Blue)
			fish.Items = append(fish.Items, card)
			continue
		}
		if _, ok := whitelist[r.Water]; !ok {
			whitelist[r.Water] = trophyFishWhitelistSet(r.Water)
		}
		if wl := whitelist[r.Water]; wl != nil {
			if _, ok := wl[r.FishKey]; !ok {
				continue
			}
		}
		if r.Water != water {
			water = r.Water
			waterFish = proto.Args(proto.S("129"))
			waters.Items = append(waters.Items, wiregen.MustMakeObj("dochkomimic", map[int]*proto.Value{
				0: proto.StrVal(water), 1: waterFish,
			}))
		}
		waterFish.Items = append(waterFish.Items, s.recordCard320FromCatch(r.CatchRecord))
	}
	for i, v := range map[int]*proto.Value{
		0: publicProfileCount(total), 1: publicProfileCount(trophy), 2: publicProfileCount(blue),
		3: publicProfileCount(escapes), 6: fish,
		17: proto.Args(proto.S("125")), 18: proto.Args(proto.S("126")), 19: proto.Args(proto.S("127")),
		20: proto.Args(proto.S("128")), 21: proto.Args(proto.S("128")), 22: publicProfileCount(blue),
	} {
		fields[i] = v
	}
	fishStats = wiregen.MustMakeObj("jahbacemfof", fields)
	return main, fishStats, waters, nil
}

func (s *Server) buildPublicProfile(ctx context.Context, uid int64) (*proto.Value, error) {
	main, stats, waters, err := s.publicProfileStats(ctx, uid)
	if err != nil {
		return nil, err
	}
	achievements, err := s.publicProfileAchievements(ctx, uid)
	if err != nil {
		return nil, err
	}
	rewards, err := s.publicProfileRewards(ctx, uid)
	if err != nil {
		return nil, err
	}
	qualifications, _, err := s.publicProfileQualifications(ctx, uid)
	if err != nil {
		return nil, err
	}
	decks, err := s.playerTradingDecks(ctx, uid)
	if err != nil {
		return nil, err
	}
	house, err := s.publicHouseSelection(ctx, uid)
	if err != nil {
		return nil, err
	}
	displays, err := s.publicHouseDisplays(ctx, uid, house)
	if err != nil {
		return nil, err
	}
	return wiregen.MakeObj("feaidppnpch", map[int]*proto.Value{
		0: proto.U32(uint32(uid)), 1: main, 2: stats, 3: displays,
		4: achievements, 5: rewards, 6: waters, 7: qualifications, 8: proto.StrVal(house), 9: decks,
	})
}

func (s *Server) publicProfileQualifications(ctx context.Context, uid int64) (*proto.Value, uint32, error) {
	rows, err := s.DB.SQL.QueryContext(ctx, `
		SELECT rule_id,completed_ts FROM player_qualifications
		WHERE uid=? AND completed_ts>0 AND rule_id BETWEEN 1001 AND 8603`, uid)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	completed := map[uint64]float64{}
	for rows.Next() {
		var id uint64
		var at float64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, 0, err
		}
		completed[id] = at
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	list := proto.Args(proto.S("207"))
	var bestBranch, bestRank uint32
	for branch := uint64(1); branch <= qualificationBranches; branch++ {
		var rank uint32
		var rankAt float64
		for stage := uint64(1); stage <= qualificationStages; stage++ {
			var latest float64
			complete := true
			for task := uint64(1); task <= qualificationTasks; task++ {
				at := completed[qualificationRuleID(branch, stage, task)]
				complete = complete && at > 0
				latest = max(latest, at)
			}
			if !complete {
				break
			}
			rank, rankAt = uint32(stage), latest
		}
		if rank == 0 {
			continue
		}
		list.Items = append(list.Items, wiregen.MustMakeObj("iahhndknkbe", map[int]*proto.Value{
			0: proto.U32(uint32(branch)), 1: proto.U32(rank), 2: proto.U64(unixToFiletime100ns(rankAt)),
		}))
		if rank > bestRank {
			bestBranch, bestRank = uint32(branch), rank
		}
	}
	// 2002.f8 的低 16 位为分支，高 16 位为等级。
	return list, bestBranch | bestRank<<16, nil
}

func (s *Server) publicProfileAchievements(ctx context.Context, uid int64) (*proto.Value, error) {
	rows, err := s.DB.SQL.QueryContext(ctx, `
		SELECT ach_id FROM player_achievements WHERE uid=? AND unlocked=1
		AND ach_id BETWEEN 1 AND 2147483647 ORDER BY ach_id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uint32
	for rows.Next() {
		var id uint32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return proto.U32Arr(ids), rows.Err()
}

func (s *Server) publicProfileRewards(ctx context.Context, uid int64) (*proto.Value, error) {
	rows, err := s.playerRewardItems(ctx, uid)
	if err != nil {
		return nil, err
	}
	rewards := proto.Args(proto.S("185"))
	for _, item := range rows {
		fields, err := FieldsFromJSON(item.FieldsJSON)
		if err != nil || rewardVisibilityFromFields(fields) != 0 {
			continue
		}
		reward, err := makeRewardEntry(item)
		if err != nil {
			return nil, err
		}
		rewards.Items = append(rewards.Items, reward)
	}
	return rewards, nil
}

func (s *Session) saveProfilePlaytime(now time.Time, final bool) {
	if s.Srv == nil || s.Srv.DB == nil || s.tunnel == nil || s.Userid <= 0 || s.startedAt.IsZero() {
		return
	}
	if !final && (s.Closed() || now.Sub(s.startedAt) < time.Minute) {
		return
	}
	s.profileTimeMu.Lock()
	defer s.profileTimeMu.Unlock()
	start := max(s.startedAt.Unix(), s.profileTimeThrough)
	end := now.Unix()
	if end <= start || (!final && end-start < 60) {
		return
	}
	if err := s.Srv.DB.AddPublicProfilePlaytime(s.pushCtx(), s.Userid, start, end); err == nil {
		s.profileTimeThrough = end
	} else {
		s.log.Warn("公开档案在线时长写入失败", "err", err)
	}
}
