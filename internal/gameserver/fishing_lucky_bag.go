package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// The launcher substitutes this marker in the existing 14/4 u32 argument.
const fishingBagConfirmMarker = 0x52463442

func (s *Server) rollGiftPondBag(uid int64, gear string, rigType int64, now int64) *RolledFish {
	ctx := s.dbCtx()
	deadline, err := store.GiftPondDeadline(ctx, s.DB.SQL, uid)
	if err != nil || deadline <= now || !s.giftPondTackle(ctx, uid, gear, rigType) {
		return nil
	}
	raw := s.tunableS(FishingLuckyBagsTunable, "")
	bags, err := decodeFishingLuckyBags(raw)
	if err != nil {
		return nil
	}
	bag := pickFishingLuckyBag(bags, rand.IntN(probabilityBP))
	if bag == nil || len(bag.Rewards) == 0 {
		return nil
	}
	def, _ := s.DB.GetItemDefByItemID(s.dbCtx(), bag.ItemID)
	prop := fishingBagProp(def)
	if prop == "" {
		return nil
	}
	rewards, err := json.Marshal(bag.Rewards)
	if err != nil {
		return nil
	}
	// 客户端仍使用鱼 DTO 驱动钓组，27.f24 将载体替换为原生道具。
	baitGUIDs, baitsKnown := s.biteBaitSnapshot(ctx, gear)
	return &RolledFish{
		FishGUID: newFishGUID(), GearGUID: gear, LocLevel: store.GiftPondLevel, BiteUnix: now,
		Species: "perch", WeightG: 500, LengthM: 0.30, Grade: 1,
		BagItemID: bag.ItemID, BagProp: prop, BagRewards: string(rewards),
		BiteQuality: "solid", HookHoldP: 1, BaitGUIDs: baitGUIDs, BaitsKnown: baitsKnown,
	}
}

func fishingBagGrantKey(uid int64, guid string) string {
	return fmt.Sprintf("fishing-bag:%d:%s", uid, guid)
}

// clearFishingBagLocked completes the rod state with st.mu held.
func clearFishingBagLocked(st *FishState) {
	st.Pending, st.Extra, st.Batch = nil, nil, nil
	st.Hooked, st.CastActive, st.Resolved = false, false, true
	st.PushSent = false
	st.persist.recoverCompleted, st.persist.recoverPending = false, false
	st.cancelBiteTimerLocked()
	st.cancelPendingTimerLocked()
	st.pushing = nil
}

// awardFishingBag stores the opening pool and the inventory instance atomically. The
// receipt remains after use so replaying reel-in cannot recreate the bag.
func (s *Server) awardFishingBag(ctx context.Context, uid int64, f *RolledFish) (*store.Item, error) {
	key := fishingBagGrantKey(uid, f.FishGUID)
	if _, exists, err := s.DB.KVGet(ctx, key); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	} else if exists {
		return s.replayFishingBag(ctx, uid, f.FishGUID)
	}
	bag, err := s.prepareNewItemWithCount(ctx, uid, f.BagItemID, "backpack", 1, f.FishGUID)
	if err != nil {
		return nil, err
	}
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO kv(k,v) VALUES(?,?)`, key, f.BagRewards)
	if err != nil {
		return nil, err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if inserted == 0 {
		_ = tx.Rollback()
		return s.replayFishingBag(ctx, uid, f.FishGUID)
	}
	if f.LocLevel == store.GiftPondLevel {
		started, deadline, err := store.GiftPondTicketWindow(ctx, tx, uid)
		if err != nil {
			return nil, err
		}
		if deadline <= time.Now().Unix() || f.BiteUnix < started {
			return nil, errGiftPondExpired
		}
	}
	bag, _, err = grantPreparedItemTx(ctx, tx, bag, false)
	if err != nil {
		return nil, err
	}
	return bag, tx.Commit()
}

func (s *Server) replayFishingBag(ctx context.Context, uid int64, guid string) (*store.Item, error) {
	row, err := s.DB.GetItemByGUID(ctx, guid)
	if errors.Is(err, sql.ErrNoRows) || (row != nil && (row.UID != uid || row.Container != "backpack")) {
		return nil, nil
	}
	return row, err
}

func (s *Server) fishingBagPreview(ctx context.Context, uid int64, f *RolledFish) (*proto.Value, error) {
	bag, err := s.prepareNewItemWithCount(ctx, uid, f.BagItemID, "backpack", 1, f.FishGUID)
	if err != nil {
		return nil, err
	}
	tree, err := s.ItemToTree(ctx, bag)
	if err != nil {
		return nil, err
	}
	card := wiregen.MustMakeObj("jelikepbdbp", map[int]*proto.Value{0: tree})
	return proto.Args(proto.S("174"), card), nil
}

// confirmFishingBag is the 14/5 keep action for a pending 812 preview. The caller holds finishMu.
func (s *Server) confirmFishingBag(ctx *Ctx, st *FishState, pending *RolledFish, guids []string) ([]byte, bool) {
	if !pending.BagAwaitingConfirmation || len(guids) != 2 ||
		!strings.EqualFold(guids[0], pending.GearGUID) || !strings.EqualFold(guids[1], pending.FishGUID) {
		ctx.ReplyFailure("System.InvalidOperationException", "请在本次福袋结算界面点击确定")
		return nil, true
	}
	cctx, uid := ctx.Sess.pushCtx(), ctx.Sess.Userid
	bag, err := s.awardFishingBag(cctx, uid, pending)
	if err != nil {
		if errors.Is(err, errGiftPondExpired) {
			st.mu.Lock()
			if st.Pending == pending {
				clearFishingBagLocked(st)
			}
			st.mu.Unlock()
			ctx.ReplyFailure("System.InvalidOperationException", err.Error())
			return nil, true
		}
		ctx.Log.Warn("确认福袋入包失败", "guid", pending.FishGUID, "err", err)
		ctx.ReplyFailure("System.IO.IOException", "福袋未能放入背包，请重试")
		return nil, true
	}
	st.mu.Lock()
	if st.Pending == pending {
		clearFishingBagLocked(st)
	}
	st.mu.Unlock()
	out := proto.Args(proto.S("61"))
	if bag != nil {
		tree, err := s.ItemToTree(cctx, bag)
		if err != nil {
			ctx.Log.Warn("福袋已保存，未能构造库存增量", "guid", bag.GUID, "err", err)
		} else {
			out.Items = append(out.Items, tree)
		}
		ctx.Log.Info("确认后福袋进入背包", "item", bag.ItemID, "guid", bag.GUID)
		ctx.AfterResponse(func() { s.pushItemUpdate(uid, bag) })
	}
	body, err := proto.EncodeValue(build800(out, proto.Null(), proto.Null()), ctx.Sess.Table())
	return body, err == nil
}

func (s *Server) useFishingLuckyBag(ctx *Ctx) ([]byte, bool) {
	if ctx.Tree == nil || ctx.Tree.Kind != proto.KindArgs || len(ctx.Tree.Items) != 2 {
		return nil, false
	}
	arg := ctx.Tree.ArgItem(1)
	if arg == nil || arg.Kind != proto.KindGuid || !validRigGUID(arg.Hex) {
		return nil, false
	}
	guid := strings.ToLower(arg.Hex)
	cctx, uid := ctx.Sess.pushCtx(), ctx.Sess.Userid
	row, err := s.DB.GetItemByGUID(cctx, guid)
	if err != nil || row.TypeID != 13011 {
		return nil, false
	}
	fail := func(message string) ([]byte, bool) {
		ctx.ReplyFailure("System.InvalidOperationException", message)
		return nil, true
	}
	if row.UID != uid {
		return fail("福袋不在当前玩家的背包中")
	}
	storage, hasStorage := ctx.ArgInt(0)
	if !hasStorage || storage != 0 || row.Container != "backpack" || row.RigGUID != "" || ctx.Sess.Closed() {
		return fail("福袋只能在背包中打开")
	}
	raw, found, err := s.DB.KVGet(cctx, fishingBagGrantKey(uid, guid))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fail("福袋打开未完成，请重试")
	}
	if !found {
		return fail("这只福袋没有可用的奖池")
	}
	var rewards []fishingBagReward
	if err := json.Unmarshal([]byte(raw), &rewards); err != nil {
		return fail("这只福袋没有可用的奖池")
	}
	reward := pickFishingBagReward(rewards, rand.IntN(probabilityBP))
	if reward == nil {
		return fail("这只福袋没有可用的奖池")
	}
	prepared, err := s.prepareFishingBagReward(cctx, uid, *reward)
	if err != nil {
		ctx.Log.Warn("福袋奖励准备失败", "item", reward.ItemID, "err", err)
		return fail("福袋打开未完成，请重试")
	}
	created, merged, err := s.openFishingBagTx(cctx, uid, guid, row.ItemID, prepared)
	if err != nil {
		ctx.Log.Warn("福袋开启未提交", "guid", guid, "err", err)
		return fail("福袋打开未完成，请刷新背包后重试")
	}
	ctx.Log.Info("背包福袋已开启", "bag", row.ItemID, "guid", guid, "reward", reward.ItemID, "quantity", reward.Quantity)
	trees := func(rows []*store.Item) []*proto.Value {
		result := make([]*proto.Value, 0, len(rows))
		for _, g := range rows {
			tree, err := s.ItemToTree(cctx, g)
			if err != nil {
				ctx.Log.Warn("福袋奖励物品树构造失败", "item", g.ItemID, "err", err)
				continue
			}
			result = append(result, tree)
		}
		return result
	}
	added, updated := trees(created), trees(merged)
	preview := append([]*proto.Value(nil), added...)
	for _, stack := range merged {
		tree, err := s.craftProducedTree(cctx, stack, reward.Quantity)
		if err != nil {
			ctx.Log.Warn("福袋奖励预览构造失败", "item", stack.ItemID, "err", err)
			continue
		}
		preview = append(preview, tree)
	}
	// 803 extends the normal 800 inventory delta with the reward preview.
	// A merged stack has the new total in f7 and only the amount awarded in f1.
	result := wiregen.MustMakeObj("beckiiffkem", map[int]*proto.Value{
		0: proto.U32(1),
		1: proto.Args(proto.S(listCodeForObjs(preview)), preview...),
		6: proto.Args(proto.S("61"), added...),
		7: proto.Args(proto.S("61"), updated...),
		8: proto.GuidArr([]string{guid}),
	})
	body, err := proto.EncodeValue(result, ctx.Sess.Table())
	return body, err == nil
}

func (s *Server) prepareFishingBagReward(ctx context.Context, uid int64, reward fishingBagReward) ([]*store.Item, error) {
	def, _ := s.DB.GetItemDefByItemID(ctx, reward.ItemID)
	if err := validateFishingBagReward(def, reward); err != nil {
		return nil, err
	}
	if countableCategories[def.Category] {
		row, err := s.prepareNewItemWithCount(ctx, uid, def.ItemID, "backpack", reward.Quantity, "")
		return []*store.Item{row}, err
	}
	rows := make([]*store.Item, 0, reward.Quantity)
	for range reward.Quantity {
		row, err := s.prepareNewItem(ctx, uid, def.ItemID, "backpack", 1, "")
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (s *Server) openFishingBagTx(ctx context.Context, uid int64, guid, itemID string, rewards []*store.Item) (created, merged []*store.Item, err error) {
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := getOwnedItemTx(ctx, tx, uid, guid)
	if err != nil {
		return nil, nil, err
	}
	if row.Container != "backpack" || row.RigGUID != "" || row.ItemID != itemID {
		return nil, nil, errors.New("福袋已离开背包")
	}
	removed, err := removeItemsTx(ctx, tx, uid, []string{guid})
	if err != nil {
		return nil, nil, err
	}
	if removed != 1 {
		return nil, nil, errors.New("福袋已打开或被移除")
	}
	for _, reward := range rewards {
		row, stacked, err := grantPreparedItemTx(ctx, tx, reward, true)
		if err != nil {
			return nil, nil, err
		}
		if stacked {
			merged = append(merged, row)
		} else {
			created = append(created, row)
		}
	}
	return created, merged, tx.Commit()
}
