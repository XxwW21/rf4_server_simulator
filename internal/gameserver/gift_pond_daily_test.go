package gameserver

import (
	"context"
	"testing"
	"time"
)

// 福袋每日上限计数（kv，按 UTC 日窗口，事务内自增）。

func TestGiftPondDailyCountTxRoundtrip(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8810)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	day := giftPondDailyWindow(time.Now())
	if got := srv.giftPondDailyCount(ctx, uid); got != 0 {
		t.Fatalf("初始计数应为 0, got %d", got)
	}
	// 回滚不落库。
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 3; want++ {
		got, err := giftPondDailyBumpTx(ctx, tx, uid, day)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("第 %d 次自增应得 %d, got %d", want, want, got)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got := srv.giftPondDailyCount(ctx, uid); got != 0 {
		t.Fatalf("回滚后计数应为 0, got %d", got)
	}
	// 提交生效。
	tx2, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := giftPondDailyBumpTx(ctx, tx2, uid, day); err != nil {
		t.Fatal(err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := srv.giftPondDailyCount(ctx, uid); got != 1 {
		t.Fatalf("提交后计数应为 1, got %d", got)
	}
	// 其他日窗口互不干扰。
	tx3, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx3.Rollback()
	if n, err := giftPondDailyCountTx(ctx, tx3, uid, "19990101"); err != nil || n != 0 {
		t.Fatalf("其他窗口计数应为 0, got %d err=%v", n, err)
	}
}
