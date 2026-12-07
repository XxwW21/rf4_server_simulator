package gameserver

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/tunnel"
)

func TestBountyWeekAndPage(t *testing.T) {
	env := newDLineTestEnv(t, 90001)
	const level = "level_bounty_test"
	if _, err := env.db.SQL.Exec(`
		INSERT INTO loc_alias(alias,loc) VALUES('level_bounty_test','bounty-test');
		INSERT INTO loc_fish(loc,fish_key,catches) VALUES
		  ('bounty-test','common',90),('bounty-test','rare',10),
		  ('bounty-test','mid',30),('bounty-test','another',15),('bounty-test','no_trophy',8);
		INSERT INTO species_weight(fish_key,trophy_line_g,super_trophy_line_g) VALUES
		  ('common',1000,2000),('rare',1500,4000),('mid',1800,4000),('another',2500,5000);
		INSERT INTO loc_bait_fish(loc,bait,fish_key,catches) VALUES
		  ('bounty-test','test_bait','rare',5),('bounty-test','test_bait','common',50);
	`); err != nil {
		t.Fatal(err)
	}
	env.srv.bountyCalibration = map[string][]bountyCandidate{level: {
		{Species: "common", Grade: 3, FromG: 1000, Bands: []bountyBand{{1050, 30000}}},
		{Species: "rare", Grade: 3, FromG: 1500, Bands: []bountyBand{{1575, 45000}}},
		{Species: "mid", Grade: 3, FromG: 1800, Bands: []bountyBand{{1890, 70000}}},
		{Species: "another", Grade: 3, FromG: 2500, Bands: []bountyBand{{2625, 90000}}},
	}}
	page := func(key string) []bountyPageFish {
		t.Helper()
		v := env.invoke(t, 24, 24, proto.Args524(proto.StrVal(key)))
		var payload struct {
			Success   bool
			PlaceID   string
			NamedFish []bountyPageFish
		}
		if err := json.Unmarshal(mustHex(t, v.Hex), &payload); err != nil {
			t.Fatal(err)
		}
		if !payload.Success || payload.PlaceID != key || payload.NamedFish == nil {
			t.Fatalf("malformed bounty list %+v", payload)
		}
		return payload.NamedFish
	}
	if list := page(level); len(list) != 0 {
		t.Fatalf("stock client got %d bounty entries", len(list))
	}
	list := page(level + bountyPlaceSuffix)
	if len(list) != 3 {
		t.Fatalf("got %d targets, want 3", len(list))
	}
	seen := map[string]bool{}
	for _, f := range list {
		if seen[f.Species] || f.Species == "no_trophy" || f.WeightG <= 0 || f.History == nil || len(f.History) != 0 ||
			!strings.Contains(f.Name, "待捕获") {
			t.Fatalf("invalid target %+v", f)
		}
		seen[f.Species] = true
	}
	repeated := page(level + bountyPlaceSuffix)
	for i := range list {
		if list[i].ID != repeated[i].ID {
			t.Fatal("same week was rerolled")
		}
	}
}

func TestBountyCatchCreditsOnceAndAnnounces(t *testing.T) {
	srv, db := newProgressSrv(t)
	ctx := t.Context()
	now := time.Now()
	week := leaderboardWeekStart(now).Unix()
	const level = "level_001_lake"
	const winner = int64(90001)
	const viewer = int64(90002)
	for _, uid := range []int64{winner, viewer} {
		if _, err := db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET name='Bounty Angler' WHERE uid=?`, winner); err != nil {
		t.Fatal(err)
	}
	target := store.BountyFish{ID: newFishGUID(), Species: "perch", Grade: 3, WeightG: 1400, LengthM: 0.40, Gold: 180, EncounterPPM: 100000}
	if err := db.CreateBountyWeek(ctx, week, level, now.Unix(), []store.BountyFish{target}); err != nil {
		t.Fatal(err)
	}
	fisher, conn1 := newTunnelProbe(t, srv)
	fisher.Userid = winner
	registerProbeSession(srv, fisher, 77)
	other, conn2 := newTunnelProbe(t, srv)
	other.Userid = viewer
	registerProbeSession(srv, other, 78)
	srv.setLevel(viewer, "level_012_north_sea")

	rod := srv.fishingState(winner)
	f := &RolledFish{FishGUID: newFishGUID(), LocLevel: level, Species: target.Species, Grade: 3, WeightG: 1450, BaitItem: "worm_01"}
	rod.mu.Lock()
	srv.randFloat = func() float64 { return 0.10 }
	srv.selectBountyLocked(rod, f, now)
	if f.BountyID != "" || f.WeightG != 1450 {
		t.Fatalf("roll at the 10%% limit changed the normal fish: %+v", f)
	}
	srv.randFloat = func() float64 { return 0.0999 }
	srv.selectBountyLocked(rod, f, now)
	srv.randFloat = nil
	rod.Pending = f
	rod.mu.Unlock()
	if f.BountyID != target.ID || f.WeightG != target.WeightG {
		t.Fatalf("eligible natural fish was not assigned %+v", f)
	}
	saved, err := db.LoadFishingState(ctx, winner)
	if err != nil || saved == nil || saved.Pending == nil || rolledFishFromStore(saved.Pending).BountyID != f.BountyID {
		t.Fatalf("failed to persist live bounty encounter %+v / %v", saved, err)
	}
	_, before := walletOf(t, winner, srv)
	if _, err := srv.settleCatchOnce(ctx, winner, f, 1); err != nil {
		t.Fatal(err)
	}
	for _, conn := range []*tunnel.Conn{conn1, conn2} {
		env := awaitPushEnvelope(t, conn)
		v, _, err := proto.DecodeValue(env.Body, 0, srv.Table())
		if env.Main != 24 || env.Sub != 27 || err != nil {
			t.Fatalf("wrong announcement %d/%d %v", env.Main, env.Sub, err)
		}
		message := v.ArgItem(0)
		kind, body := message.Field(0), message.Field(1)
		if kind.U32() != 100 || !strings.Contains(body.StrOr(), "180金币") {
			t.Fatalf("wrong announcement %+v", message)
		}
	}
	if r, err := srv.settleCatchOnce(ctx, winner, f, 1); err != nil || !r.replayed {
		t.Fatalf("not a catch replay %+v / %v", r, err)
	}
	_, after := walletOf(t, winner, srv)
	if after-before != 18500 {
		t.Fatalf("balance increment %d cents, want 180 bounty plus 5 trophy gold", after-before)
	}
	fish, err := db.BountyFishList(ctx, week+604800, level)
	if err != nil || len(fish) != 1 || fish[0].CaughtUID != winner || fish[0].Bait != "worm_01" {
		t.Fatalf("past bounty history %+v / %v", fish, err)
	}
	own := bountyPageRows(fish, week, winner)[0]
	otherView := bountyPageRows(fish, week, viewer)[0]
	if !strings.Contains(own.Name, "你已钓获") || !strings.Contains(otherView.Name, "Bounty Angler") ||
		len(own.History) != 1 || own.History[0].WeightKG != 1.4 {
		t.Fatalf("wrong status or history %+v / %+v", own, otherView)
	}
}

func TestBountyRewardDifficulty(t *testing.T) {
	if bountyReward(1, 0) != 20 || bountyReward(0.0001, 1) != 300 ||
		bountyReward(.01, .2) <= bountyReward(.1, .2) ||
		bountyReward(.01, .8) <= bountyReward(.01, .2) {
		t.Fatal("reward must increase with rarity and bait competition within 20–300")
	}
}

func TestBountyCalibrationAsset(t *testing.T) {
	c, err := readBountyCalibration(bountyCalibrationJSON)
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 2 || len(c["level_001_lake"]) != 4 || len(c["level_012_north_sea"]) != 1 {
		t.Fatalf("unexpected calibrated slate: %+v", c)
	}
	if _, err := readBountyCalibration([]byte(`{"map":[{"species":"perch","grade":3,"from_g":10,"bands":[{"through_g":15,"ppm":100001}]}]}`)); err == nil {
		t.Fatal("accepted a per-bite probability above 10%")
	}
}
