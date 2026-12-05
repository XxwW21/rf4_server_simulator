package gameserver

import (
	"sync"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const luckyBagTestConfig = `[{"item_id":"gift_bag_1","drop_bp":10000,"rewards":[{"item_id":"worm_01","quantity":3,"chance_bp":10000}]}]`

func TestFishingLuckyBagEndAndUse(t *testing.T) {
	const uid int64 = 7301
	db := openStaticTestDB(t)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizeFishingLuckyBags(t.Context(), db, luckyBagTestConfig); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(t.Context(), FishingLuckyBagsTunable, luckyBagTestConfig, "test"); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Game{}, logging.Discard(), nil)
	s.SetDB(db)
	sess := &Session{ID: 1, Userid: uid, Srv: s, log: logging.Discard()}
	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if _, err := db.SQL.Exec(`INSERT INTO trip_state(uid,place,remaining_sec,last_consume_ts,purchases,updated_ts) VALUES(?,?,?,?,1,?)`,
		uid, store.GiftPondLevel, store.GiftPondDurationSeconds, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO place_access(uid,place,kind,ts) VALUES(?,?,'trip',?)`, uid, store.GiftPondLevel, now); err != nil {
		t.Fatal(err)
	}
	fish := s.rollGiftPondBag(uid, rod.GUID, 1, now)
	if fish == nil {
		t.Fatal("eligible single-hook hand rod did not roll a configured bag")
	}
	hook := s.buildFish27(fish, rod.GUID, rod.GUID, 1)
	prop := hook.Fields[24].Tree()
	if fish.BagItemID != "gift_bag_1" || hook.Fields[22].Str != nil || prop == nil || prop.TypeID != 1131 ||
		prop.Fields[0].Str == nil || *prop.Fields[0].Str != "gift_bag_1" || u64Of(hook.Fields[4].Num) != 500 {
		t.Fatalf("incorrect stock prop payload: %+v", hook)
	}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.Pending, st.Hooked, st.CastActive, st.RigType = fish, true, true, 1
	st.mu.Unlock()
	saved, err := db.LoadFishingStates(t.Context(), uid)
	if err != nil || len(saved) != 1 || saved[0].Pending == nil || saved[0].Pending.BagRewards != fish.BagRewards {
		t.Fatalf("pending bag pool was not persisted: %+v / %v", saved, err)
	}
	st.mu.Lock()
	st.Pending = rolledFishFromStore(saved[0].Pending)
	st.mu.Unlock()
	if err := db.TunableSet(t.Context(), FishingLuckyBagsTunable, "[]", "test"); err != nil {
		t.Fatal(err)
	}
	s.invalidateTunables()

	request := func(main, sub int, args *proto.Value, handle Handler) *proto.Value {
		t.Helper()
		capture := &ctxReplyCapture{}
		ctx := &Ctx{Sess: sess, Main: main, Sub: sub, Tree: args, DecodeOK: true, ExpectResponse: true,
			Log: logging.New("warn", "text"), replyCapture: capture}
		body, ok := handle(ctx)
		if _, _, _, failed := capture.snapshot(); failed {
			t.Fatalf("%d/%d replied with an error", main, sub)
		}
		out, n, err := proto.DecodeValue(body, 0, wiregen.Table())
		if !ok || err != nil || n != len(body) {
			t.Fatalf("%d/%d reply handled=%v bytes=%d decode=%v", main, sub, ok, len(body), err)
		}
		if reason := s.dispatch.checkRegisteredResponse(uint8(main), uint8(sub), body, wiregen.Table()); reason != "" {
			t.Fatalf("%d/%d reply violates its contract: %s", main, sub, reason)
		}
		return out
	}
	reel := proto.Args524(proto.Guid(rod.GUID))
	end := request(14, 4, reel, hFishingEnd)
	bag := end.Fields[8].Tree().ArgItem(0)
	if end.TypeID != 801 || end.Fields[0].Tree().Kind != proto.KindNull || bag.TypeID != 13011 ||
		bag.Fields[0].Hex != fish.FishGUID || u64Of(bag.Fields[2].Num) != 0 || u64Of(bag.Fields[3].Num) != 6921 || u64Of(bag.Fields[11].Num) != 1 {
		t.Fatalf("incorrect native settlement, type=%d result=%+v bag=%+v", end.TypeID, end.Fields[0].Tree(), bag)
	}
	if got := giftBoxItemCount(t, s, uid, "gift_bag_1"); got != 1 {
		t.Fatalf("bag count after 14/4 = %d", got)
	}
	if reason := checkPushArgsStrict(4, 22, proto.Args(proto.S("61"), bag)); reason != "" {
		t.Fatalf("native bag rejected by inventory push contract: %s", reason)
	}
	if got := giftBoxItemCount(t, s, uid, "worm_01"); got != 0 {
		t.Fatalf("reward granted before opening: %d", got)
	}
	if got := request(14, 4, reel, hFishingEnd).Fields[8].Tree().ArgItem(0); got != nil {
		t.Fatal("second reel-in returned another grant")
	}
	use := proto.Args524(proto.U32(0), proto.Guid(fish.FishGUID))
	opened := request(4, 8, use, hItemUse)
	if opened.TypeID != 803 || opened.Fields[1].Tree().ArgCount() != 1 || opened.Fields[6].Tree().ArgCount() != 1 ||
		opened.Fields[7].Tree().ArgCount() != 0 || opened.Fields[8].Tree().ArgItem(0).Hex != fish.FishGUID {
		t.Fatalf("incorrect opening response: %+v", opened)
	}
	if replay := request(4, 8, use, hItemUse); replay.TypeID != 800 {
		t.Fatalf("a new request for the consumed bag must have no result preview: %+v", replay)
	}
	if bag, err := s.awardFishingBag(t.Context(), uid, fish); err != nil || bag != nil {
		t.Fatalf("replayed reel-in recreated opened bag: %+v / %v", bag, err)
	}
	var qty, catches int
	if err := db.SQL.QueryRow(`SELECT sum(qty) FROM item WHERE uid=? AND item_id='worm_01'`, uid).Scan(&qty); err != nil || qty != 3 {
		t.Fatalf("reward quantity = %d, err=%v", qty, err)
	}
	if err := db.SQL.QueryRow(`SELECT count(*) FROM catch_log WHERE uid=?`, uid).Scan(&catches); err != nil || catches != 0 {
		t.Fatalf("bag registered as catch: %d / %v", catches, err)
	}
}

func TestFishingLuckyBagOpeningPreviewShowsGainRatherThanMergedTotal(t *testing.T) {
	const uid int64 = 7304
	db := openStaticTestDB(t)
	s := NewServer(config.Game{}, logging.Discard(), nil)
	s.SetDB(db)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	stack, err := s.prepareNewItemWithCount(t.Context(), uid, "worm_01", "backpack", 48, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertItem(t.Context(), stack); err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{FishGUID: newFishGUID(), BagItemID: "gift_bag_1",
		BagRewards: `[{"item_id":"worm_01","quantity":3,"chance_bp":10000}]`}
	bag, err := s.awardFishingBag(t.Context(), uid, fish)
	if err != nil {
		t.Fatal(err)
	}
	ctx := giftBoxTestCtx(t, s, uid, proto.Args524(proto.U32(0), proto.Guid(bag.GUID)))
	ctx.replyCapture = &ctxReplyCapture{}
	body, handled := hItemUse(ctx)
	result, n, err := proto.DecodeValue(body, 0, wiregen.Table())
	if !handled || err != nil || n != len(body) || result.TypeID != 803 {
		t.Fatalf("failed to open the bag: handled=%v err=%v result=%+v", handled, err, result)
	}
	preview := result.Fields[1].Tree().ArgItem(0)
	updated := result.Fields[7].Tree().ArgItem(0)
	for _, result := range []struct {
		tree *proto.Value
		qty  uint64
	}{{preview, 3}, {updated, 51}} {
		if result.tree == nil || result.tree.Fields[fieldIdxByCS(result.tree.Class, csGUID)].Hex != stack.GUID ||
			u64Of(result.tree.Fields[stackQtyFieldIdx(result.tree.Class)].Num) != result.qty {
			t.Fatalf("expected %d items in inventory instance %s, got %+v", result.qty, stack.GUID, result.tree)
		}
	}
	if result.Fields[6].Tree().ArgCount() != 0 || result.Fields[8].Tree().ArgItem(0).Hex != bag.GUID {
		t.Fatal("merged drop must only update the existing stack and remove the bag")
	}
}

func TestFishingLuckyBagProbability(t *testing.T) {
	db := openStaticTestDB(t)
	const cfg = `[{"item_id":"gift_bag_1","drop_bp":120,"rewards":[{"item_id":"worm_01","quantity":3,"chance_bp":2500},{"item_id":"worm_01","quantity":5,"chance_bp":7500}]},{"item_id":"gift_bag_ny24_1","drop_bp":80,"rewards":[{"item_id":"worm_01","quantity":7,"chance_bp":10000}]}]`
	normalized, err := NormalizeFishingLuckyBags(t.Context(), db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	bags, err := decodeFishingLuckyBags(normalized)
	if err != nil {
		t.Fatal(err)
	}
	if pickFishingLuckyBag(bags, 119).ItemID != "gift_bag_1" || pickFishingLuckyBag(bags, 120).ItemID != "gift_bag_ny24_1" ||
		pickFishingLuckyBag(bags, 199).ItemID != "gift_bag_ny24_1" || pickFishingLuckyBag(bags, 200) != nil {
		t.Fatal("drop intervals do not match 1.20% and 0.80%")
	}
	if pickFishingBagReward(bags[0].Rewards, 2499).Quantity != 3 || pickFishingBagReward(bags[0].Rewards, 2500).Quantity != 5 {
		t.Fatal("reward intervals do not match 25% and 75%")
	}
	for _, invalid := range []string{
		`[{"item_id":"gift_bag_1","drop_bp":1,"rewards":[]}]`,
		`[{"item_id":"gift_bag_1","drop_bp":0},{"item_id":"gift_bag_1","drop_bp":0}]`,
		`[{"item_id":"gift_bag_1","drop_bp":10001}]`,
		`[{"item_id":"gift_bag_1","drop_bp":0,"rewards":[{"item_id":"gift_bag_2","quantity":1,"chance_bp":10000}]}]`,
		`[{"item_id":"gift_bag_1","drop_bp":0,"rewards":[{"item_id":"worm_01","quantity":1,"chance_bp":9999}]}]`,
	} {
		if _, err := NormalizeFishingLuckyBags(t.Context(), db, invalid); err == nil {
			t.Errorf("invalid config was accepted: %s", invalid)
		}
	}
}

func TestFishingLuckyBagRequiresConfirmationWhenClientMarksReelIn(t *testing.T) {
	const uid int64 = 7303
	db := openStaticTestDB(t)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Game{}, logging.Discard(), nil)
	s.SetDB(db)
	sess := &Session{ID: 1, Userid: uid, Srv: s, log: logging.Discard()}
	rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{FishGUID: newFishGUID(), GearGUID: rod.GUID, BagItemID: "gift_bag_1",
		BagRewards: `[{"item_id":"worm_01","quantity":3,"chance_bp":10000}]`}
	st := s.fishingStateForRod(uid, rod.GUID)
	st.mu.Lock()
	st.Pending, st.Hooked, st.CastActive = fish, true, true
	st.mu.Unlock()
	invoke := func(sub int, args *proto.Value, handle Handler) ([]byte, bool) {
		t.Helper()
		capture := &ctxReplyCapture{}
		ctx := &Ctx{Sess: sess, Main: 14, Sub: sub, Tree: args, DecodeOK: true, ExpectResponse: true,
			Log: logging.Discard(), replyCapture: capture}
		body, ok := handle(ctx)
		if !ok {
			t.Fatalf("14/%d was unhandled", sub)
		}
		_, _, _, failed := capture.snapshot()
		return body, failed
	}
	keep := proto.Args524(proto.Guid(rod.GUID), proto.Guid(fish.FishGUID))
	if _, failed := invoke(5, keep, hFishingKeep); !failed {
		t.Fatal("bag could be confirmed before reel-in")
	}
	reel := proto.Args524(proto.Guid(rod.GUID), wiregen.MustMakeObj("ledehpkjcog", nil), proto.U32(0x52463442))
	body, failed := invoke(4, reel, hFishingEnd)
	result, n, err := proto.DecodeValue(body, 0, wiregen.Table())
	if failed || err != nil || n != len(body) || result.TypeID != 801 {
		t.Fatalf("reel-in preview failed: %v / %v", failed, err)
	}
	card := result.Fields[0].Tree().ArgItem(0)
	if card == nil || card.TypeID != 812 || card.Fields[0].Tree().Fields[0].Hex != fish.FishGUID ||
		result.Fields[8].Tree().ArgCount() != 0 || giftBoxItemCount(t, s, uid, fish.BagItemID) != 0 {
		t.Fatal("reel-in must show a preview with no inventory grant")
	}
	// Restart the server between preview and confirm, as on a realtime reconnect.
	s = NewServer(config.Game{}, logging.Discard(), nil)
	s.SetDB(db)
	sess.Srv = s
	s.recoverCompletedCatchOnLogin(sess)
	if giftBoxItemCount(t, s, uid, fish.BagItemID) != 0 {
		t.Fatal("recovery granted an unconfirmed bag")
	}
	wrong := proto.Args524(proto.Guid(newFishGUID()), proto.Guid(fish.FishGUID))
	if _, failed := invoke(5, wrong, hFishingKeep); !failed {
		t.Fatal("bag accepted confirmation for a different rod")
	}
	for range 2 {
		if _, failed := invoke(5, keep, hFishingKeep); failed {
			t.Fatal("valid confirmation or replay failed")
		}
	}
	if giftBoxItemCount(t, s, uid, fish.BagItemID) != 1 {
		t.Fatal("confirmation and replay did not leave exactly one bag in the backpack")
	}
}

func TestFishingLuckyBagConcurrentOpenMergesRewardOnce(t *testing.T) {
	const uid int64 = 7302
	db := openStaticTestDB(t)
	if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Game{}, logging.Discard(), nil)
	s.SetDB(db)
	stack, err := s.prepareNewItemWithCount(t.Context(), uid, "worm_01", "backpack", 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertItem(t.Context(), stack); err != nil {
		t.Fatal(err)
	}
	fish := &RolledFish{FishGUID: newFishGUID(), BagItemID: "gift_bag_1",
		BagRewards: `[{"item_id":"worm_01","quantity":3,"chance_bp":10000}]`}
	bag, err := s.awardFishingBag(t.Context(), uid, fish)
	if err != nil {
		t.Fatal(err)
	}
	prize, err := s.prepareFishingBagReward(t.Context(), uid, fishingBagReward{ItemID: "worm_01", Quantity: 3})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	opened := make(chan bool, 2)
	for range 2 {
		wg.Go(func() {
			created, merged, err := s.openFishingBagTx(t.Context(), uid, bag.GUID, bag.ItemID, prize)
			opened <- err == nil && len(created) == 0 && len(merged) == 1 && merged[0].GUID == stack.GUID
		})
	}
	wg.Wait()
	if (<-opened) == (<-opened) {
		t.Fatal("only one open should succeed and update the existing stack")
	}
	row, err := db.GetItemByGUID(t.Context(), stack.GUID)
	if err != nil || row.Qty != 10 || giftBoxItemCount(t, s, uid, bag.ItemID) != 0 {
		t.Fatalf("concurrent bag open produced wrong inventory: %+v / %v", row, err)
	}
}
