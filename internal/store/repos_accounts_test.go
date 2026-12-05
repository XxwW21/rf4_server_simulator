package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openAccountTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "accounts.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestCreateAccountAllocatesProfile(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()

	acc, err := db.CreateAccount(ctx, "alice", "$2a$10$fakehash")
	if err != nil {
		t.Fatal(err)
	}
	if acc.Userid <= 0 {
		t.Fatalf("CreateAccount 未分配 uid: %+v", acc)
	}
	if acc.Status != "active" {
		t.Fatalf("新账号 status=%q，期望 active", acc.Status)
	}
	if _, err := db.GetProfile(ctx, acc.Userid); err != nil {
		t.Fatalf("建号后档案不存在: %v", err)
	}
	if _, err := db.CreateAccount(ctx, "alice", "$2a$10$other"); err == nil {
		t.Fatal("重复 username 未报错")
	}
	got, err := db.AccountByUsername(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got.Userid != acc.Userid {
		t.Fatalf("AccountByUsername uid=%d，期望 %d", got.Userid, acc.Userid)
	}
}

func TestBindAndResolve(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, "bob", "h")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BindAccountIP(ctx, acc.ID, "1.2.3.4", time.Hour); err != nil {
		t.Fatal(err)
	}
	uid, ok, err := db.BoundUserid(ctx, "1.2.3.4", time.Now())
	if err != nil || !ok {
		t.Fatalf("BoundUserid ok=%v err=%v", ok, err)
	}
	if uid != acc.Userid {
		t.Fatalf("BoundUserid uid=%d，期望 %d", uid, acc.Userid)
	}
}

func TestBindingExpiryBoundary(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, "carol", "h")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BindAccountIP(ctx, acc.ID, "1.2.3.5", time.Hour); err != nil {
		t.Fatal(err)
	}
	// expires_ts == now 视为过期（绑定发生在当下，now+ttl 恰为过期点之后）
	if _, ok, err := db.BoundUserid(ctx, "1.2.3.5", time.Now().Add(time.Hour)); err != nil || ok {
		t.Fatalf("过期边界应不命中: ok=%v err=%v", ok, err)
	}
}

func TestBindingLastWriteWins(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	a, err := db.CreateAccount(ctx, "dave", "h")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateAccount(ctx, "erin", "h")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BindAccountIP(ctx, a.ID, "1.2.3.6", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.BindAccountIP(ctx, b.ID, "1.2.3.6", time.Hour); err != nil {
		t.Fatal(err)
	}
	uid, ok, err := db.BoundUserid(ctx, "1.2.3.6", time.Now())
	if err != nil || !ok {
		t.Fatalf("BoundUserid ok=%v err=%v", ok, err)
	}
	if uid != b.Userid {
		t.Fatalf("后绑定者胜出: uid=%d，期望 %d", uid, b.Userid)
	}
}

func TestDisabledAccountBindingInvalid(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, "frank", "h")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BindAccountIP(ctx, acc.ID, "1.2.3.7", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAccountStatus(ctx, acc.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.BoundUserid(ctx, "1.2.3.7", time.Now()); err != nil || ok {
		t.Fatalf("禁用账号绑定应立即失效: ok=%v err=%v", ok, err)
	}
}

func TestNextUseridSharedCounter(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	first, err := db.NextUserid(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.NextUserid(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if second <= first {
		t.Fatalf("NextUserid 未递增: %d → %d", first, second)
	}
	// 与既有 kv "userid_seq" 计数器同键
	v, ok, err := db.KVGet(ctx, "userid_seq")
	if err != nil || !ok {
		t.Fatalf("kv userid_seq 未写入: ok=%v err=%v", ok, err)
	}
	if v != "2" {
		t.Fatalf("kv userid_seq=%q，期望 2", v)
	}
}
func TestGamePasswordMigrationUpgradesExistingAccount(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 74)
	legacyAccounts, err := migrationsFS.ReadFile("migrations/00103_accounts.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(string(legacyAccounts) + `
		INSERT INTO schema_migrations VALUES(75,'migrations/00075_accounts.sql',42);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO account(username, password_hash, userid, status, created_ts, updated_ts)
		VALUES('legacy-migration', 'existing-hash', 73, 'active', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_native_account BEFORE INSERT ON schema_migrations
		WHEN NEW.name='migrations/00104_account_game_password.sql'
		BEGIN SELECT RAISE(ABORT,'test migration failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("migration failure was ignored")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('account') WHERE name='game_password_hash'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=75 AND name='migrations/00075_accounts.sql'`, 1)
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_native_account`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	account, err := db.AccountByUsername(t.Context(), "legacy-migration")
	if err != nil || account.PasswordHash != "existing-hash" || account.GamePasswordHash != "" {
		t.Fatalf("legacy account was not preserved: %v", err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=75 AND name='migrations/00075_runtime_uid_indexes.sql'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=103 AND name='migrations/00103_accounts.sql' AND applied_at=42`, 1)
}

func TestAccountMigrationKeepsPreviouslyAppliedGamePasswords(t *testing.T) {
	for _, legacy := range []struct {
		label           string
		accountsVersion int
		accountsName    string
		passwordVersion int
		passwordName    string
	}{
		{"original account branch", 75, "migrations/00075_accounts.sql", 76, "migrations/00076_account_game_password.sql"},
		{"existing public server", 100, "migrations/00100_accounts.sql", 101, "migrations/00101_account_game_password.sql"},
	} {
		t.Run(legacy.label, func(t *testing.T) {
			db := openCatchHistoryDBAtVersion(t, 74)
			for _, name := range []string{"migrations/00103_accounts.sql", "migrations/00104_account_game_password.sql"} {
				body, err := migrationsFS.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.SQL.Exec(string(body)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.SQL.Exec(`INSERT INTO schema_migrations VALUES(?,?,42),(?,?,43)`,
				legacy.accountsVersion, legacy.accountsName, legacy.passwordVersion, legacy.passwordName); err != nil {
				t.Fatal(err)
			}
			if _, err := db.SQL.Exec(`INSERT INTO account(username,password_hash,game_password_hash,userid,status,created_ts,updated_ts)
				VALUES('old-game-account','portal-hash','game-hash',73,'active',1,1)`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := db.Migrate(); err != nil {
					t.Fatal(err)
				}
			}
			account, err := db.AccountByUsername(t.Context(), "old-game-account")
			if err != nil || account.GamePasswordHash != "game-hash" {
				t.Fatalf("previously migrated account was not preserved: %+v, %v", account, err)
			}
			assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=75 AND name='migrations/00075_runtime_uid_indexes.sql'`, 1)
			assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=104 AND name='migrations/00104_account_game_password.sql' AND applied_at=43`, 1)
			assertCount(t, db, "SELECT COUNT(*) FROM schema_migrations WHERE version=100 AND name='migrations/00100_happy_hour_daily_minutes.sql'", 1)
			assertCount(t, db, "SELECT COUNT(*) FROM schema_migrations WHERE version=101 AND name='migrations/00101_happy_hour_started.sql'", 1)
		})
	}
}

func TestAccountMigrationAfterRollbackRetainsHappyHourActivation(t *testing.T) {
	db := openAccountTestDB(t)
	// The previous production binary retires the happy-hour migrations and
	// re-registers account migrations under their old version numbers.
	if _, err := db.SQL.Exec(`
		UPDATE schema_migrations SET version=9000000+version, name='retired/'||name
		WHERE version IN (100,101);
		INSERT INTO schema_migrations VALUES
			(100,'migrations/00100_accounts.sql',42),
			(101,'migrations/00101_account_game_password.sql',43);
		INSERT INTO account(username,password_hash,game_password_hash,userid,status,created_ts,updated_ts)
			VALUES('rollback-account','portal-hash','game-hash',73,'active',1,1);
		INSERT INTO happy_hour_state(uid,local_day,used_millis,last_tick,active,started)
			VALUES(73,date('now','+8 hours'),0,0,0,1);
	`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM account WHERE userid=73 AND game_password_hash='game-hash'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM happy_hour_state WHERE uid=73 AND started=1`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version IN (100,101,103,104)`, 4)
}
