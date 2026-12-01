package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// 福袋池塘开关与门控（纯逻辑 + 真实 SQLite 计数）。

// expireTunables 强制 tunables 热更缓存过期（测试中改完 tunable 立即生效）。
func expireTunables(srv *Server) {
	srv.invalidateTunables()
}

func TestGiftPondActiveGates(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8801)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// 默认关：地图对了也不出。
	if srv.giftPondActive(ctx, uid, giftPondMapKey) {
		t.Fatal("开关默认关闭时不应出袋")
	}
	if err := db.TunableSet(ctx, giftPondEnabledKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	// 开 + 非池塘图：不出。
	if srv.giftPondActive(ctx, uid, "level_001_lake") {
		t.Fatal("非福袋池塘不应出袋")
	}
	// 开 + 池塘图：出。
	if !srv.giftPondActive(ctx, uid, giftPondMapKey) {
		t.Fatal("福袋池塘开启后应出袋")
	}
	// 旧每日上限只保留统计，不再阻止出袋。
	if err := db.TunableSet(ctx, giftPondDailyLimitKey, "2", "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	if err := db.KVSet(ctx, giftPondDailyKey(uid, giftPondDailyWindow(time.Now())), "2"); err != nil {
		t.Fatal(err)
	}
	if !srv.giftPondActive(ctx, uid, giftPondMapKey) {
		t.Fatal("每日计数达到旧上限后仍应出袋")
	}
}

func TestGiftPondActiveIgnoresDailyLimit(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8804)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, giftPondEnabledKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, giftPondDailyLimitKey, "10", "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.KVSet(ctx, giftPondDailyKey(uid, giftPondDailyWindow(time.Now())), "10"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	if got := srv.giftPondDailyLimit(); got != 0 {
		t.Fatalf("福袋每日上限应关闭，got %d", got)
	}
	if !srv.giftPondActive(ctx, uid, giftPondMapKey) {
		t.Fatal("计数达到旧上限后仍应继续出福袋")
	}
}

func TestMaybeMarkGiftBagCatch(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8802)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, giftPondEnabledKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	fish := &RolledFish{FishGUID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Species: "perch", Grade: 2,
		WeightG: 640, LocLevel: giftPondMapKey, Name: "河鲈"}
	if !srv.maybeMarkGiftBagCatch(ctx, uid, fish) {
		t.Fatal("池塘图开启后应命中福袋载体")
	}
	if fish.GiftBagID != "gift_bag_4" {
		t.Fatalf("福袋池塘应固定出 gift_bag_4, got %s", fish.GiftBagID)
	}
	if fish.Species != giftCarrierSpecies || fish.GiftBagID == "" || fish.Name != giftBagSpeciesName {
		t.Fatalf("载体标记错误: species=%s bag=%s name=%s", fish.Species, fish.GiftBagID, fish.Name)
	}
	if fish.WeightG != 640 {
		t.Fatalf("载体应沿用原鱼重量, got %d", fish.WeightG)
	}
	// 其他图不标记。
	other := &RolledFish{FishGUID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Species: "perch", LocLevel: "level_001_lake"}
	if srv.maybeMarkGiftBagCatch(ctx, uid, other) {
		t.Fatal("非池塘图不应标记福袋")
	}
	if other.GiftBagID != "" || other.Species != "perch" {
		t.Fatalf("非池塘鱼被污染: %+v", other)
	}
}

// TestGiftPondAlwaysGeneratesBag4 连续多杆都固定生成 gift_bag_4。
func TestGiftPondAlwaysGeneratesBag4(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8803)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, giftPondEnabledKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, giftPondDailyLimitKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	// 计数只保留统计，不影响指定袋和后续正常派袋。
	if err := db.KVSet(ctx, giftPondDailyKey(uid, giftPondDailyWindow(time.Now())), "9"); err != nil {
		t.Fatal(err)
	}
	for i, guid := range []string{
		"cccccccccccccccccccccccccccccccc",
		"dddddddddddddddddddddddddddddddd",
		"ffffffffffffffffffffffffffffffff",
	} {
		fish := &RolledFish{FishGUID: guid, Species: "perch", LocLevel: giftPondMapKey}
		if !srv.maybeMarkGiftBagCatch(ctx, uid, fish) {
			t.Fatalf("第 %d 杆应出福袋", i+1)
		}
		if fish.GiftBagID != "gift_bag_4" {
			t.Fatalf("第 %d 杆应固定出 gift_bag_4, got %s", i+1, fish.GiftBagID)
		}
	}
	// 开关关闭时不出袋。
	if err := db.TunableSet(ctx, giftPondEnabledKey, "0", "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	fish3 := &RolledFish{FishGUID: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", Species: "perch", LocLevel: giftPondMapKey}
	if srv.maybeMarkGiftBagCatch(ctx, uid, fish3) {
		t.Fatal("开关关闭时不应出袋")
	}
}

func TestGiftPondTravelAndSpawnProp(t *testing.T) {
	s, db := newBundleTestServer(t)
	ctx := context.Background()
	if got := travelLevelKey("level_ban"); got != "level_ban" {
		t.Fatalf("pond travel resolved to %q", got)
	}
	if err := db.TunableSet(ctx, giftPondEnabledKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(s)
	sess := newProbeSess(s)
	uid := sess.Userid
	s.setLevel(uid, "level_ban")
	f := s.rollFishWithRules("level_ban", "worm_01", 0, neutralFishingSkillBonus(), fishRollContext{uid: uid})
	if f == nil || f.WeightG != 500 {
		t.Fatalf("pond bite: %+v", f)
	}
	if !s.maybeMarkGiftBagCatch(ctx, uid, f) || f.GiftBagID != "gift_bag_4" {
		t.Fatalf("gift item %q", f.GiftBagID)
	}
	tree := s.buildFish27(f, f.FishGUID, f.FishGUID, 1)
	prop := tree.Fields[24].Val
	if tree.Fields[1].StrOr() != "perch" || prop == nil || prop.TypeID != 1131 || prop.Fields[0].StrOr() != "gift_bag_4" || prop.Fields[1].U32() != 500 {
		t.Fatalf("invalid pond spawn: %+v", prop)
	}
	st := s.stateFor(uid)
	st.mu.Lock()
	st.Pending, st.Hooked = f, true
	st.mu.Unlock()
	body, handled := s.fishingEndSettle(&Ctx{Sess: sess, Main: 14, Sub: 4, CallID: 1, ExpectResponse: true, Log: logging.Discard()})
	if !handled || len(body) == 0 {
		t.Fatal("missing settlement")
	}
	result, _, err := proto.DecodeValue(body, 0, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Fields[0].Val.Items) != 0 || len(result.Fields[8].Val.Items) != 1 || st.Pending != nil {
		t.Fatal("expected one bag reward, no fish result and a cleared rod")
	}
	if s.giftPondDailyCount(ctx, uid) != 1 {
		t.Fatal("bag was not settled")
	}
}
