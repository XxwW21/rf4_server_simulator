package gameserver

import (
	"context"
	"encoding/json"
	"math"
	"math/rand"
	"time"

	baitfirst "rf4server/internal/ecology/baitfirst"
)

// 饵优先发鱼：只替换「饵入水 → 选定鱼种」这一段。
// 纯计算在 internal/ecology/baitfirst；本文件负责接入名册/权重/饵效证据/环境因子。
//
// 概率口径：分母是本格在场鱼基准权重和 × 昼夜；分子是候选鱼当前实际权重，
// 同样含这一份昼夜，再叠加环境、窝料、钓组各一次修正。

type baitFirstEvidenceRow struct {
	Bait     string
	Tier     int
	Evidence int
}

type baitFirstPick struct {
	Species    string
	Factor     float64
	Generation uint64
	Empty      bool
	// Tier 是命中鱼对当前饵的适口档（baitfirst.TierGood/Mid/Bad）。
	// 咬钩等待按这条鱼的档位走作者三档区间，而不是整杆取一个最好饵分。
	Tier int
}

func (s *Server) baitFirstEnabled() bool {
	return s.tunableF("bait_first_roll_enabled", 0) == 1
}

// baitFirstLureRerollSec 路亚族「饵优先整表抽空」后的独立重排间隔（秒），
// 默认 2、范围 0.2~60。路亚收线短窗只有 1.2~6s，不能沿用底钓好/中/差档的
// 饵效等待上限（6/40/60s），所以路亚轮空不进三档检查点，固定间隔重抽整表。
func (s *Server) baitFirstLureRerollSec() float64 {
	raw := s.tunableF("bait_first_lure_reroll_sec", 2)
	if math.IsNaN(raw) || math.IsInf(raw, 0) || raw < 0.2 {
		return 2
	}
	if raw > 60 {
		return 60
	}
	return raw
}

// baitFirstDenomFloor 概率分母下限（参数保留，默认 124，范围 1~100000）。
// 生态化后分母应取真实候选份额和，默认关闭下限；开关打开时才启用，
// 供需要「鱼少区域鱼口下降」体验的服自行开启。
func (s *Server) baitFirstDenomFloor() float64 {
	if s.tunableF("bait_first_denom_floor_enabled", 0) != 1 {
		return 0
	}
	raw := s.tunableF("bait_first_denom_floor", 124)
	if math.IsNaN(raw) || math.IsInf(raw, 0) || raw < 1 {
		return 124
	}
	if raw > 100000 {
		return 100000
	}
	return raw
}

// loadBaitFirstEvidence 一次性加载 companion 的每鱼每饵证据；静态数据，常驻只读。
func (s *Server) loadBaitFirstEvidence(ctx context.Context) {
	if s.DB == nil {
		return
	}
	s.baitFirstMu.Lock()
	defer s.baitFirstMu.Unlock()
	if s.baitFirstLoaded {
		return
	}
	rows, err := s.DB.SQL.QueryContext(ctx, `SELECT fish_key,bait_id,tier,evidence FROM companion_bait_fish`)
	if err != nil {
		return
	}
	defer rows.Close()
	out := map[string][]baitFirstEvidenceRow{}
	for rows.Next() {
		var fish, bait string
		var tier, ev int
		if rows.Scan(&fish, &bait, &tier, &ev) == nil {
			out[fish] = append(out[fish], baitFirstEvidenceRow{Bait: bait, Tier: tier, Evidence: ev})
		}
	}
	if err := rows.Err(); err != nil {
		return
	}
	s.baitFirstEvidence = out
	s.baitFirstLoaded = true
}

// baitFirstTier 给一条鱼的某款饵分档：companion 证据等级直接决定档位
// （3=好饵、2=中饵、1 及以下=差饵），无 companion 证据时用官服渔获占比兜底，
// 完全没有证据但规则判会吃的纯拟饵鱼在好/中之间随机，绝不进差饵。
// 旧实现按「全表排名前 1 / 2~3」分档，现网每鱼数百款证据饵下会让好/中档消失。
func (s *Server) baitFirstTier(fishKey, baitID string, c fishRollContext) int {
	ctx := s.dbCtx()
	s.loadBaitFirstEvidence(ctx)
	s.baitFirstMu.RLock()
	ev := s.baitFirstEvidence[fishKey]
	s.baitFirstMu.RUnlock()
	carnivore := s.DB != nil && carnivoreByDiet(s.cachedFishEcology(ctx, c, fishKey).DietJSON)
	if queried, ok := s.cachedBaitDefinition(ctx, c, baitDefinitionID(baitID)); ok && s.baitRejectedByCarnivoreDiet(ctx, c, fishKey, queried) {
		return baitfirst.TierBad
	}
	want := canonicalBaitID(baitID)
	// ① companion 证据等级优先；旧 id/新 id 都命中时取最好的一档。
	best, found := baitfirst.TierBad, false
	for _, e := range ev {
		if canonicalBaitID(e.Bait) != want {
			continue
		}
		if carnivore {
			if b, ok := s.cachedBaitDefinition(ctx, c, baitDefinitionID(e.Bait)); ok && plantBoilieBait(b) {
				continue
			}
		}
		tier := ExportedEvidenceTierToBaitTier(e.Tier)
		if !found || tier < best {
			best = tier
		}
		found = true
	}
	if found {
		return best
	}
	// ② 官服渔获占比兜底：>=5% 好饵、>=1% 中饵；占比缓存未命中返回 -1。
	pct := s.rf4BaitShare(ctx, fishKey, baitID)
	if pct < 0 {
		s.rf4ShareMu.RLock()
		for bait, v := range s.rf4ShareCache[fishKey] {
			if canonicalBaitID(bait) == want && v > pct {
				pct = v
			}
		}
		s.rf4ShareMu.RUnlock()
	}
	switch {
	case pct >= 5:
		return baitfirst.TierGood
	case pct >= 1:
		return baitfirst.TierMid
	}
	// ③ 完全没有证据但规则判会吃的纯拟饵鱼，好/中各半，不进差饵组。
	if pct < 0 && c.lureBait && s.lureOnlyFish(fishKey) {
		if rand.Float64() < 0.5 {
			return baitfirst.TierGood
		}
		return baitfirst.TierMid
	}
	return baitfirst.TierBad
}

func (s *Server) baitFirstTierForBaits(fishKey string, baits []string, c fishRollContext) int {
	best := baitfirst.TierBad
	for _, bait := range baits {
		if bait == "" {
			continue
		}
		if tier := s.baitFirstTier(fishKey, bait, c); tier < best {
			best = tier
		}
	}
	return best
}

func baitFirstChance(activity, happyBonus float64) float64 {
	return math.Min(1, clampFloat(activity, 0, 1)*(1+clampFloat(happyBonus, 0, .1)))
}

// lureOnlyFish 判断该鱼食性是否几乎只有拟饵（只吃拟饵的鱼无证据时随机好/中）。
func (s *Server) lureOnlyFish(fishKey string) bool {
	p := s.fishEcology(s.dbCtx(), fishKey)
	if p.DietJSON == "" {
		return false
	}
	var diet map[string]float64
	if json.Unmarshal([]byte(p.DietJSON), &diet) != nil {
		return false
	}
	lure, other := diet["lure"], 0.0
	for k, v := range diet {
		if k != "lure" && v > other {
			other = v
		}
	}
	return lure >= 0.6 && other < 0.1
}

// baitFirstDielWeight 返回当前时刻该鱼的昼夜活跃度；生态关闭时中性。
// 分母与本格候选真实权重共用本函数。
func (s *Server) baitFirstDielWeight(ctx context.Context, c fishRollContext, key string) float64 {
	if s.tunableF("fish_ecology_enabled", 0) != 1 {
		return 1
	}
	_, hour := worldDayAndHour(c.now.Unix())
	return fishDielWeight(s.cachedFishEcology(ctx, c, key), hour)
}

// baitFirstDenominatorBase 按昼夜权重对传入的基准权重求和。
// 传入的基准已完成手涂格筛选；昼夜与后台诊断接口同口径，生态开启时叠 fishDielWeight（profile.Enabled 不参与分母）。
func (s *Server) baitFirstDenominatorBase(ctx context.Context, c fishRollContext, keys []string, wts []float64) float64 {
	return ExportedBaitFirstDenomSum(keys, wts, func(key string) float64 {
		return s.baitFirstDielWeight(ctx, c, key)
	})
}

// baitFirstPointDenominator 返回本格在场鱼的基准权重和 × 昼夜，作为抽鱼分母。
// 只经手涂格筛选：WeightAt=0 的本格不出，-1 保留为全域鱼。
// 咬钩门、区域名册折算、热点、窝料、环境、食性等修正都不进分母，由分子链路各应用一次。
func (s *Server) baitFirstPointDenominator(ctx context.Context, c fishRollContext, statLoc string, keys []string, wts []float64) float64 {
	qk, qw, _ := s.applyFishPaint(ctx, statLoc, keys, wts, c)
	return s.baitFirstDenominatorBase(ctx, c, qk, qw)
}

// baitFirstCandidateTable 构造当前点位的四表候选与份额，供落饵整表抽鱼和
// 三档检查点单档抽鱼复用，保证两处口径完全一致。
// 返回值 denomBase 是本格在场鱼基准权重和（只叠昼夜），
// 分子是会吃饵候选的 Weight×Chance。
func (s *Server) baitFirstCandidateTable(ctx context.Context, c fishRollContext, statLoc string, bonus fishingSkillBonus) ([]baitfirst.Candidate, []float64, map[string]baitfirst.Candidate, float64, bool) {
	if s.DB == nil || statLoc == "" || len(c.baits) == 0 {
		return nil, nil, nil, 0, false
	}
	c.baitFirst = true
	c.skill = bonus
	s.prepareFishRollRuntime(ctx, &c, statLoc)
	roster, err := s.cachedLocRoster(ctx, c, statLoc)
	if err != nil || len(roster) == 0 {
		return nil, nil, nil, 0, false
	}
	keys := make([]string, 0, len(roster))
	wts := make([]float64, 0, len(roster))
	for _, r := range roster {
		keys = append(keys, r.FishKey)
		wts = append(wts, r.Catches)
	}
	strict := s.tunableF("fish_bait_rules_enabled", 0) == 1
	distributionEnabled := s.tunableF("fish_distribution_enabled", 0) == 1
	if ovs, oerr := s.DB.FishWeightOverrides(ctx, statLoc); oerr == nil && len(ovs) > 0 {
		seen := make(map[string]int, len(keys))
		for i, key := range keys {
			seen[key] = i
		}
		base := append([]float64(nil), wts...)
		hasPositive := false
		for key, ov := range ovs {
			i, ok := seen[key]
			if !ok {
				keys = append(keys, key)
				wts = append(wts, 0)
				i = len(wts) - 1
				seen[key] = i
			}
			if !ov.Enabled || ov.Weight <= 0 {
				wts[i] = 0
				continue
			}
			wts[i] = ov.Weight
			hasPositive = true
		}
		if !hasPositive && !strict && !distributionEnabled && s.tunableF("fish_weather_enabled", 0) != 1 {
			copy(wts, base)
			keys = keys[:len(roster)]
			wts = wts[:len(roster)]
		}
	}
	// 分母按 override 后的原始权重与本格手涂格计算，先于咬钩门、区域折算与热点，
	// 门剔除的鱼仍计入分母。keys/wts 保持原样，供后续分子链路各折算一次。
	denomBase := s.baitFirstPointDenominator(ctx, c, statLoc, keys, wts)
	if gate := s.biteGateConfig(); gate.enabled {
		keys, wts = s.applyBiteGates(ctx, keys, wts, c, gate, statLoc)
		if len(keys) == 0 {
			return nil, nil, map[string]baitfirst.Candidate{}, 0, true
		}
	}
	if zk, zw, hit := s.applyFishZoneRoster(ctx, statLoc, keys, wts, c); hit {
		keys, wts = zk, zw
		if len(keys) == 0 {
			return nil, nil, map[string]baitfirst.Candidate{}, 0, true
		}
	}
	if pk, pw, hit := s.applyFishPaint(ctx, statLoc, keys, wts, c); hit {
		keys, wts = pk, pw
		if len(keys) == 0 {
			return nil, nil, map[string]baitfirst.Candidate{}, 0, true
		}
	}
	// ── 生态化权重链（分子 = 当前实际权重）─────────────────────────────
	// 0 恒定底数（上面 roster → override → fish_paint 已完成）；
	// 1 手涂热点区零和聚团：热区内 ×hotFactor、其余活动区格 ×coldFactor，
	//   总权重（抽象鱼数）守恒；suppress/inhibit 已废弃；
	// 2 窝料轻微零和聚团；
	// 3 钓点/分布/环境/钓组软因子各作用一次；
	// 4 昼夜活跃度随分子真实权重乘一次，与分母同源；
	// 5 食性准入 + 好/中/差适口档（只决定检查点时机，无额外权重倍率）。
	s.applyFishHotspot(ctx, statLoc, keys, wts, c)
	applyFishSpotBias(keys, wts, c.runtime.spotPref, c.runtime.spotData)
	s.applyGroundbaitWeight(ctx, &c, keys, wts)
	if distributionEnabled &&
		(c.query == nil || !c.query.regional) {
		applyFishDistribution(statLoc, keys, wts, c)
	}
	for i, key := range keys {
		wts[i] *= s.baitFirstDielWeight(ctx, c, key)
		wts[i] *= s.fishBiteEnvironmentWeightEx(ctx, key, c, false)
	}

	// 会吃这款饵的鱼才进候选分子。
	allowKeys, _ := s.filterFishBaitSet(statLoc, c.baits, keys, append([]float64(nil), wts...), c.now, c)
	allowed := make(map[string]bool, len(allowKeys))
	for _, key := range allowKeys {
		allowed[key] = true
	}
	c.lureBait = false
	for _, id := range c.baits {
		b, ok := s.cachedBaitDefinition(ctx, c, id)
		if ok && b.category == 17 {
			c.lureBait = true
			break
		}
	}
	cands := make([]baitfirst.Candidate, 0, len(keys))
	byKey := map[string]baitfirst.Candidate{}
	for i, key := range keys {
		if wts[i] <= 0 || !allowed[key] {
			continue
		}
		tier := s.baitFirstTierForBaits(key, c.baits, c)
		// 开口率取鱼种基础活跃度与 Happy Hour；昼夜已随真实权重生效。
		chance := baitFirstChance(s.baitFirstBaseActivity(ctx, c, key), c.happyBite)
		cand := baitfirst.Candidate{FishKey: key, Weight: wts[i], Chance: chance, Tier: tier}
		byKey[key] = cand
		cands = append(cands, cand)
	}
	// 份额只作分子，分母用 denomBase。
	shares := baitfirst.NormalizeWeights(cands)
	return cands, shares, byKey, denomBase, true
}

// baitFirstPickFromPick 把模块抽鱼结果转成服务端预抽记录。
func baitFirstPickFromPick(p baitfirst.Pick, byKey map[string]baitfirst.Candidate) baitFirstPick {
	pick := baitFirstPick{Factor: 1}
	if !p.Good {
		pick.Empty = true
		return pick
	}
	pick.Species = p.FishKey
	if cand, ok := byKey[p.FishKey]; ok {
		pick.Tier = cand.Tier
	}
	return pick
}

// selectBaitFirstFish 落饵时整表单轮抽鱼（好→中→差顺序），全轮空返回 Empty=true。
// 多轮循环已删除，轮空交给服务端三档等待上限检查点重抽。
func (s *Server) selectBaitFirstFish(ctx context.Context, c fishRollContext, statLoc string, bonus fishingSkillBonus) baitFirstPick {
	cands, shares, byKey, denomBase, ok := s.baitFirstCandidateTable(ctx, c, statLoc, bonus)
	if !ok {
		return baitFirstPick{Factor: 1}
	}
	p := baitfirst.SequentialPick(cands, shares, denomBase, s.baitFirstDenomFloor(), rand.Float64)
	return baitFirstPickFromPick(p, byKey)
}

// selectBaitFirstTierFish 三档检查点：只抽指定饵档的鱼（分母仍是全表份额）。
// tier 取 baitfirst.TierGood/Mid/Bad；轮空返回 Empty=true，调用方等下一个到期的档。
func (s *Server) selectBaitFirstTierFish(ctx context.Context, c fishRollContext, statLoc string, bonus fishingSkillBonus, tier int) baitFirstPick {
	cands, shares, byKey, denomBase, ok := s.baitFirstCandidateTable(ctx, c, statLoc, bonus)
	if !ok {
		return baitFirstPick{Factor: 1}
	}
	p := baitfirst.PickFromTier(cands, shares, denomBase, tier, s.baitFirstDenomFloor(), rand.Float64)
	return baitFirstPickFromPick(p, byKey)
}

// armBaitFirstLureRerollLocked 路亚专用轮空重排：从 now 起隔一个独立间隔再抽，
// 不走好/中/差饵效检查点（三档上限 6/40/60s 远超路亚收线窗）。调用方需持有 st.mu。
func (s *Server) armBaitFirstLureRerollLocked(sess *Session, st *FishState, now time.Time) {
	if sess == nil || st == nil {
		return
	}
	st.BaitFirstLureReroll = true
	st.BaitFirstRerollStage = 0
	st.BaitFirstRerollBase = time.Time{}
	st.BaitFirstTierTries = [3]uint32{}
	sec := s.baitFirstLureRerollSec()
	due := now.Add(time.Duration(sec * float64(time.Second)))
	s.armBiteTimerLocked(sess.Userid, st, due)
	if s.log != nil {
		s.log.Info("饵优先路亚空轮重排", "rod", shortGUID(st.GearGuid),
			"间隔秒", roundTo(sec, 2), "抽表", due.Format(time.RFC3339))
	}
}

// rerollBaitFirstLureLocked 路亚轮空到点：重抽「整个饵效组」（整表单轮 好→中→差），
// 而不是只抽某个档位。抽中即本次咬钩、并由命中鱼档位覆盖 pacing；仍空则保持空标记、
// 按同一独立间隔继续重排。调用方需持有 st.mu。
// 返回 (hit, stillEmpty)：stillEmpty=true 表示已重新 arm 定时器，调用方应直接返回。
func (s *Server) rerollBaitFirstLureLocked(sess *Session, st *FishState, now time.Time) (bool, bool) {
	if !s.baitFirstEnabled() || sess == nil || st == nil ||
		st.BaitFirstGeneration != st.castGeneration || !st.BaitFirstEmpty ||
		!st.BaitFirstLureReroll || !rigTypeLureFamily[st.RigType] {
		return false, false
	}
	rollCtx := s.baitFirstContext(st, st.Loc, now, sess.weatherAt(st.Loc, now))
	rollCtx.happyBite = sess.currentHappyHour().BiteBonus
	statLoc := s.cachedResolveStatLoc(s.dbCtx(), rollCtx, st.Loc)
	pick := s.selectBaitFirstFish(s.dbCtx(), rollCtx, statLoc, st.Bonus)
	if pick.Empty || pick.Species == "" {
		st.EmptyStreak++
		s.armBaitFirstLureRerollLocked(sess, st, now)
		return false, true
	}
	st.BaitFirstSpecies = pick.Species
	st.BaitFirstFactor = pick.Factor
	st.BaitFirstEmpty = false
	st.BaitFirstLureReroll = false
	st.BaitFirstRerollStage = 0
	st.BaitFirstRerollBase = time.Time{}
	st.BaitFirstTierTries = [3]uint32{}
	s.applyFishPaceTier(st, pick.Tier)
	if s.log != nil {
		s.log.Info("饵优先路亚重排抽中，到点咬钩", "rod", shortGUID(st.GearGuid),
			"鱼种", pick.Species, "饵档", pick.Tier, "rig_type", st.RigType)
	}
	return true, false
}

// checkpointMaxSec 某档检查点的独立重抽周期（秒）。三档从同一落饵基准起，
// 各自每隔一个自身上限抽一次自己那档的鱼；路亚族走独立轮空重排，不进这里。
func (s *Server) checkpointMaxSec(st *FishState, stage int) float64 {
	var maxSec float64
	switch stage {
	case 1:
		maxSec = s.tunableF("pace_good_max", 60)
		if rigTypeLureFamily[st.RigType] {
			maxSec = s.tunableF("pace_lure_max", 6)
		}
	case 2:
		maxSec = s.tunableF("pace_mid_max", 60)
		if rigTypeLureFamily[st.RigType] {
			maxSec = s.tunableF("pace_lure_mid_max", 60)
		}
	default:
		maxSec = s.tunableF("pace_bad_max", 60)
		if rigTypeLureFamily[st.RigType] {
			maxSec = s.tunableF("pace_lure_bad_max", 60)
		}
	}
	if math.IsNaN(maxSec) || math.IsInf(maxSec, 0) || maxSec < 0 {
		maxSec = 60
	}
	return maxSec
}

// checkpointDueForStage 该档下一次到期的理论时刻。三档共用落饵基准，
// 第 n 次到期 = 基准 + n×本档上限，某档轮空只递增自己的 n。
func (s *Server) checkpointDueForStage(st *FishState, stage int) time.Time {
	if st == nil || stage < 1 || stage > 3 {
		return time.Time{}
	}
	period := time.Duration(s.checkpointMaxSec(st, stage) * float64(time.Second))
	return st.BaitFirstRerollBase.Add(time.Duration(uint64(st.BaitFirstTierTries[stage-1])+1) * period)
}

// nextCheckpointStage 挑下一次到期最早的档，三档每轮都参与竞争。
func (s *Server) nextCheckpointStage(st *FishState) int {
	best, bestDue := 0, time.Time{}
	for stage := 1; stage <= 3; stage++ {
		due := s.checkpointDueForStage(st, stage)
		if best == 0 || due.Before(bestDue) {
			best, bestDue = stage, due
		}
	}
	return best
}

// armBaitFirstCheckpointLocked 把定时器 arm 到下一档的到期时刻。三档从同一基准
// 各自按自身周期独立到期。
// resetBase=true 重置基准与三档计数并选最早到期的档；
// 多档同一瞬间到期时相对当前定时器顺延 500ms，保证每档有独立窗口。调用方持 st.mu。
func (s *Server) armBaitFirstCheckpointLocked(sess *Session, st *FishState, now time.Time, stage int, resetBase bool) {
	if sess == nil || st == nil {
		return
	}
	if resetBase || st.BaitFirstRerollBase.IsZero() {
		st.BaitFirstRerollBase = now
		st.BaitFirstTierTries = [3]uint32{}
		stage = s.nextCheckpointStage(st)
	}
	if stage < 1 || stage > 3 {
		stage = 1
	}
	st.BaitFirstRerollStage = stage
	maxSec := s.checkpointMaxSec(st, stage)
	name := [...]string{"", "好", "中", "差"}[stage]
	due := s.checkpointDueForStage(st, stage)
	if !resetBase && !due.After(st.BiteAt.Add(500*time.Millisecond)) {
		due = st.BiteAt.Add(500 * time.Millisecond)
	}
	if !due.After(now.Add(500 * time.Millisecond)) {
		due = now.Add(500 * time.Millisecond)
	}
	s.armBiteTimerLocked(sess.Userid, st, due)
	if s.log != nil {
		s.log.Info("饵优先空轮检查点", "rod", shortGUID(st.GearGuid), "档", name,
			"周期秒", roundTo(maxSec, 2), "第几次", st.BaitFirstTierTries[stage-1]+1,
			"抽档", due.Format(time.RFC3339),
			"基准", st.BaitFirstRerollBase.Format(time.RFC3339))
	}
}

// advanceBaitFirstCheckpointLocked 本档到期轮空：只把本档计数 +1，基准与其它档不动，
// 再 arm 到下一次到期最早的档。任一档抽中不走这里，由调用方结束等待。调用方持 st.mu。
func (s *Server) advanceBaitFirstCheckpointLocked(sess *Session, st *FishState, now time.Time) {
	stage := st.BaitFirstRerollStage
	if stage >= 1 && stage <= 3 {
		st.BaitFirstTierTries[stage-1]++
	}
	s.armBaitFirstCheckpointLocked(sess, st, now, s.nextCheckpointStage(st), false)
}

// baitFirstBaseActivity 返回鱼种自身的基础活跃度，供开口率使用。
func (s *Server) baitFirstBaseActivity(ctx context.Context, c fishRollContext, fishKey string) float64 {
	if s.tunableF("fish_ecology_enabled", 0) == 1 {
		p := s.cachedFishEcology(ctx, c, fishKey)
		return clampFloat(p.Activity, 0, 1)
	}
	// 生态关闭时仍要保留独立的天气与温度鱼口开关。
	if s.tunableF("fish_weather_enabled", 0) == 1 {
		return s.weatherFishActivity(fishKey, c)
	}
	return 1
}

func primaryBaitID(baits []string) string {
	for _, b := range baits {
		if b != "" {
			return b
		}
	}
	return ""
}

// baitFirstContext 构造预抽鱼用的判鱼上下文；位置/水层取当前已知状态。
func (s *Server) baitFirstContext(st *FishState, loc string, now time.Time, weather fishingWeather) fishRollContext {
	x, z, hasPos := st.CastPosX, st.CastPosZ, st.HasCastPos
	if !hasPos {
		x, z, hasPos = st.PosX, st.PosZ, st.HasPos
	}
	baits := []string{st.Bait}
	if s.DB != nil && st.GearGuid != "" {
		if all := s.currentBaits(s.dbCtx(), st.GearGuid); len(all) > 0 {
			baits = all
		}
	}
	boatOn, boatKnown := st.onBoatLocked(now.Unix())
	marineLayer, marineLayerKnown := s.marineContextLayer(st)
	return fishRollContext{
		x: x, z: z, hasPos: hasPos, spot: st.Spot, loc: loc, uid: st.persist.uid,
		now: now, weather: weather, rigType: st.RigType, forRig: true, skill: st.Bonus,
		onBoat: boatOn, boatKnown: boatKnown, marineLayer: marineLayer, marineLayerKnown: marineLayerKnown,
		depthCM:   st.effectiveBaitDepthCMLocked(now),
		lureLayer: st.LureLayer, lureAction: st.LureAction, lureMask: st.LureMotionMask,
		lureSpeed: st.ReelSetting, baits: baits,
	}
}
