package store

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPublicProfileRecordCandidatesBackfillAndRepair(t *testing.T) {
	db := openPrePublicProfile(t)
	if _, err := db.SQL.Exec(`
		INSERT INTO catch_log(id,uid,ts,source,fish_key,weight_g,bait,xp,silver,tackle_cat) VALUES
			(1,10,1001,'keep','perch',800,'worm',120,150,1),
			(2,10,1002,'keep','perch',1200,'worm',100,120,1),
			(3,10,1003,'release','perch',600,'',500,500,1),
			(4,20,1004,'keep','perch',9000,'corn',1000,1000,3);
		CREATE TRIGGER reject_record_migration BEFORE INSERT ON schema_migrations
		WHEN NEW.version=102 BEGIN SELECT RAISE(ABORT,'injected'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("缺少迁移回滚: %v", err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE name='public_profile_record'`, 0)
	if _, err := db.SQL.Exec(`DROP TRIGGER reject_record_migration`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	check := func(uid int64, weights ...int64) {
		t.Helper()
		_, cards, err := db.PublicProfileCatchStats(t.Context(), uid, false)
		var got []int64
		for _, card := range cards {
			got = append(got, card.WeightG)
		}
		if err != nil || !reflect.DeepEqual(got, weights) {
			t.Fatalf("uid=%d: candidates %v, want %v, error %v", uid, got, weights, err)
		}
	}
	check(10, 800, 1200)
	check(20, 9000)
	if _, err := db.SQL.Exec(`UPDATE catch_log SET source='release',xp=200,silver=220 WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM public_profile_catch_dirty`, 0)
	check(10, 1200)
	if _, err := db.SQL.Exec(`UPDATE catch_log SET xp=100,silver=120 WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM public_profile_catch_dirty`, 1)
	check(10, 800, 1200)
	if _, err := db.SQL.Exec(`UPDATE catch_log SET bait='spinner_old',xp=800,tackle_cat=0 WHERE id=3; DELETE FROM catch_log WHERE id=1;`); err != nil {
		t.Fatal(err)
	}
	check(10, 1200, 600)
	if _, err := db.SQL.Exec(`INSERT INTO catch_log(uid,ts,source,fish_key,weight_g,bait,xp,silver,tackle_cat)
		VALUES(10,1005,'keep','perch',1800,'corn',900,700,3)`); err != nil {
		t.Fatal(err)
	}
	check(10, 1200, 600, 1800)
	check(20, 9000)
	if _, err := db.SQL.Exec(`DELETE FROM catch_log WHERE uid=10`); err != nil {
		t.Fatal(err)
	}
	check(10)
}

func openPrePublicProfile(t testing.TB) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "profile.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// 模拟已有排行迁移标记，聚合测试隔离开另一套排行榜索引。
	if _, err := db.SQL.Exec(`
		CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at REAL NOT NULL);
		INSERT INTO schema_migrations VALUES (78,'migrations/00078_fish_leaderboards.sql',0),
			(79,'migrations/00079_china_player_region.sql',0),
			(80,'migrations/00080_public_player_profile.sql',0),
			(102,'migrations/00102_public_profile_records.sql',0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`DELETE FROM schema_migrations WHERE version IN (80,102)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPublicProfileCatchBackfillAndRepair(t *testing.T) {
	db := openPrePublicProfile(t)
	ctx := t.Context()
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO catch_log (id,uid,fish_key,weight_g,grade,source,ts,loc,loc_level) VALUES
		(1,200,'roach',1200,4,'release',1700000010,'old','lake'),
		(2,200,'roach',1200,3,'keep',1700000005,'lake',''),
		(3,200,'roach',1000,2,'catch',1700000020,'lake',''),
		(4,100,'roach',1500,4,'keep',1700000020,'lake','');
		CREATE TRIGGER reject_profile_migration BEFORE INSERT ON schema_migrations
		    WHEN NEW.version=80 BEGIN SELECT RAISE(ABORT,'injected'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("未触发回滚: %v", err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE name='public_profile_catch'`, 0)
	if _, err := db.SQL.Exec(`DROP TRIGGER reject_profile_migration`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	check := func(uid, best, total, trophy, blue, waterBest int64) {
		t.Helper()
		r, err := db.PublicProfileCatches(ctx, uid)
		if err != nil || len(r) != 2 || r[0].Water != "" || r[0].ID != best || r[0].Total != total ||
			r[0].Trophy != trophy || r[0].Blue != blue || r[1].Water != "lake" || r[1].ID != waterBest {
			t.Fatalf("uid=%d 纪录聚合: %+v %v", uid, r, err)
		}
		if n, err := db.PublicProfileTrophySpecies(ctx, uid); err != nil || n != 1 {
			t.Fatalf("uid=%d 奖杯鱼种数: %d %v", uid, n, err)
		}
	}
	check(200, 2, 3, 2, 1, 2)
	check(100, 4, 1, 1, 1, 4)
	if _, err := db.SQL.Exec(`
		INSERT INTO catch_log(id,uid,fish_key,weight_g,grade,source,ts,loc) VALUES
			(5,200,'roach',1300,4,'catch',1700000025,'lake');
		UPDATE catch_log SET source='keep' WHERE id=5;
	`); err != nil {
		t.Fatal(err)
	}
	check(200, 5, 4, 3, 2, 5)
	assertCount(t, db, `SELECT COUNT(*) FROM public_profile_catch_dirty`, 0)
	if _, err := db.SQL.Exec(`UPDATE catch_log SET weight_g=1300,ts=1700000001 WHERE id=1; DELETE FROM catch_log WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM public_profile_catch_dirty WHERE uid=200`, 1)
	check(200, 1, 3, 2, 2, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM public_profile_catch_dirty`, 0)
	check(100, 4, 1, 1, 1, 4)
	if _, err := db.SQL.Exec(`DELETE FROM catch_log WHERE uid=200`); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.PublicProfileCatches(ctx, 200); err != nil || len(rows) != 0 {
		t.Fatalf("删档后仍有纪录: %+v %v", rows, err)
	}
}

func TestPublicProfilePlaytimeOverlappingIntervals(t *testing.T) {
	db := openPrePublicProfile(t)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	for _, window := range [][2]int64{{100, 160}, {100, 160}, {120, 190}, {220, 250}, {220, 240}} {
		if err := db.AddPublicProfilePlaytime(t.Context(), 100, window[0], window[1]); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT seconds FROM public_profile_playtime WHERE uid=100`, 120)
}

func BenchmarkPublicProfileCatches(b *testing.B) {
	for _, history := range []int{1000, 1000000} {
		b.Run(fmt.Sprintf("history_%d", history), func(b *testing.B) {
			db := openPrePublicProfile(b)
			if _, err := db.SQL.Exec(`
				WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
				INSERT INTO catch_log(uid,fish_key,weight_g,ts,grade,source,loc,bait,xp,silver,tackle_cat)
				SELECT 200,'fish_' || (n%100),n%10000,1700000000+n,2+(n%3),'keep','lake_' || (n%9),
				       'bait_'||(n%40),n%851,n%233,1+(n%3) FROM seq
			`, history); err != nil {
				b.Fatal(err)
			}
			if err := db.Migrate(); err != nil {
				b.Fatal(err)
			}
			want, cards, err := db.PublicProfileCatchStats(b.Context(), 200, false)
			if err != nil || len(want) < 100 || len(cards) < 100 || len(cards) > 305 {
				b.Fatalf("无有效样本: %d 分组, %d 候选, %v", len(want), len(cards), err)
			}
			b.ResetTimer()
			b.ReportAllocs()
			for range b.N {
				got, candidates, err := db.PublicProfileCatchStats(context.Background(), 200, false)
				if err != nil || len(got) != len(want) || len(candidates) != len(cards) {
					b.Fatalf("查询失败: %d 分组, %d 候选, %v", len(got), len(candidates), err)
				}
			}
			b.ReportMetric(float64(len(want)), "result_rows")
			b.ReportMetric(float64(len(cards)), "card_candidates")
		})
	}
}
