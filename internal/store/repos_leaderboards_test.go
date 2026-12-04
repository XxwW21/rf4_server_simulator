package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openPreLeaderboardDB creates the schema that users upgrade from, through the real migrator.
func openPreLeaderboardDB(t testing.TB) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "leaderboards.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.SQL.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at REAL NOT NULL);
		INSERT INTO schema_migrations VALUES(78,'migrations/00078_fish_leaderboards.sql',0),
		(79,'migrations/00079_china_player_region.sql',0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`DELETE FROM schema_migrations WHERE version IN (78,79)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestFishLeaderboardMigrationAndIndex(t *testing.T) {
	db := openPreLeaderboardDB(t)
	if _, err := db.SQL.Exec(`INSERT INTO catch_log(ts,source,uid,fish_key,weight_g,tackle_cat,loc) VALUES
		(1796601601,'keep',100,'roach',300,1,'loc_test'),
		(1796601602,'release',100,'roach',200,2,'loc_test'),
		(1796601603,'admin_record_restore',100,'roach',999,0,'loc_test');
		ALTER TABLE catch_log ADD COLUMN board_rod_type INTEGER NOT NULL DEFAULT 0;
		CREATE TRIGGER reject_leaderboard_migration BEFORE INSERT ON schema_migrations
		WHEN NEW.version=78 BEGIN SELECT RAISE(ABORT,'injected'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("expected migration fault: %v", err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('catch_log') WHERE name LIKE 'board_%'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE name='fish_leaderboard_top'`, 0)
	if _, err := db.SQL.Exec(`DROP TRIGGER reject_leaderboard_migration`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM catch_log`, 3)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_leaderboard_top`, 6)
	board := LeaderboardKey{Scope: "weekly", Period: 1796601600, Kind: "DEF", Region: "CN"}
	catches, err := db.LeaderboardCatches(t.Context(), board)
	if err != nil || len(catches) != 2 || catches[0].WeightG != 300 || catches[1].WeightG != 200 {
		t.Fatalf("migrated ranking = %+v, err=%v", catches, err)
	}
	rows, err := db.SQL.QueryContext(t.Context(), `EXPLAIN QUERY PLAN `+leaderboardCatchesQuery,
		board.Scope, board.Period, board.Kind, board.Region)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	detail := strings.Join(plan, " | ")
	t.Log(detail)
	if !strings.Contains(detail, "SEARCH top USING PRIMARY KEY (scope=? AND period=? AND kind=? AND region=?)") ||
		!strings.Contains(detail, "SEARCH c USING INTEGER PRIMARY KEY") || strings.Contains(detail, "TEMP B-TREE") {
		t.Fatalf("ranking lost its index or added a sort: %s", detail)
	}
}

func TestChinaRegionUpgradeMergesPriorLeaderboardHistory(t *testing.T) {
	db := openPreLeaderboardDB(t)
	if _, err := db.SQL.Exec(`INSERT INTO schema_migrations VALUES(79,'migrations/00079_china_player_region.sql',0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`DELETE FROM schema_migrations WHERE version=79;
		INSERT INTO profile(uid,name,region) VALUES(1,'CN','CN'),(2,'RU','RU'),(3,'old numeric','3'),(4,'unknown',NULL);
		INSERT INTO catch_log(ts,source,uid,fish_key,weight_g,board_region) VALUES
		(1796601601,'catch',1,'perch',500,'CN'), (1796601602,'keep',2,'perch',600,'RU'),
		(1796601603,'catch',3,'perch',550,'');
		INSERT INTO fish_leaderboard_closed_week VALUES
		(1796601600,'DEF','CN','{"scope":"old China"}'),
		(1796601600,'DEF','GL','{"scope":"all players"}'),
		(1796601600,'TL','CN','{"scope":"CN only"}');`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM profile WHERE region='CN'`, 4)
	assertCount(t, db, `SELECT COUNT(*) FROM catch_log`, 3)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_leaderboard_top WHERE region<>'CN'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_leaderboard_closed_week WHERE region='legacy:CN'`, 2)
	board := LeaderboardKey{Scope: "weekly", Period: 1796601600, Kind: "DEF", Region: "CN"}
	rows, err := db.LeaderboardCatches(t.Context(), board)
	if err != nil || len(rows) != 3 || rows[0].UID != 2 || rows[1].UID != 3 || rows[2].UID != 1 {
		t.Fatalf("China board lost previous global catches: %+v, %v", rows, err)
	}
	sealed, err := db.CloseLeaderboardWeek(t.Context(), board, func(_ []LeaderboardCatch) ([]byte, error) {
		t.Fatal("previous global snapshot must be reused")
		return nil, nil
	})
	if err != nil || string(sealed) != `{"scope":"all players","region":"CN"}` {
		t.Fatalf("sealed result %s, %v", sealed, err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO catch_log(ts,source,uid,fish_key,weight_g,board_region)
		VALUES(1796601604,'catch',2,'perch',700,'RU')`); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_leaderboard_top WHERE region<>'CN'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_leaderboard_top WHERE scope='weekly' AND kind='DEF' AND region='CN'`, 4)
}

func TestLeaderboardCloseWaitsForCatchTransaction(t *testing.T) {
	writer := openIntegrityTestDB(t)
	reader, err := Open(writer.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	period := int64(1795996800)
	board := LeaderboardKey{Scope: "weekly", Period: period, Kind: "DEF", Region: "CN"}
	tx, err := writer.SQL.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO catch_log(ts,source,uid,fish_key,weight_g) VALUES(?, 'catch', 1, 'perch', 501)`, period+604799); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := reader.CloseLeaderboardWeek(t.Context(), board, func(catches []LeaderboardCatch) ([]byte, error) {
			if len(catches) != 1 || catches[0].WeightG != 501 {
				t.Errorf("snapshot missed in-flight settlement: %+v", catches)
			}
			return []byte(`{"sealed":true}`), nil
		})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("week closed before catch committed: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func BenchmarkFishLeaderboardLoad(b *testing.B) {
	for _, tc := range []struct {
		label   string
		catches int
	}{{"10k", 10_000}, {"1m", 1_000_000}} {
		b.Run(tc.label, func(b *testing.B) {
			db := openPreLeaderboardDB(b)
			if _, err := db.SQL.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
				INSERT INTO catch_log(ts,source,uid,fish_key,weight_g,xp,loc_level)
				SELECT 1796601600+(i%604799),'catch',1+i%1000,printf('fish_%03d',i%250),100+i%10007,40,'level_a' FROM n`, tc.catches); err != nil {
				b.Fatal(err)
			}
			if _, err := db.SQL.Exec(`INSERT INTO schema_migrations VALUES(79,'migrations/00079_china_player_region.sql',0)`); err != nil {
				b.Fatal(err)
			}
			start := time.Now()
			if err := db.Migrate(); err != nil {
				b.Fatal(err)
			}
			migrate := time.Since(start)
			if _, err := db.SQL.Exec(`DELETE FROM schema_migrations WHERE version=79`); err != nil {
				b.Fatal(err)
			}
			start = time.Now()
			if err := db.Migrate(); err != nil {
				b.Fatal(err)
			}
			merge := time.Since(start)
			board := LeaderboardKey{Scope: "weekly", Period: 1796601600, Kind: "DEF", Region: "CN"}
			for b.Loop() {
				got, err := db.LeaderboardCatches(b.Context(), board)
				if err != nil || len(got) != 1250 {
					b.Fatalf("rank rows=%d err=%v", len(got), err)
				}
			}
			b.ReportMetric(float64(migrate.Milliseconds()), "ms/upgrade")
			b.ReportMetric(float64(merge.Nanoseconds())/1e6, "ms/region-merge")
			b.ReportMetric(1250, "rank-rows/op")
		})
	}
}
