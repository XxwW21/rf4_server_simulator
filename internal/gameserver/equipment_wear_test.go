package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/store"
)

func setEquipmentWearPercent(t *testing.T, srv *Server, value string) {
	t.Helper()
	if err := srv.DB.TunableSet(t.Context(), "equipment_wear_pct", value, "test"); err != nil {
		t.Fatal(err)
	}
	srv.invalidateTunables()
}

func TestEquipmentWearPercentScalesFightDurability(t *testing.T) {
	srv, db, ctx, reelGUID, perf := wearReelFixture(t)
	rod, err := srv.CreateItem(ctx, wearTestUID, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	leader, err := srv.CreateItem(ctx, wearTestUID, "leader_crafted_carp_50", "rig", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRigComponent(ctx, rod.GUID, gearCatLeader, leader.GUID, 0); err != nil {
		t.Fatal(err)
	}
	rated, _ := srv.reelWasherRatedFromRow(ctx, wearReelRow(t, db, ctx, reelGUID))
	w := newFightAccount(rated, perf, reelGUID)
	w.rodGUID, w.SlipWear, w.StressSecs = rod.GUID, 0.4, 1000

	setEquipmentWearPercent(t, srv, "0")
	if srv.applyFightReelWear(ctx, wearTestUID, w, "14/4", true) {
		t.Fatal("关闭磨损时不应写入搏鱼损耗")
	}
	for _, previous := range []*store.Item{rod, leader} {
		row, err := db.GetItemByGUID(ctx, previous.GUID)
		if err != nil || row == nil || row.FieldsJSON != previous.FieldsJSON || row.Durability != previous.Durability {
			t.Fatalf("关闭磨损时钓具 %s 应保持原状，读取错误 %v", previous.ItemID, err)
		}
	}
	if _, _, got := srv.reelPartStateFromRow(ctx, wearReelRow(t, db, ctx, reelGUID), reelPartCatWasher); got != 1 {
		t.Fatalf("关闭磨损时摩擦片寿命=%v，期望 1", got)
	}

	setEquipmentWearPercent(t, srv, "50")
	if !srv.applyFightReelWear(ctx, wearTestUID, w, "14/4", true) {
		t.Fatal("磨损减半时应写入搏鱼损耗")
	}
	reel := wearReelRow(t, db, ctx, reelGUID)
	if _, _, got := srv.reelPartStateFromRow(ctx, reel, reelPartCatWasher); math.Abs(got-0.8) > 1e-6 {
		t.Fatalf("摩擦片寿命=%v，期望 0.8", got)
	}
	_, quality, oil := srv.reelPartStateFromRow(ctx, reel, reelPartCatOil)
	if want := 1 - 0.002/reelPartLifeFactor(quality); math.Abs(oil-want) > 1e-6 {
		t.Fatalf("轮油寿命=%v，期望 %v", oil, want)
	}
	rodAfter, err := db.GetItemByGUID(ctx, rod.GUID)
	if err != nil || rodAfter == nil {
		t.Fatalf("读取鱼竿: %v", err)
	}
	_, quality, guides := srv.reelPartStateFromRow(ctx, rodAfter, reelPartCatGuides)
	if want := 1 - 0.002/reelPartLifeFactor(quality); math.Abs(guides-want) > 1e-6 {
		t.Fatalf("导环寿命=%v，期望 %v", guides, want)
	}
	leaderAfter, err := db.GetItemByGUID(ctx, leader.GUID)
	if err != nil || leaderAfter == nil {
		t.Fatalf("读取前导: %v", err)
	}
	def, err := srv.itemDefForRow(ctx, leaderAfter)
	if err != nil {
		t.Fatal(err)
	}
	if want := leader.Durability - 0.00025/reelPartLifeFactor(reelPartQuality(def)); math.Abs(leaderAfter.Durability-want) > 1e-6 {
		t.Fatalf("前导寿命=%v，期望 %v", leaderAfter.Durability, want)
	}
}

func TestEquipmentWearPercentScalesCatchAndReusableBait(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = int64(1000001)
	rod := baitTestRod(t, srv)
	_, lure := baitTestMount(t, srv, rod, "softplastic_2627", 3, 350)
	for _, tc := range []struct {
		value    string
		rodWear  float64
		lureWear float64
	}{
		{value: "0"},
		{value: "50", rodWear: 0.0001, lureWear: 0.01},
	} {
		setEquipmentWearPercent(t, srv, tc.value)
		before, err := db.GetItemByGUID(ctx, rod)
		if err != nil {
			t.Fatal(err)
		}
		fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 2,
			WeightG: 642, LengthM: .28, LocLevel: "level_001_lake", GearGUID: rod}
		if _, err := srv.settleCatchOnce(ctx, uid, fish, 12); err != nil {
			t.Fatal(err)
		}
		after, err := db.GetItemByGUID(ctx, rod)
		if err != nil || after == nil || math.Abs((before.Durability-after.Durability)-tc.rodWear) > 1e-9 {
			t.Fatalf("比例 %s，收鱼耐久变更异常，期望扣 %v，读取结果 %+v，错误 %v", tc.value, tc.rodWear, after, err)
		}

		lureBefore, err := db.GetItemByGUID(ctx, lure)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := srv.consumeBaitEvent(ctx, uid, rod, fish.FishGUID, []string{lure}, false); err != nil {
			t.Fatal(err)
		}
		lureAfter, err := db.GetItemByGUID(ctx, lure)
		if err != nil || lureAfter == nil || lureAfter.Qty != lureBefore.Qty || math.Abs((lureBefore.Durability-lureAfter.Durability)-tc.lureWear) > 1e-9 {
			t.Fatalf("比例 %s，拟饵耐久变更异常，期望扣 %v，读取结果 %+v，错误 %v", tc.value, tc.lureWear, lureAfter, err)
		}
	}
}
