package gameserver

import (
	"context"
	"strings"
	"testing"

	"rf4server/internal/giftpond"
	"rf4server/internal/proto"
)

// 福袋开启（4/8）：删袋发奖、800 快照、奖励池解析与权重保护。

func TestRollGiftBagRewardsGuards(t *testing.T) {
	t.Parallel()
	if _, err := rollGiftBagRewards(nil); err == nil {
		t.Fatal("空奖励池应报错")
	}
	if _, err := rollGiftBagRewards([]giftBagReward{{Silver: 1, Weight: 0}}); err == nil {
		t.Fatal("全零权重应报错")
	}
	if _, err := rollGiftBagRewards([]giftBagReward{{Silver: 1, Weight: -1}}); err == nil {
		t.Fatal("负权重应报错")
	}
	if _, err := rollGiftBagRewards([]giftBagReward{{Weight: 1}}); err == nil {
		t.Fatal("空奖励（无货币无物品）应报错")
	}
	r, err := rollGiftBagRewards([]giftBagReward{{Silver: 5000, Weight: 1}})
	if err != nil || r.Silver != 5000 {
		t.Fatalf("单条池应必中银币, got %+v err=%v", r, err)
	}
}

func TestGiftBagRewardPoolOverride(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	// 缺省池：银币 = 袋号 × 5000 分。
	pool, err := srv.giftBagRewardPool("gift_bag_3")
	if err != nil || len(pool) != 1 || pool[0].Silver != 15000 {
		t.Fatalf("缺省池错误: %+v err=%v", pool, err)
	}
	// 按袋覆盖。
	if err := db.TunableSet(ctx, giftBagRewardsKey,
		`{"default":[{"silver":100,"weight":1}],"gift_bag_7":[{"gold":2,"weight":1}]}`, "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	pool, err = srv.giftBagRewardPool("gift_bag_7")
	if err != nil || len(pool) != 1 || pool[0].Gold != 2 {
		t.Fatalf("按袋覆盖错误: %+v err=%v", pool, err)
	}
	pool, err = srv.giftBagRewardPool("gift_bag_1")
	if err != nil || len(pool) != 1 || pool[0].Silver != 100 {
		t.Fatalf("default 兜底错误: %+v err=%v", pool, err)
	}
	// 配置损坏报错。
	if err := db.TunableSet(ctx, giftBagRewardsKey, `{bad json`, "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(srv)
	if _, err := srv.giftBagRewardPool("gift_bag_1"); err == nil {
		t.Fatal("损坏配置应报错")
	}
}

func TestUseGiftBagOpensAndGrants(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8830)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	row, err := srv.CreateItem(ctx, uid, "gift_bag_1", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := db.GetProfile(ctx, uid)
	c := giftBoxTestCtx(t, srv, uid, proto.Args524(proto.U64(0), proto.Guid(row.GUID)))
	body, handled := srv.useGiftBag(c)
	if !handled || len(body) == 0 {
		t.Fatal("福袋使用未被处理")
	}
	// 袋已删，银币入账（缺省池 gift_bag_1 = 5000 分）。
	var bags int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM item WHERE uid=? AND item_id='gift_bag_1'`, uid).Scan(&bags); err != nil {
		t.Fatal(err)
	}
	if bags != 0 {
		t.Fatalf("开袋后福袋应删除, got %d", bags)
	}
	p, _ := db.GetProfile(ctx, uid)
	if got := p.Silver - before.Silver; got != 5000 {
		t.Fatalf("银币应入账 5000 分, got delta=%d", got)
	}
	raw, ok, err := db.KVGet(ctx, giftpond.NotificationKey(uid))
	if err != nil || !ok || !strings.Contains(raw, "福袋，开出：银币 50") {
		t.Fatalf("应写入右下角福袋通知: raw=%q ok=%v err=%v", raw, ok, err)
	}
	// 响应是 800 快照，f2 移除列表含福袋 GUID。
	value, _, err := proto.DecodeValue(body, 0, srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	f2 := value.Fields[2].Val
	if f2 == nil || f2.Kind != proto.KindGuidArr || len(f2.Items) != 1 || f2.Items[0].Hex != row.GUID {
		t.Fatalf("800.f2 应含被删福袋 GUID: %+v", f2)
	}
	// 再开同一 GUID（重放/连点）：福袋不在背包，走失败分支，不再发币。
	c2 := giftBoxTestCtx(t, srv, uid, proto.Args524(proto.U64(0), proto.Guid(row.GUID)))
	body2, handled2 := srv.useGiftBag(c2)
	if handled2 && len(body2) > 0 {
		p2, _ := db.GetProfile(ctx, uid)
		if got := p2.Silver - before.Silver; got != 5000 {
			t.Fatalf("重复开袋不应重复发币, got delta=%d", got)
		}
	}
}

// TestUseGiftBagIgnoresOtherItems 非福袋物品不拦截（落回礼盒/通用分支）。
func TestUseGiftBagIgnoresOtherItems(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8831)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	row, err := srv.CreateItem(ctx, uid, "mono_15065", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	c := giftBoxTestCtx(t, srv, uid, proto.Args524(proto.U64(0), proto.Guid(row.GUID)))
	if _, handled := srv.useGiftBag(c); handled {
		t.Fatal("非福袋物品不应被 useGiftBag 拦截")
	}
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM item WHERE uid=? AND guid=?`, uid, row.GUID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("非福袋物品不应被删除")
	}
}

func TestAdminGiftBagRewardsAndStyleFallback(t *testing.T) {
	s, db := newBundleTestServer(t)
	ctx := context.Background()
	for _, raw := range []string{`[{"silver":-1,"weight":1}]`, `[{"silver":5,"wieght":1}]`, `[{"item":"missing_reward_xyz","weight":1}]`, `{"gift_bag_typo":[{"gold":1,"weight":1}]}`} {
		if ValidateGiftBagRewards(ctx, db, raw) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	raw := `{"gift_bag_15":[{"item":"gift_bag_1","weight":1}]}`
	if err := ValidateGiftBagRewards(ctx, db, raw); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, giftBagRewardsKey, raw, "test"); err != nil {
		t.Fatal(err)
	}
	expireTunables(s)
	r, err := s.openGiftBag("gift_bag_ny24_ex_7")
	if err != nil || r.Item != "gift_bag_1" {
		t.Fatalf("style reward %v, %v", r, err)
	}
	r, err = s.openGiftBag("gift_bag_2")
	if err != nil || r.Silver != 10000 {
		t.Fatalf("fallback %v, %v", r, err)
	}
}
