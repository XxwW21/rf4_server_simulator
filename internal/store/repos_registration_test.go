package store

import (
	"errors"
	"strings"
	"testing"
)

func TestRegistrationCodeIsSingleUseAcrossConnections(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := t.Context()
	other, err := Open(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	code, err := db.CreateRegistrationCode(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.SQL.QueryRowContext(ctx, "SELECT code_hash FROM registration_code").Scan(&stored); err != nil || stored == code || len(stored) != 64 {
		t.Fatalf("expected code digest, err=%v", err)
	}

	type result struct {
		uid int64
		err error
	}
	ready := make(chan struct{})
	results := make(chan result, 2)
	for i, backend := range []*DB{db, other} {
		go func() {
			<-ready
			name := []string{"angler_a", "angler_b"}[i]
			uid, err := backend.RegisterAccount(ctx, strings.ToLower(code), name, "web-fixture", "game-fixture")
			results <- result{uid, err}
		}()
	}
	close(ready)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || first.uid < 100000 || first.uid > 999999 || !errors.Is(second.err, ErrRegistrationCode) {
		t.Fatalf("expected one six-digit UID and one rejection: %+v %+v", first, second)
	}
	p, err := db.GetProfile(ctx, first.uid)
	if err != nil || p.Silver != 100000 || p.Gold != 0 {
		t.Fatalf("expected 1000 silver: %+v %v", p, err)
	}
	assertCount(t, db, "SELECT count(*) FROM account", 1)
	assertCount(t, db, "SELECT count(*) FROM txn WHERE kind='registration_credit' AND silver_delta=100000", 1)

	// A different code creates an independent account with a different random UID.
	nextCode, err := db.CreateRegistrationCode(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	next, err := db.RegisterAccount(ctx, nextCode, "angler_c", "web-fixture", "game-fixture")
	if err != nil || next == first.uid || next < 100000 || next > 999999 {
		t.Fatalf("expected a different six-digit UID: %d %v", next, err)
	}
}

func TestRegistrationFailureLeavesCodeAvailable(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := t.Context()
	if _, err := db.CreateAccount(ctx, "name_taken", "existing"); err != nil {
		t.Fatal(err)
	}
	code, err := db.CreateRegistrationCode(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RegisterAccount(ctx, code, "name_taken", "web", "game"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("expected a name conflict, got %v", err)
	}
	if _, err := db.SQL.Exec(`
		CREATE TRIGGER reject_registration_credit BEFORE INSERT ON txn
		WHEN NEW.kind='registration_credit' BEGIN SELECT RAISE(ABORT,'test credit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RegisterAccount(ctx, code, "name_free", "web", "game"); err == nil {
		t.Fatal("account creation should fail with the welcome-credit write")
	}
	assertCount(t, db, "SELECT count(*) FROM profile", 1)
	assertCount(t, db, "SELECT count(*) FROM account", 1)
	assertCount(t, db, "SELECT count(*) FROM registration_code WHERE redeemed_uid IS NOT NULL", 0)
	if _, err := db.SQL.Exec("DROP TRIGGER reject_registration_credit"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RegisterAccount(ctx, code, "name_free", "web", "game"); err != nil {
		t.Fatal(err)
	}
}

func TestRegistrationUIDWrapsAndRespectsReservations(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := t.Context()
	if _, err := db.SQL.Exec(`
		INSERT INTO profile(uid,name) VALUES(999999,'previous');
		INSERT INTO account(username,password_hash,userid,created_ts,updated_ts)
		VALUES('retained','hash',100000,0,0);
		INSERT INTO kv(k,v) VALUES('player-deleted/100001','1'),('userid_seq','100001');
		INSERT INTO registration_code(code_hash,created_ts,redeemed_uid,redeemed_ts)
		VALUES('reserved',0,100002,1)`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	uid, lookupErr := availableRegistrationUID(ctx, tx, 999999)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if lookupErr != nil || uid != 100003 {
		t.Fatalf("expected wrap past profile, account, tombstone and redeemed UID, got %d %v", uid, lookupErr)
	}

	if uid, err := db.NextUserid(ctx); err != nil || uid != 100003 {
		t.Fatalf("sequential allocator took a registered UID: %d %v", uid, err)
	}
	if err := db.KVSet(ctx, useridSeqKey, "100001"); err != nil {
		t.Fatal(err)
	}
	account, err := db.CreateAccount(ctx, "admin_created", "web")
	if err != nil || account.Userid != 100003 {
		t.Fatalf("admin allocator took a registered UID: %+v %v", account, err)
	}
}

func TestRegistrationMigrationUpgradeAndRollback(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 104)
	if _, err := db.SQL.Exec(`
		INSERT INTO profile(uid,name,silver) VALUES(23,'existing',98521);
		INSERT INTO account(username,password_hash,game_password_hash,userid,created_ts,updated_ts)
		VALUES('existing','web','game',23,0,0);
		CREATE TRIGGER fail_registration_migration BEFORE INSERT ON schema_migrations
		WHEN NEW.version=105 BEGIN SELECT RAISE(ABORT,'test migration failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("expected forced migration failure")
	}
	assertCount(t, db, "SELECT count(*) FROM sqlite_master WHERE name='registration_code'", 0)
	assertCount(t, db, "SELECT count(*) FROM profile WHERE uid=23 AND silver=98521", 1)
	if _, err := db.SQL.Exec("DROP TRIGGER fail_registration_migration"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, "SELECT count(*) FROM schema_migrations WHERE version=105", 1)
	assertCount(t, db, "SELECT count(*) FROM account WHERE userid=23 AND game_password_hash='game'", 1)
	assertCount(t, db, "SELECT count(*) FROM profile WHERE uid=23 AND silver=98521", 1)
	if err := ValidateTableOwnership(t.Context(), db); err != nil {
		t.Fatal(err)
	}
}
