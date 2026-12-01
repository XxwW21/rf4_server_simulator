package gameserver

import (
	"context"
	"testing"
)

// 福袋到手结算：发袋不发鱼、回执幂等、每日计数同事务。

func TestSettleNativeGiftCatchGrantsOnce(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8820)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{FishGUID: "ffffffffffffffffffffffffffffffff", Species: giftCarrierSpecies,
		GiftBagID: "gift_bag_7", WeightG: 1200, LocLevel: giftPondMapKey}
	res, err := srv.settleNativeGiftCatch(ctx, uid, fish, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.replayed || len(res.giftPondItems) != 1 {
		t.Fatalf("首次结算应发袋且非重放: %+v", res)
	}
	if res.totalXP != 0 || res.silver != 0 {
		t.Fatalf("福袋结算经验/银币必须为 0, got xp=%d silver=%d", res.totalXP, res.silver)
	}
	// 背包里有福袋，经验不变。
	var bags int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM item WHERE uid=? AND item_id='gift_bag_7'`, uid).Scan(&bags); err != nil {
		t.Fatal(err)
	}
	if bags != 1 {
		t.Fatalf("背包应有 1 个福袋, got %d", bags)
	}
	p, _ := db.GetProfile(ctx, uid)
	if p.XP != 0 {
		t.Fatalf("福袋结算不应加经验, got %d", p.XP)
	}
	// 每日计数 +1。
	if got := srv.giftPondDailyCount(ctx, uid); got != 1 {
		t.Fatalf("日计数应为 1, got %d", got)
	}
	// 重放：同一 FishGUID 再结算不重复发袋、不加计数。
	res2, err := srv.settleNativeGiftCatch(ctx, uid, fish, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.replayed {
		t.Fatal("重放应命中回执")
	}
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM item WHERE uid=? AND item_id='gift_bag_7'`, uid).Scan(&bags); err != nil {
		t.Fatal(err)
	}
	if bags != 1 {
		t.Fatalf("重放后背包仍应只有 1 个福袋, got %d", bags)
	}
	if got := srv.giftPondDailyCount(ctx, uid); got != 1 {
		t.Fatalf("重放后日计数应仍为 1, got %d", got)
	}
	// 不写 catch_log（福袋不是鱼，不进图鉴口径）。
	var logs int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM catch_log WHERE uid=?`, uid).Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if logs != 0 {
		t.Fatalf("福袋结算不应写 catch_log, got %d", logs)
	}
}

func TestSettleNativeGiftCatchMissingBagDef(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8821)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{FishGUID: "11111111111111111111111111111111", Species: giftCarrierSpecies,
		GiftBagID: "gift_bag_not_exist", LocLevel: giftPondMapKey}
	if _, err := srv.settleNativeGiftCatch(ctx, uid, fish, 1); err == nil {
		t.Fatal("物品定义缺失时结算应失败，不能静默发袋")
	}
	// 失败不落回执、不计数。
	if got := srv.giftPondDailyCount(ctx, uid); got != 0 {
		t.Fatalf("失败后日计数应为 0, got %d", got)
	}
}
