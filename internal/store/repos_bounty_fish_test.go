package store

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestBountyFishReservationAndCrossWeek(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "bounty.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Now().Unix()
	week := now - 100
	const level = "level_001_lake"
	target := BountyFish{ID: "bounty", Species: "perch", Grade: 3, WeightG: 1380, LengthM: 0.4, Gold: 180, EncounterPPM: 100000}
	if err := db.CreateBountyWeek(ctx, week, level, now, []BountyFish{target}); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []int64{51, 52} {
		if _, err := db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
	}
	makeState := func(uid int64, guid string) *FishingState {
		return &FishingState{UID: uid, RodGUID: "rod", Pending: &FishingFish{
			BountyID: target.ID, FishGUID: guid, LocLevel: level, Species: target.Species,
			Grade: target.Grade, WeightG: target.WeightG,
		}}
	}
	first, second := makeState(51, "first"), makeState(52, "second")
	type result struct {
		st  *FishingState
		ok  bool
		err error
	}
	attempts := make(chan result, 2)
	var group sync.WaitGroup
	for _, st := range []*FishingState{first, second} {
		group.Add(1)
		go func() {
			defer group.Done()
			ok, err := db.ReserveBountyFish(ctx, st, now)
			attempts <- result{st, ok, err}
		}()
	}
	group.Wait()
	close(attempts)
	var reserved, waiting *FishingState
	for attempt := range attempts {
		if attempt.err != nil {
			t.Fatal(attempt.err)
		}
		if attempt.ok {
			if reserved != nil {
				t.Fatal("both players reserved the same target")
			}
			reserved = attempt.st
		} else {
			waiting = attempt.st
		}
	}
	if reserved == nil || waiting == nil {
		t.Fatal("expected one reservation and one conflict")
	}
	snapshot, err := db.LoadFishingState(ctx, reserved.UID)
	if err != nil || snapshot == nil || snapshot.Pending == nil || snapshot.Pending.BountyID != target.ID {
		t.Fatalf("reservation did not persist fish %+v / %v", snapshot, err)
	}
	oldEncounter := reserved.Pending.FishGUID
	reserved.Pending = nil
	if err := db.SaveFishingState(ctx, reserved); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ReserveBountyFish(ctx, waiting, now); err != nil || !ok {
		t.Fatalf("escaped fish did not return to pool %v / %v", ok, err)
	}
	claim := func(uid, at int64, encounter string) BountyFish {
		t.Helper()
		tx, err := db.SQL.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f, err := ClaimBountyFishTx(ctx, tx, uid, at, target.ID, encounter, level,
			target.Species, target.Grade, target.WeightG, "test_bait")
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return f
	}
	if f := claim(reserved.UID, now, oldEncounter); f.ID != "" {
		t.Fatalf("old encounter was credited %+v", f)
	}
	// Keep the occupancy alive across the rollover to isolate the week boundary
	// from the lease check.
	if _, err := db.SQL.Exec(`UPDATE bounty_fish SET reserved_until=? WHERE id=?`, week+605000, target.ID); err != nil {
		t.Fatal(err)
	}
	if f := claim(waiting.UID, week+604800, waiting.Pending.FishGUID); f.ID != "" {
		t.Fatalf("last week's fish was credited at the boundary %+v", f)
	}
	if f := claim(waiting.UID, week+604799, waiting.Pending.FishGUID); f.Gold != 180 {
		t.Fatalf("valid encounter failed to claim %+v", f)
	}
	if f := claim(waiting.UID, week+604799, waiting.Pending.FishGUID); f.ID != "" {
		t.Fatalf("same target could be claimed again %+v", f)
	}
}

func TestBountyMigrationOldSaveAndRollback(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`
		DROP TRIGGER bounty_fish_pending_update;
		DROP TRIGGER bounty_fish_pending_delete;
		DROP TABLE bounty_fish;
		DROP TABLE bounty_week;
		DELETE FROM schema_migrations WHERE version IN (106,107);
		INSERT INTO profile(uid,name,gold) VALUES (51,'old angler',7000);
		CREATE TRIGGER fail_bounty_migration BEFORE INSERT ON schema_migrations
			WHEN NEW.version=106 BEGIN SELECT RAISE(ABORT,'test failure'); END;
	`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("artificial migration failure was ignored")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='bounty_fish'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM profile WHERE uid=51 AND gold=7000`, 1)
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_bounty_migration`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=106`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='bounty_fish'`, 1)
}

func TestCalibratedBountyCutoverKeepsClaimsAndReservations(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "bounty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Now().Unix()
	week := now - 10
	if _, err := db.SQL.Exec(`
		INSERT INTO bounty_fish(id,week,level,species,grade,weight_g,length_m,gold,caught_uid,reserved_until)
		VALUES ('claim',?,'map','clam',3,1000,.2,90,54,0),
		       ('in_fight',?,'map','pike',3,1000,.2,90,0,?),
		       ('pending',?,'map','cod',3,1000,.2,90,0,0),
		       ('quiet',?,'quiet','cod',3,1000,.2,90,0,0)`, week, week, now+60, week, week); err != nil {
		t.Fatal(err)
	}
	fish := []BountyFish{
		{ID: "duplicate", Species: "clam", Grade: 3, WeightG: 1000, LengthM: .2, Gold: 90, EncounterPPM: 50000},
		{ID: "new", Species: "perch", Grade: 3, WeightG: 1000, LengthM: .2, Gold: 90, EncounterPPM: 50000},
		{ID: "extra", Species: "salmon", Grade: 3, WeightG: 1000, LengthM: .2, Gold: 90, EncounterPPM: 50000},
	}
	for range 2 {
		if err := db.CreateBountyWeek(ctx, week, "map", now, fish); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateBountyWeek(ctx, week, "quiet", now, nil); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM bounty_fish WHERE id IN ('claim','in_fight','new')`, 3)
	assertCount(t, db, `SELECT COUNT(*) FROM bounty_fish`, 3)
	assertCount(t, db, `SELECT COUNT(*) FROM bounty_week`, 2)
	if _, err := db.SQL.Exec(`UPDATE bounty_fish SET reserved_until=0 WHERE id='in_fight'`); err != nil {
		t.Fatal(err)
	}
	list, err := db.BountyFishList(ctx, week, "map")
	if err != nil || len(list) != 2 {
		t.Fatalf("expired legacy encounter visible: %v, %v", list, err)
	}
}
