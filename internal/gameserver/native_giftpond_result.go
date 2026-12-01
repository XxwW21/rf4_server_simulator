package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"rf4server/internal/store"
)

// 福袋到手结算：咬钩时被标记为载体（GiftBagID != ""）的鱼，收竿结算不发鱼，
// 改为把福袋本体发进背包；经验、银币、熟练度全部为 0，不写 catch_log/catch_seen
//（福袋不是鱼，不进图鉴、不算稀有鱼种数）。
//
// 幂等与主结算同一口径：回执键沿用 catch-settlement:<uid>:<fish_guid>，重放直接还原；
// 福袋入包、每日计数自增、回执写入在同一事务，重连/连点不会重复发袋。

// giftBagReceipt 是福袋结算的回执载荷（与 catchReceipt 同一 kv 键空间，靠 gift_bag 字段区分）。
type giftBagReceipt struct {
	GiftBag  string `json:"gift_bag"`
	ItemGUID string `json:"item_guid"`
	Daily    int    `json:"daily"`
	Day      string `json:"day"`
}

// decodeGiftBagReceipt 还原回执；损坏时报错（不重发，宁可是错误也不要刷物品）。
func decodeGiftBagReceipt(raw string) (*giftBagReceipt, error) {
	var rec giftBagReceipt
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, fmt.Errorf("福袋开奖回执损坏: %w", err)
	}
	if rec.GiftBag == "" || rec.ItemGUID == "" {
		return nil, fmt.Errorf("福袋开奖回执损坏: 缺字段")
	}
	return &rec, nil
}

// settleNativeGiftCatch 是福袋钓获的唯一结算入口（原生福袋钓获结算）。
func (s *Server) settleNativeGiftCatch(ctx context.Context, uid int64, f *RolledFish, rigType int64) (*settleXpResult, error) {
	if f == nil || f.FishGUID == "" || f.GiftBagID == "" {
		return nil, fmt.Errorf("缺少福袋结算回执参数")
	}
	key := fmt.Sprintf("catch-settlement:%d:%s", uid, strings.ToLower(f.FishGUID))
	replay := func(rec *giftBagReceipt) (*settleXpResult, error) {
		res := &settleXpResult{replayed: true, skillID: fishingSkillCatForRig(rigType)}
		// 重放时按回执里的物品 GUID 重新挂载，让 801 的获得列表能再画一次；
		// 物品已被玩家用掉（开袋/丢弃）时静默跳过，不影响重放本身。
		if row, err := s.DB.GetItemByGUID(ctx, rec.ItemGUID); err == nil && row != nil && row.UID == uid {
			res.giftPondItems = []*store.Item{row}
		}
		return res, nil
	}
	if raw, ok, err := s.DB.KVGet(ctx, key); err == nil && ok {
		rec, derr := decodeGiftBagReceipt(raw)
		if derr != nil {
			return nil, derr
		}
		return replay(rec)
	} else if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if _, err := s.DB.EnsureProfile(ctx, uid); err != nil {
		return nil, err
	}
	// 物品树在事务外构建（store 只有 1 个物理连接，事务内再读库会卡死）。
	item, err := s.prepareNewItem(ctx, uid, f.GiftBagID, "backpack", 1, "")
	if err != nil {
		return nil, fmt.Errorf("福袋载体发放失败: %w", err)
	}
	day := giftPondDailyWindow(time.Now())
	tx, err := s.DB.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 先取写锁，同一尾鱼的并发请求只能入账一次（与主结算同一手法）。
	if _, err := tx.ExecContext(ctx, `UPDATE kv SET v=v WHERE k=?`, key); err != nil {
		return nil, err
	}
	var existing string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, key).Scan(&existing); err == nil {
		if err := tx.Rollback(); err != nil {
			return nil, err
		}
		rec, derr := decodeGiftBagReceipt(existing)
		if derr != nil {
			return nil, derr
		}
		return replay(rec)
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	// 福袋本体入包：cat 73 不按数量堆叠，merge=false 每袋独立实例。
	granted, _, err := grantPreparedItemTx(ctx, tx, item, false)
	if err != nil {
		return nil, fmt.Errorf("福袋载体发放失败: %w", err)
	}
	daily, err := giftPondDailyBumpTx(ctx, tx, uid, day)
	if err != nil {
		return nil, err
	}
	rec := giftBagReceipt{GiftBag: f.GiftBagID, ItemGUID: granted.GUID, Daily: daily, Day: day}
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,?)`, key, string(raw)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.log.Info("原生福袋钓获结算", "uid", uid, "fish", shortGUID(f.FishGUID), "bag", f.GiftBagID,
		"item", shortGUID(granted.GUID), "daily", daily)
	res := &settleXpResult{skillID: fishingSkillCatForRig(rigType), giftPondItems: []*store.Item{granted}}
	return res, nil
}
