package gameserver

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"
)

// 福袋每日上限计数：按玩家、按 UTC 日窗口计数，口径=到手结算成功（跑鱼/未刺中不计）。
//
// 存储用 kv（键 gift_pond_daily:<uid>:<yyyymmdd>），不改表结构、不加迁移；
// 自增在结算事务内完成（giftPondDailyBumpTx），与福袋入包、回执写入同生共死，
// 多人并发下由 SQLite 单写事务天然串行化，不会出现两个玩家同时越过上限的竞态。

// giftPondDailyWindow 返回当前 UTC 日窗口键段（yyyymmdd）。
func giftPondDailyWindow(now time.Time) string {
	return now.UTC().Format("20060102")
}

func giftPondDailyKey(uid int64, day string) string {
	return fmt.Sprintf("gift_pond_daily:%d:%s", uid, day)
}

// giftPondDailyCount 读今日已钓福袋数（非事务读，仅供派袋前的咨询性上限判断与状态展示）。
func (s *Server) giftPondDailyCount(ctx context.Context, uid int64) int {
	if s == nil || s.DB == nil {
		return 0
	}
	raw, ok, err := s.DB.KVGet(ctx, giftPondDailyKey(uid, giftPondDailyWindow(time.Now())))
	if err != nil || !ok {
		return 0
	}
	n, _ := strconv.Atoi(raw)
	return n
}

// giftPondDailyCountTx 在事务内读今日计数。
func giftPondDailyCountTx(ctx context.Context, tx *sql.Tx, uid int64, day string) (int, error) {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, giftPondDailyKey(uid, day)).Scan(&raw)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, _ := strconv.Atoi(raw)
	return n, nil
}

// giftPondDailyBumpTx 在事务内把今日计数 +1，返回自增后的值。
func giftPondDailyBumpTx(ctx context.Context, tx *sql.Tx, uid int64, day string) (int, error) {
	n, err := giftPondDailyCountTx(ctx, tx, uid, day)
	if err != nil {
		return 0, err
	}
	n++
	if _, err := tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,?)
		ON CONFLICT(k) DO UPDATE SET v=excluded.v`, giftPondDailyKey(uid, day), strconv.Itoa(n)); err != nil {
		return 0, err
	}
	return n, nil
}

// giftPondDailyDisplayCount 是给本机状态接口用的展示值（今日已钓/上限）。
func (s *Server) giftPondDailyDisplayCount(ctx context.Context, uid int64) (today, limit int) {
	return s.giftPondDailyCount(ctx, uid), s.giftPondDailyLimit()
}
