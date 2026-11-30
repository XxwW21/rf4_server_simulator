package gameserver

import (
	"context"
	"strings"
	"testing"
)

// 结算时读一次余额，便于断言增量。
func walletOf(t *testing.T, uid int64, srv *Server) (int64, int64) {
	t.Helper()
	var silver, gold int64
	if err := srv.DB.SQL.QueryRow(`SELECT silver,gold FROM profile WHERE uid=?`, uid).Scan(&silver, &gold); err != nil {
		t.Fatal(err)
	}
	return silver, gold
}

func rewardTxnCount(t *testing.T, uid int64, srv *Server) int {
	t.Helper()
	var n int
	if err := srv.DB.SQL.QueryRow(`SELECT COUNT(*) FROM txn WHERE uid=? AND kind='reward'`, uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func rewardMailCount(t *testing.T, uid int64, srv *Server) int {
	t.Helper()
	var n int
	if err := srv.DB.SQL.QueryRow(`SELECT COUNT(*) FROM mail WHERE uid=? AND sender=0`, uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// 奖杯鱼：默认奖励 5000 银币 + 5 金币，随结算入账并发系统邮件；
// 同一尾鱼重放结算不得重复发放（结算与终态契约 §1）。
func TestCatchRewardTrophyCreditsOnceAndMails(t *testing.T) {
	srv, db := newProgressSrv(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Name: "河鲈", Grade: 3, WeightG: 1234}
	silver0, gold0 := walletOf(t, uid, srv) // 新档自带初始银币（迁移 00001 默认 5000），断言用增量
	if r := srv.settleCatchXP(ctx, uid, fish, 1); r == nil {
		t.Fatal("结算失败")
	}
	silver, gold := walletOf(t, uid, srv)
	if silver-silver0 != 500000 || gold-gold0 != 500 {
		t.Fatalf("默认奖励应为 5000 银币 + 5 金币（500000/500 分），实得 +%d/+%d 分", silver-silver0, gold-gold0)
	}
	if n := rewardTxnCount(t, uid, srv); n != 1 {
		t.Fatalf("应有一条 reward 流水，实有 %d", n)
	}
	if n := rewardMailCount(t, uid, srv); n != 1 {
		t.Fatalf("应有一封系统邮件，实有 %d", n)
	}
	var text string
	if err := db.SQL.QueryRow(`SELECT text FROM mail WHERE uid=? AND sender=0`, uid).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "奖杯鱼") || !strings.Contains(text, "银币 +5000") {
		t.Fatalf("邮件正文缺少档位或金额: %q", text)
	}
	if !strings.Contains(text, "「河鲈」") {
		t.Fatalf("邮件正文缺少鱼名: %q", text)
	}

	// 重放同一尾鱼：余额、流水、邮件都不能翻倍。
	if r := srv.settleCatchXP(ctx, uid, fish, 1); r == nil {
		t.Fatal("重放结算失败")
	}
	silver, gold = walletOf(t, uid, srv)
	if silver-silver0 != 500000 || gold-gold0 != 500 {
		t.Fatalf("重放后奖励被重复发放: +%d/+%d 分", silver-silver0, gold-gold0)
	}
	if n := rewardTxnCount(t, uid, srv); n != 1 {
		t.Fatalf("重放后 reward 流水变为 %d 条", n)
	}
	if n := rewardMailCount(t, uid, srv); n != 1 {
		t.Fatalf("重放后系统邮件变为 %d 封", n)
	}
}

// 蓝冠鱼只发蓝冠档（高档替代），且后台覆盖值生效。
func TestCatchRewardBluecrownTierAndOverride(t *testing.T) {
	srv, db := newProgressSrv(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, bluecrownRewardSilverKey, "777", "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, bluecrownRewardGoldKey, "3", "test"); err != nil {
		t.Fatal(err)
	}
	// tunableF 有 30 秒缓存：清掉让下次读取重新装载。
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunText = nil
	srv.tunMu.Unlock()

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Name: "河鲈", Grade: 4, WeightG: 2345}
	silver0, gold0 := walletOf(t, uid, srv)
	if r := srv.settleCatchXP(ctx, uid, fish, 1); r == nil {
		t.Fatal("结算失败")
	}
	silver, gold := walletOf(t, uid, srv)
	if silver-silver0 != 77700 || gold-gold0 != 300 {
		t.Fatalf("蓝冠覆盖奖励应为 777/3 个（77700/300 分），实得 +%d/+%d 分", silver-silver0, gold-gold0)
	}
	var text string
	if err := db.SQL.QueryRow(`SELECT text FROM mail WHERE uid=? AND sender=0`, uid).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "蓝冠鱼") {
		t.Fatalf("邮件正文应为蓝冠档: %q", text)
	}
}

// 某一种货币配成 0 时邮件不展示该币种；鱼种名查不到时降级为不带名称的文案。
func TestCatchRewardMailZeroHiddenAndNameFallback(t *testing.T) {
	srv, db := newProgressSrv(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, trophyRewardGoldKey, "0", "test"); err != nil {
		t.Fatal(err)
	}
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunText = nil
	srv.tunMu.Unlock()

	// Name 留空（真实结算路径如此），鱼种名表在测试库不存在 → 文案降级。
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 3, WeightG: 1234}
	if r := srv.settleCatchXP(ctx, uid, fish, 1); r == nil {
		t.Fatal("结算失败")
	}
	var text string
	if err := db.SQL.QueryRow(`SELECT text FROM mail WHERE uid=? AND sender=0`, uid).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "金币") {
		t.Fatalf("金币为 0 不应展示: %q", text)
	}
	if !strings.Contains(text, "银币 +5000") {
		t.Fatalf("应展示银币明细: %q", text)
	}
	if strings.Contains(text, "「」") {
		t.Fatalf("鱼名为空不应出现空书名号: %q", text)
	}
}
// 普通鱼不发；开关关闭时奖杯鱼也不发。
func TestCatchRewardSkipsNonTrophyAndDisabled(t *testing.T) {
	srv, db := newProgressSrv(t)
	ctx := context.Background()
	const uid = int64(1000001)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}

	normal := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 2, WeightG: 642}
	if r := srv.settleCatchXP(ctx, uid, normal, 1); r == nil {
		t.Fatal("结算失败")
	}
	if n := rewardTxnCount(t, uid, srv); n != 0 || rewardMailCount(t, uid, srv) != 0 {
		t.Fatal("普通鱼不应发奖励")
	}

	if err := db.TunableSet(ctx, trophyRewardEnabledKey, "0", "test"); err != nil {
		t.Fatal(err)
	}
	srv.tunMu.Lock()
	srv.tunCache = nil
	srv.tunText = nil
	srv.tunMu.Unlock()

	trophy := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 3, WeightG: 1500}
	silver0, gold0 := walletOf(t, uid, srv)
	if r := srv.settleCatchXP(ctx, uid, trophy, 1); r == nil {
		t.Fatal("结算失败")
	}
	silver, gold := walletOf(t, uid, srv)
	if silver != silver0 || gold != gold0 {
		t.Fatalf("开关关闭后不应发奖励，实得 +%d/+%d", silver-silver0, gold-gold0)
	}
	if n := rewardMailCount(t, uid, srv); n != 0 {
		t.Fatalf("开关关闭后不应发邮件，实有 %d", n)
	}
}
