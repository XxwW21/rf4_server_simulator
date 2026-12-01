package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/store"
)

// seedMember 造一个带档案的玩家；kind/expires 直接写 profile 会员字段。
func seedMember(t *testing.T, db *store.DB, uid, kind, expires int64) {
	t.Helper()
	if _, err := db.EnsureProfile(context.Background(), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET membership=?,membership_exp=? WHERE uid=?`, kind, expires, uid); err != nil {
		t.Fatal(err)
	}
}

// 会员增益：有效期内（含永久会员）精力恒满——读取口径直接补到上限，
// 动作消耗整体跳过；到期或关闭开关后回到普通口径。
func TestMembershipFullEnergy(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	now := time.Now().Unix()

	memberUID := int64(7001)
	plainUID := int64(7002)
	seedMember(t, db, memberUID, 1, now+86400) // 限时会员，明天到期
	seedMember(t, db, plainUID, 0, 0)          // 非会员

	low := store.PlayerCondition{
		UID: memberUID, Primary: 0.30, Secondary: 1,
		Comfort: 1, UpdatedTS: float64(now),
	}
	if err := db.UpsertPlayerCondition(ctx, low); err != nil {
		t.Fatal(err)
	}
	low.UID = plainUID
	if err := db.UpsertPlayerCondition(ctx, low); err != nil {
		t.Fatal(err)
	}

	// 读取口径：会员从 0.30 直接补满到上限；非会员保持原值。
	if got := srv.currentPlayerCondition(ctx, memberUID).Primary; got != 1.0 {
		t.Fatalf("会员精力应恒满，实得 %v", got)
	}
	if got := srv.currentPlayerCondition(ctx, plainUID).Primary; got > 0.31 {
		t.Fatalf("非会员精力不应被补满，实得 %v", got)
	}
	// 307/档案只读口径：会员同样满格，且不回写改动（写库仍由推进路径负责）。
	if got := srv.peekPlayerCondition(ctx, memberUID).Primary; got != 1.0 {
		t.Fatalf("会员 peek 精力应满格，实得 %v", got)
	}

	// 消耗口径：会员 spendEnergy 不扣；非会员正常扣。
	srv.spendEnergy(ctx, memberUID, 0.01)
	if got := srv.peekPlayerCondition(ctx, memberUID).Primary; got != 1.0 {
		t.Fatalf("会员动作不应消耗精力，实得 %v", got)
	}
	srv.spendEnergy(ctx, plainUID, 0.01)
	if got := srv.peekPlayerCondition(ctx, plainUID).Primary; got >= 0.30 {
		t.Fatalf("非会员动作应消耗精力，实得 %v", got)
	}

	// 永久会员（kind=2）同样恒满。
	permUID := int64(7003)
	seedMember(t, db, permUID, 2, 0)
	low.UID = permUID
	if err := db.UpsertPlayerCondition(ctx, low); err != nil {
		t.Fatal(err)
	}
	if got := srv.currentPlayerCondition(ctx, permUID).Primary; got != 1.0 {
		t.Fatalf("永久会员精力应恒满，实得 %v", got)
	}

	// 会员到期后增益失效。
	expiredUID := int64(7004)
	seedMember(t, db, expiredUID, 1, now-3600)
	low.UID = expiredUID
	if err := db.UpsertPlayerCondition(ctx, low); err != nil {
		t.Fatal(err)
	}
	if got := srv.currentPlayerCondition(ctx, expiredUID).Primary; got > 0.31 {
		t.Fatalf("过期会员不应享受满精力，实得 %v", got)
	}

	// 开关关闭：会员回到普通口径（先重置存量，前面读取已把会员写回到满格）。
	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{"membership_full_energy": 0}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()
	low.UID = memberUID
	low.UpdatedTS = float64(time.Now().Unix())
	if err := db.UpsertPlayerCondition(ctx, low); err != nil {
		t.Fatal(err)
	}
	if got := srv.currentPlayerCondition(ctx, memberUID).Primary; got > 0.31 {
		t.Fatalf("关闭 membership_full_energy 后会员不应补满，实得 %v", got)
	}
}
