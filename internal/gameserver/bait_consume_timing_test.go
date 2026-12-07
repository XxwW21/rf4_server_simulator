package gameserver

// 扣饵时机回归（specs/changes/bait-consume-fight-end）：
// 中鱼确认（14/11）瞬间扣饵会推送 4/21 + 竿树重建 4/22，正好落进客户端搏鱼
// ctor 的挂载态读取窗口（f5 去饵 + flags=定义基值缺挂载运行位）→ 钩组/传动
// 链构造失败 → f4=0 秒脱。扣饵必须挪到搏鱼终局（14/12/14/5/14/6/14/4），
// 四个出口共享 txn(uid,'bait_bite',FishGUID) 幂等键。

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

// 带饵钩 14/11 中鱼确认：饵实例仍在钩上、来源库存不扣、无 4/21 扣饵推送。
func TestHookConfirmDoesNotConsumeOrPushBait(t *testing.T) {
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess, _ := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	mountHookForBaitTest(t, s, rod.GUID, 0)
	source, child := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "crucian", Grade: 1,
		WeightG: 500, LengthM: .25, BaitsKnown: true, BaitGUIDs: child}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Loc = "unknown-map"
	st.Bait = "worm_01"
	st.CastActive, st.InWater = true, true
	st.Pending, st.PushSent, st.Hooked = fish, true, false
	st.mu.Unlock()

	if _, ok := hFishingHooked(&Ctx{Sess: sess, Main: 14, Sub: 11, Log: logging.Discard()}); !ok {
		t.Fatal("14/11 hook confirmation was not handled")
	}
	// 挂饵时已拆堆预留 1 份（来源堆 5→4），中鱼确认不扣饵：来源堆不变、
	// 预留子实例仍在钩上。
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("14/11 hook confirmation consumed bait: %+v", row)
	}
	if row, _ := db.GetItemByGUID(t.Context(), child); row == nil {
		t.Fatal("14/11 hook confirmation removed the mounted bait child")
	}
}

func TestSpitOutKeepsBaitAndRebitesOnSameRod(t *testing.T) {
	s, db := newRigTestServer(t)
	sess, _ := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	uid := sess.Userid
	s.setLevel(uid, evLocCopper)
	setWeatherTestTunable(t, s, "bite_delay_fixed", "60")

	var rods [3]string
	var fish [3]*RolledFish
	var states [3]*FishState
	var firstBait string
	castAt := time.Now().Add(-2 * time.Minute)
	for i := range rods {
		rods[i] = baitTestRod(t, s)
		hook := mountHookForBaitTest(t, s, rods[i], 0)
		_, bait := baitTestMount(t, s, rods[i], "dough_honey", 5, 350)
		if i == 0 {
			firstBait = bait
		}
		fish[i] = &RolledFish{
			FishGUID: newFishGUID(), GearGUID: rods[i], Species: "c.carp", Grade: 1,
			WeightG: 500, LengthM: .25, HookGUID: hook, BaitsKnown: true, BaitGUIDs: bait,
		}
		st := s.selectFishingRod(uid, rods[i])
		st.mu.Lock()
		st.RigType, st.Loc, st.Bait = 12, "loc18_11", "dough_honey"
		st.CastActive, st.InWater, st.CastTs = true, true, castAt
		st.Pending, st.PushSent, st.Hooked = fish[i], true, i != 0
		st.mu.Unlock()
		states[i] = st
	}

	hook := rigRequestTree(t, proto.Guid(rods[0]), proto.Guid(fish[0].FishGUID),
		wiregen.MustMakeObj("ogcmpcbkgep", nil), proto.U32(1))
	if _, ok := hFishingHooked(miscCtx(sess, 14, 11, hook)); !ok || !fish[0].HookConfirmed {
		t.Fatal("first rod did not confirm the bite")
	}
	left := rigRequestTree(t, proto.Guid(rods[0]), proto.Guid(fish[0].FishGUID),
		wiregen.MustMakeObj("lhicjpmglbo", map[int]*proto.Value{0: proto.U32(1)}))
	if _, ok := hFishingLeft(miscCtx(sess, 14, 12, left)); !ok {
		t.Fatal("spit-out was not handled")
	}

	first := states[0]
	first.mu.Lock()
	waiting := first.CastActive && first.InWater && !first.Hooked && !first.Resolved &&
		first.Pending == nil && first.biteTimer != nil && first.CastTs.Equal(castAt)
	ticket := fishingTimerTicket{first.castGeneration, first.biteTicket}
	first.mu.Unlock()
	if !waiting {
		t.Fatal("first rod did not schedule the next bite on the original cast")
	}
	s.onRodBiteTimerTicket(uid, first, ticket)
	first.mu.Lock()
	next, pushed, resolved := first.Pending, first.PushSent, first.Resolved
	first.mu.Unlock()
	if next == nil || next.FishGUID == fish[0].FishGUID || !pushed || resolved {
		t.Fatalf("first rod failed to dispatch a new bite after spit-out: fish=%v pushed=%v resolved=%v", next, pushed, resolved)
	}
	if bait := mustItem(t, db, firstBait); bait.RigGUID != rods[0] || baitQuantity(bait) != 1 {
		t.Fatalf("first rod did not retain the last unit of mounted bait: %+v", bait)
	}
	leftCtx := miscCtx(sess, 14, 12, left)
	hFishingLeft(leftCtx)
	first.mu.Lock()
	sameFish := first.Pending == next
	first.mu.Unlock()
	if !sameFish {
		t.Fatal("replayed spit-out cleared the next fish")
	}
	for i, st := range states[1:] {
		st.mu.Lock()
		sameFish := st.Pending == fish[i+1] && st.Hooked && st.CastActive
		st.mu.Unlock()
		if !sameFish {
			t.Fatalf("spit-out changed the state of rod %d", i+2)
		}
	}
}

// 14/12 跑鱼终局：扣一次饵、4/21 在终局到达；重复终局不重复扣；rebait:0 保留。
func TestEscapeConsumesBaitOnceAfterFight(t *testing.T) {
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess, gc := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	mountHookForBaitTest(t, s, rod.GUID, 0)
	source, child := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "crucian", Grade: 1,
		WeightG: 500, LengthM: .25, BaitsKnown: true, BaitGUIDs: child}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Loc = "unknown-map"
	st.Bait = "worm_01"
	st.CastActive, st.InWater = true, true
	st.Pending, st.PushSent, st.Hooked = fish, true, true
	st.Resolved = false
	st.mu.Unlock()

	left := rigRequestTree(t, proto.Guid(rod.GUID), proto.Guid(fish.FishGUID),
		wiregen.MustMakeObj("lhicjpmglbo", map[int]*proto.Value{0: proto.U32(2)}))
	if _, ok := hFishingLeft(miscCtx(sess, 14, 12, left)); !ok {
		t.Fatal("14/12 fish-left was not handled")
	}
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("fight end did not consume exactly one unit: %+v", row)
	}
	if row, _ := db.GetItemByGUID(t.Context(), child); row != nil {
		t.Fatalf("consumed bait child still exists: %+v", row)
	}
	// 终局扣饵必须推 4/21（饵消失），客户端此时已离开搏鱼态。终局推送集合
	// 有界（播报 + 4/21 + 竿树重建），awaitPushEnvelope 超时即失败。
	sawBaitRemoval := false
	for !sawBaitRemoval {
		env := awaitPushEnvelope(t, gc)
		if env.Main == 4 && env.Sub == 21 {
			sawBaitRemoval = true
		}
	}
	// 重复 14/12：幂等键挡住，不再扣。
	if _, ok := hFishingLeft(miscCtx(sess, 14, 12, left)); !ok {
		t.Fatal("replayed 14/12 was not handled")
	}
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("replayed fight end consumed another unit: %+v", row)
	}
	var debits int
	if err := db.SQL.QueryRowContext(t.Context(), `SELECT count(*) FROM txn WHERE uid=? AND kind='bait_bite' AND guid=?`, uid, fish.FishGUID).Scan(&debits); err != nil {
		t.Fatal(err)
	}
	if debits != 1 {
		t.Fatalf("replayed escape recorded %d bait debits, want 1", debits)
	}
	// 终局扣饵写 rebait:0（含 hook 归属的 JSON 形态），下一竿自动补同种饵的循环保留。
	var rebait string
	if err := db.SQL.QueryRow(`SELECT value FROM rod_setting WHERE guid=? AND key='rebait:0'`, rod.GUID).Scan(&rebait); err != nil {
		t.Fatalf("rebait:0 setting missing after fight-end consumption: %v", err)
	}
	if !strings.Contains(rebait, "worm_01") {
		t.Fatalf("rebait:0 = %q, want worm_01 request", rebait)
	}
}

// 14/5 入护终局扣一次；随后的 14/4 不重复扣。
func TestKeepConsumesBaitOnce(t *testing.T) {
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess, _ := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	mountHookForBaitTest(t, s, rod.GUID, 0)
	source, child := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "crucian", Grade: 1,
		WeightG: 500, LengthM: .25, XP: 10, Silver: 1,
		BaitsKnown: true, BaitGUIDs: child}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Loc = "unknown-map"
	st.Bait = "worm_01"
	st.CastActive, st.InWater = true, true
	st.Pending, st.PushSent, st.Hooked = fish, true, true
	st.Resolved = false
	st.mu.Unlock()

	// 14/5 入护（args 带 FishGUID）。
	keepCtx := &Ctx{Sess: sess, Main: 14, Sub: 5, ExpectResponse: true, Log: logging.Discard()}
	keepCtx.Tree = proto.Args(proto.S("524"), proto.Guid(rod.GUID), proto.Guid(fish.FishGUID))
	if _, ok := s.fishingKeep(keepCtx); !ok {
		t.Fatal("14/5 keep was not handled")
	}
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("keep did not consume exactly one unit: %+v", row)
	}
	// 14/4 收竿结算：pending 已清（hasFish=false），不重复扣；结算内置的
	// 自动补饵按 rebait:0 从来源堆再预留 1 份（4→3）并挂回钩上。
	endCtx := &Ctx{Sess: sess, Main: 14, Sub: 4, ExpectResponse: true, Log: logging.Discard()}
	if body, ok := s.fishingEndSettle(endCtx); !ok || len(body) == 0 {
		t.Fatalf("14/4 was not handled: ok=%v", ok)
	}
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 3 {
		t.Fatalf("14/4 after keep: source stack = %+v, want 3 (rebait reserved one)", row)
	}
	if got := len(s.currentBaits(t.Context(), rod.GUID)); got != 1 {
		t.Fatalf("14/4 auto-rebait should mount 1 bait, got %d", got)
	}
}

// 海钓 rigType=50 的 14/9 抬竿确认（评审 P1 修复回归）：确认瞬间不扣饵、
// 天然饵子实例仍在钩上，由该鱼终局按 FishGUID 幂等键扣除。
func TestMarineStrikeDoesNotConsumeMountedBait(t *testing.T) {
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess, _ := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	// 本测试只盯饵耗幂等：atl_cod g2 4200g 官服 XP=13229 足以连升触发升级礼物
	// （6 级 = worm_01×30）并入饵堆，污染 4→3 断言，故关闭。
	if err := db.TunableSet(t.Context(), "level_gifts_enabled", "0", "test"); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(t.Context(), uid, rod.GUID, 50) {
		t.Fatal("marine rig rejected")
	}
	mountHookForBaitTest(t, s, rod.GUID, 0)
	source, child := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "atl_cod", Grade: 2,
		WeightG: 4200, LengthM: .4, BaitsKnown: true, BaitGUIDs: child}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Loc = "unknown-map"
	st.Bait = "worm_01"
	st.RigType, st.CastActive, st.InWater = 50, true, true
	st.Pending, st.PushSent, st.Hooked = fish, true, false
	st.Resolved = false
	st.mu.Unlock()

	if _, ok := hFishingPull(miscCtx(sess, 14, 9, nil)); !ok {
		t.Fatal("14/9 marine strike was not handled")
	}
	// 确认瞬间：来源堆不动（挂饵已预留 5→4）、天然饵子实例仍在钩上。
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("marine strike consumed the mounted bait before fight end: %+v", row)
	}
	if row, _ := db.GetItemByGUID(t.Context(), child); row == nil {
		t.Fatal("marine strike removed the mounted bait child before fight end")
	}
	// 终局（14/12）扣一次。
	if _, ok := hFishingLeft(&Ctx{Sess: sess, Main: 14, Sub: 12, Log: logging.Discard()}); !ok {
		t.Fatal("14/12 fish-left was not handled")
	}
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("fight end did not consume exactly one unit: %+v", row)
	}
	if row, _ := db.GetItemByGUID(t.Context(), child); row != nil {
		t.Fatalf("consumed bait child still exists after fight end: %+v", row)
	}
}

// 多钩额外鱼的 14/11 确认（评审 P1 修复回归）：确认瞬间不扣饵，额外鱼的饵
// 由 14/4 多钩结算（settleExtraOnReelIn）按 FishGUID 幂等键兜底扣除。
func TestExtraFishHookConfirmDoesNotConsumeBait(t *testing.T) {
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess, _ := newTunnelProbe(t, s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	// 本测试只盯饵耗幂等：atl_cod g2 4200g 官服 XP=13229 足以连升触发升级礼物
	// （6 级 = worm_01×30）并入饵堆，污染 4→3 断言，故关闭。
	if err := db.TunableSet(t.Context(), "level_gifts_enabled", "0", "test"); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(t.Context(), uid, rod.GUID, 50) {
		t.Fatal("marine rig rejected")
	}
	mountHookForBaitTest(t, s, rod.GUID, 0)
	source, child := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)

	main := &RolledFish{FishGUID: newFishGUID(), Species: "atl_cod", Grade: 2,
		WeightG: 4200, LengthM: .4, BaitsKnown: true, BaitGUIDs: child}
	extra := &RolledFish{FishGUID: newFishGUID(), Species: "p_zubatka", Grade: 1,
		WeightG: 800, LengthM: .25, HookGUID: "", BaitsKnown: true, BaitGUIDs: child}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Loc = "unknown-map"
	st.Bait = "worm_01"
	st.RigType, st.CastActive, st.InWater = 50, true, true
	st.Pending, st.PushSent, st.Hooked = main, true, true
	st.Resolved = false
	st.Extra = []*RolledFish{extra}
	st.mu.Unlock()

	// 客户端为额外鱼发 14/11（args 含额外鱼 GUID）。
	extraCtx := miscCtx(sess, 14, 11, rigRequestTree(t, proto.Guid(rod.GUID), proto.Guid(extra.FishGUID)))
	if _, ok := hFishingHooked(extraCtx); !ok {
		t.Fatal("14/11 extra-fish confirm was not handled")
	}
	// 确认瞬间：饵仍在钩上。
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 4 {
		t.Fatalf("extra-fish confirm consumed the mounted bait: %+v", row)
	}
	if row, _ := db.GetItemByGUID(t.Context(), child); row == nil {
		t.Fatal("extra-fish confirm removed the mounted bait child")
	}
	// 14/4 多钩结算：主鱼 + 额外鱼一起终局；饵按幂等键只扣一次，
	// 结算内置补饵再预留 1 份（4→3）。
	st.mu.Lock()
	st.Hooked = true
	st.mu.Unlock()
	endCtx := &Ctx{Sess: sess, Main: 14, Sub: 4, ExpectResponse: true, Log: logging.Discard()}
	if body, ok := s.fishingEndSettle(endCtx); !ok || len(body) == 0 {
		t.Fatalf("14/4 was not handled: ok=%v", ok)
	}
	if row, _ := db.GetItemByGUID(t.Context(), source); row == nil || baitQuantity(row) != 3 {
		t.Fatalf("14/4 multi-hook settle: source = %+v, want 3 (one unit + one rebait reserve)", row)
	}
}

func TestExtraFishLeaveBait(t *testing.T) {
	t.Run("spit-out retains bait", func(t *testing.T) {
		testExtraFishLeaveBait(t, 1, true)
	})
	t.Run("escape consumes bait", func(t *testing.T) {
		testExtraFishLeaveBait(t, 2, false)
	})
}

func testExtraFishLeaveBait(t *testing.T, status uint32, wantBait bool) {
	t.Helper()
	s, db := newRigTestServer(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFishingRecoveryTimers(s) })
	sess := newProbeSess(s)
	s.sessions[sess.ID] = sess
	uid := sess.Userid
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}

	rod, err := s.CreateItem(t.Context(), uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(t.Context(), uid, rod.GUID, 50) {
		t.Fatal("marine rig rejected")
	}
	mountHookForBaitTest(t, s, rod.GUID, 0)
	extraHook := mountHookForBaitTest(t, s, rod.GUID, 1)
	_, mainChild := baitTestMount(t, s, rod.GUID, "worm_01", 5, 350)
	_, extraChild := baitTestMount(t, s, rod.GUID, "worm_01", 5, 351)

	main := &RolledFish{FishGUID: newFishGUID(), Species: "atl_cod", Grade: 2,
		WeightG: 4200, LengthM: .4, BaitsKnown: true, BaitGUIDs: mainChild}
	extra := &RolledFish{FishGUID: newFishGUID(), Species: "p_zubatka", Grade: 1,
		WeightG: 800, LengthM: .25, HookGUID: extraHook, HookConfirmed: true,
		BaitsKnown: true, BaitGUIDs: extraChild}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Loc = "unknown-map"
	st.Bait = "worm_01"
	st.RigType, st.CastActive, st.InWater = 50, true, true
	st.Pending, st.PushSent, st.Hooked = main, true, true
	st.Resolved = false
	st.Extra = []*RolledFish{extra}
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		st.cancelBiteTimerLocked()
		st.cancelPendingTimerLocked()
		st.mu.Unlock()
	})

	tree := rigRequestTree(t, proto.Guid(rod.GUID), proto.Guid(extra.FishGUID),
		wiregen.MustMakeObj("lhicjpmglbo", map[int]*proto.Value{0: proto.U32(status)}))
	if _, ok := hFishingLeft(miscCtx(sess, 14, 12, tree)); !ok {
		t.Fatal("14/12 extra-fish leave was not handled")
	}
	st.mu.Lock()
	st.cancelBiteTimerLocked()
	st.cancelPendingTimerLocked()
	st.mu.Unlock()
	row, err := db.GetItemByGUID(t.Context(), extraChild)
	if err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	if haveBait := row != nil; haveBait != wantBait {
		t.Fatalf("extra fish leave status %d: mounted bait present=%v, want %v", status, haveBait, wantBait)
	}
	if row, _ := db.GetItemByGUID(t.Context(), mainChild); row == nil {
		t.Fatal("extra-fish terminal consumed the main fish bait")
	}
	st.mu.Lock()
	left := len(st.Extra)
	mainStillHooked := st.Pending == main && st.Hooked
	st.mu.Unlock()
	if !mainStillHooked {
		t.Fatal("extra-fish leave changed the main fish")
	}
	if left != 0 {
		t.Fatalf("escaped extra fish still in queue: %d", left)
	}
}
