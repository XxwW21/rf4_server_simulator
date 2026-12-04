package gameserver

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func leaderboardRequest(id string, region int, kind string, extra ...*proto.Value) *proto.Value {
	args := []*proto.Value{proto.StrVal(id), proto.U32(uint32(region)), proto.StrVal(kind), proto.StrVal("zh-CN")}
	return proto.Args524(append(args, extra...)...)
}

func TestFishLeaderboardViews(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := t.Context()
	weekStart := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	now := weekStart.Add(2 * time.Hour)
	if _, err := env.db.SQL.Exec(`INSERT INTO loc_alias(alias,loc) VALUES('level_test','loc_test');
		INSERT INTO species_weight(fish_key) VALUES('pending');
		INSERT INTO profile(uid,name,region) VALUES(100,'Angler A','CN'),(200,'Angler B','RU')`); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		weight, uid, rod, reel            int
		power, region, loc, level, source string
		excluded                          bool
	}{
		{900, 100, 3, 0, "", "CN", "loc_test", "level_test", "catch", false},
		{800, 100, 1, 0, "UL", "CN", "loc_test", "level_test", "catch", false},
		{700, 200, 1, 0, "L", "RU", "loc_other", "level_other", "keep", false},
		{600, 200, 9, 1, "", "RU", "loc_test", "level_test", "catch", false},
		{500, 100, 10, 2, "", "CN", "loc_test", "level_test", "catch", false},
		{400, 100, 11, 3, "", "CN", "loc_test", "level_test", "catch", false},
		{390, 100, 10, 4, "", "CN", "loc_test", "level_test", "catch", false},
		{350, 100, 15, 0, "", "CN", "loc_test", "level_test", "release", false},
		{340, 100, 16, 0, "", "CN", "loc_test", "level_test", "catch", false},
		{1100, 100, 0, 0, "", "", "loc_test", "", "keep", false},
		{2000, 100, 3, 0, "UL", "CN", "loc_test", "level_test", "admin_record_restore", false},
		{3000, 100, 3, 0, "UL", "CN", "loc_test", "level_test", "catch", true},
	} {
		_, err := env.db.SQL.ExecContext(ctx, `INSERT INTO catch_log(ts,loc,loc_level,fish_key,weight_g,source,bait,xp,uid,
			board_rod_type,board_rod_power,board_reel_size,board_region,board_excluded)
			VALUES(?,?,?,'roach',?,?,'worm',17,?,?,?,?,?,?)`, weekStart.Unix(), f.loc, f.level, f.weight, f.source,
			f.uid, f.rod, f.power, f.reel, f.region, f.excluded)
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(t *testing.T, id string, region int, kind string, want []int64) leaderboardFishResponse {
		t.Helper()
		raw, err := fishLeaderboardJSON(ctx, env.db, 21, leaderboardRequest(id, region, kind), now)
		if err != nil {
			t.Fatal(err)
		}
		var reply leaderboardFishResponse
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Records == nil || !reply.Success || reply.Type != kind || reply.ID != id || reply.Region != "CN" {
			t.Fatalf("bad response envelope: %s", raw)
		}
		var got []int64
		for _, group := range reply.Records {
			if group.Records == nil {
				t.Fatalf("null fish records for %q", group.Fish.ID)
			}
			if group.Fish.ID != "roach" {
				continue
			}
			for _, row := range group.Records {
				got = append(got, row.Weight)
				if row.User.Name == "" || row.Location.ID == "" || row.Bait.ID != "worm" || row.Date != weekStart.Unix() {
					t.Fatalf("incomplete catch: %+v", row)
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s/%s: got %v want %v", id, kind, got, want)
		}
		return reply
	}
	for _, tc := range []struct {
		kind    string
		weights []int64
	}{
		{"DEF", []int64{1100, 900, 800, 700, 600}}, {"TL", []int64{900}}, {"UL", []int64{800}},
		{"L", []int64{800, 700}}, {"BL", []int64{600, 500, 400}}, {"SEA", []int64{350, 340}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			for _, id := range []string{"weekly", "absolute"} {
				r := check(t, id, 0, tc.kind, tc.weights)
				if r.Records[0].Fish.ID != "pending" || len(r.Records[0].Records) != 0 {
					t.Fatalf("missing empty fish group: %+v", r.Records)
				}
			}
		})
	}
	check(t, "weekly", 4, "DEF", []int64{1100, 900, 800, 700, 600})
	check(t, "weekly", 4, "L", []int64{800, 700})
	check(t, "weekly", 1, "L", nil)
	check(t, "loc_test", 0, "DEF", []int64{1100, 900, 800, 600, 500})
	check(t, "level_test", 0, "DEF", []int64{1100, 900, 800, 600, 500})
	check(t, "missing", 0, "DEF", nil)
	check(t, "weekly", 0, "PICKER", nil)

	// 同一尾鱼入护时只改源记录，榜位和钓获时区域都保持原身份。
	if _, err := env.db.SQL.Exec(`UPDATE catch_log SET source='keep' WHERE weight_g=900;
		UPDATE profile SET region='RU' WHERE uid=100; DELETE FROM catch_log WHERE weight_g=1100`); err != nil {
		t.Fatal(err)
	}
	check(t, "absolute", 0, "DEF", []int64{900, 800, 700, 600, 500})
	check(t, "weekly", 4, "TL", []int64{900})
}

func TestFishLeaderboardRotationAndArchive(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := t.Context()
	monday := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	prevYear := time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC)
	yearStart := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, f := range []struct {
		at         time.Time
		fish       string
		uid, g, xp int
	}{
		{prevYear, "roach", 100, 2000, 15},
		{yearStart, "roach", 100, 1200, 15},
		{monday.Add(-500 * time.Microsecond), "roach", 100, 900, 30},
		{monday.Add(-time.Second), "perch", 200, 600, 20},
		{monday.Add(-2 * time.Second), "perch", 100, 600, 15},
		{monday.Add(-2 * time.Second), "perch", 200, 600, 70},
	} {
		_, err := env.db.SQL.ExecContext(ctx, `INSERT INTO catch_log(ts,fish_key,weight_g,xp,source,uid) VALUES(?,?,?,?,'catch',?)`,
			float64(f.at.Unix())+float64(f.at.Nanosecond())/1e9, f.fish, f.g, f.xp, f.uid)
		if err != nil {
			t.Fatal(err)
		}
	}
	readWeek := func(t *testing.T, id string, now time.Time) leaderboardWeekResponse {
		t.Helper()
		raw, err := fishLeaderboardJSON(ctx, env.db, 23, leaderboardRequest(id, 0, "DEF"), now)
		if err != nil {
			t.Fatal(err)
		}
		var response leaderboardWeekResponse
		if err := json.Unmarshal(raw, &response); err != nil || response.Region != "CN" || response.Winners == nil || response.Records == nil {
			t.Fatalf("weekly response %s: %v", raw, err)
		}
		return response
	}
	before := readWeek(t, "weekly", monday.Add(-time.Nanosecond))
	if len(before.Winners) != 1 || before.Winners[0].User.ID != 100 || before.Winners[0].XP != 45 || before.Winners[0].Records != 2 {
		t.Fatalf("weight/time/ID tie break or leader aggregation: %+v", before)
	}
	const insert = `INSERT INTO catch_log(ts,fish_key,weight_g,xp,source,uid) VALUES(?,'roach',1300,75,'catch',200)`
	if _, err := env.db.SQL.ExecContext(ctx, insert, monday.Unix()); err != nil {
		t.Fatal(err)
	}
	current := readWeek(t, "weekly", monday.In(time.FixedZone("SGT", 8*60*60)))
	if len(current.Winners) != 1 || current.Winners[0].User.ID != 200 || current.Winners[0].XP != 75 || current.Modified != monday.Unix() {
		t.Fatalf("new week at UTC midnight: %+v", current)
	}

	// 跨周新建 Server，第一次查询时补封前一周。并发读拿同一份快照。
	restarted := NewServer(env.srv.cfg, env.srv.log, nil)
	restarted.SetDB(env.db)
	var reads sync.WaitGroup
	for range 6 {
		reads.Go(func() {
			raw, err := fishLeaderboardJSON(ctx, restarted.DB, 23, leaderboardRequest("weekly_last", 0, "DEF"), monday)
			var response leaderboardWeekResponse
			if err != nil || json.Unmarshal(raw, &response) != nil || len(response.Winners) != 1 || response.Winners[0].XP != 45 || response.Modified != monday.Unix() {
				t.Errorf("sealed response %s: %v", raw, err)
			}
		})
	}
	reads.Wait()
	if _, err := env.db.SQL.ExecContext(ctx, insert, monday.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if got := readWeek(t, "weekly_last", monday).Winners; len(got) != 1 || got[0].XP != 45 {
		t.Fatalf("closed board changed: %+v", got)
	}
	var snapshots int
	if err := env.db.SQL.QueryRow(`SELECT COUNT(*) FROM fish_leaderboard_closed_week`).Scan(&snapshots); err != nil || snapshots != 1 {
		t.Fatalf("snapshot count=%d err=%v", snapshots, err)
	}

	for _, tc := range []struct{ year, want int }{{2024, 0}, {2025, 2000}, {2026, 0}, {2027, 0}} {
		year := time.Date(tc.year, 1, 1, 0, 0, 0, 0, time.UTC)
		request := leaderboardRequest("absolute", 0, "DEF", proto.DateTime(proto.UnixToFiletime(year.Unix())))
		raw, err := fishLeaderboardJSON(ctx, env.db, 25, request, monday)
		var response leaderboardFishResponse
		if err != nil || json.Unmarshal(raw, &response) != nil || response.Records == nil {
			t.Fatalf("archive %d: %s, %v", tc.year, raw, err)
		}
		if tc.want == 0 {
			if len(response.Records) != 0 {
				t.Fatalf("archive %d: %s", tc.year, raw)
			}
		} else if len(response.Records) != 1 || len(response.Records[0].Records) != 1 || response.Records[0].Records[0].Weight != int64(tc.want) {
			t.Fatalf("archive %d: %s", tc.year, raw)
		}
	}
}

func TestFishLeaderboardWireHandlers(t *testing.T) {
	srv, db := newReceiptTestServer(t, filepath.Join(t.TempDir(), "board-wire.db"))
	t.Cleanup(func() { _ = db.Close() })
	sess := newReceiptTestSession(t, srv, 1, "1|2|1000001|leaderboard")
	var absoluteRequest []byte
	for _, sub := range []uint8{21, 23, 25} {
		id := "absolute"
		if sub == 23 {
			id = "weekly"
		}
		request := leaderboardRequest(id, 4, "DEF", proto.DateTime(proto.UnixToFiletime(946684800)))
		wire, err := proto.EncodeValue(request, wiregen.Table())
		if err != nil {
			t.Fatal(err)
		}
		sess.send(24, sub, uint32(sub), wire, 0)
		response := waitReceiptResponse(t, sess)
		value, n, err := proto.DecodeValue(response.Body, 0, wiregen.Table())
		if err != nil || response.Marker != -2 || value.Kind != proto.KindBytes || n != len(response.Body) {
			t.Fatalf("24/%d response marker=%d value=%+v: %v", sub, response.Marker, value, err)
		}
		data := mustHex(t, value.Hex)
		var decoded map[string]json.RawMessage
		if json.Unmarshal(data, &decoded) != nil || string(decoded["records"]) == "null" || decoded["records"] == nil {
			t.Fatalf("24/%d invalid JSON: %s", sub, data)
		}
		if string(decoded["region"]) != `"CN"` {
			t.Fatalf("24/%d region mapping: %s", sub, data)
		}
		if sub == 21 {
			absoluteRequest = wire
		}
	}
	if _, err := db.SQL.Exec(`INSERT INTO catch_log(ts,fish_key,weight_g,source,uid,board_region) VALUES(?,'roach',1420,'catch',100,'ID')`,
		time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	// 复用同一个 call ID 也查询当前榜位。大型响应不能积累到请求回执库。
	sess.send(24, 21, 21, absoluteRequest, 0)
	response := waitReceiptResponse(t, sess)
	value, _, err := proto.DecodeValue(response.Body, 0, wiregen.Table())
	var refreshed leaderboardFishResponse
	if err != nil || json.Unmarshal(mustHex(t, value.Hex), &refreshed) != nil || len(refreshed.Records) != 1 ||
		len(refreshed.Records[0].Records) != 1 || refreshed.Records[0].Records[0].Weight != 1420 {
		t.Fatalf("repeated call didn't refresh the board: %+v, %v", refreshed, err)
	}
	var receipts int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM request_receipts`).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("leaderboard receipts=%d, err=%v", receipts, err)
	}
	for _, sub := range []uint8{21, 23, 25} {
		id := "absolute"
		if sub == 23 {
			id = "weekly_last"
		}
		wire, err := proto.EncodeValue(leaderboardRequest(id, 12, "DEF"), wiregen.Table())
		if err != nil {
			t.Fatal(err)
		}
		sess.send(24, sub, uint32(sub)+30, wire, 0)
		response := waitReceiptResponse(t, sess)
		value, _, err := proto.DecodeValue(response.Body, 0, wiregen.Table())
		var foreign map[string]json.RawMessage
		if err != nil || json.Unmarshal(mustHex(t, value.Hex), &foreign) != nil || string(foreign["region"]) != `"CN"` || string(foreign["records"]) != `[]` {
			t.Fatalf("24/%d foreign selection: %v, %v", sub, foreign, err)
		}
	}
	var snapshots int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM fish_leaderboard_closed_week`).Scan(&snapshots); err != nil || snapshots != 0 {
		t.Fatalf("foreign request wrote a week snapshot: %d, %v", snapshots, err)
	}
}

func TestFishLeaderboardUsesSettledCatchSnapshot(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = int64(1000001)
	rod, err := srv.CreateItem(ctx, uid, "tele_10180_4", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	tackle := srv.captureLeaderboardTackle(ctx, uid, rod.GUID)
	if tackle == nil || tackle.RodType != rodTypeTelescope {
		t.Fatalf("real rod snapshot = %+v", tackle)
	}
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 1, WeightG: 500, LengthM: .28,
		LocLevel: "level_001_lake", GearGUID: rod.GUID, LeaderboardTackle: tackle}
	// 重启恢复后按本尾鱼的快照累计。回执重放仍然只保留同一尾鱼。
	fish = rolledFishFromStore(rolledFishToStore(fish))
	first, err := srv.settleCatchOnce(ctx, uid, fish, 1)
	if err != nil || first == nil || first.replayed {
		t.Fatalf("settlement: %+v %v", first, err)
	}
	replay, err := srv.settleCatchOnce(ctx, uid, fish, 1)
	if err != nil || replay == nil || !replay.replayed {
		t.Fatalf("settlement replay: %+v %v", replay, err)
	}
	if err := db.KeepFishingCatch(ctx, &store.KeepnetEntry{UID: uid, EchoGUID: fish.FishGUID, Species: fish.Species,
		WeightG: fish.WeightG, LengthM: fish.LengthM, KeepLevel: fish.LocLevel}, first.baseXP, first.silver); err != nil {
		t.Fatal(err)
	}
	var storedRod, count int
	var region string
	var caughtAt float64
	if err := db.SQL.QueryRow(`SELECT board_rod_type,board_region,ts,COUNT(*) FROM catch_log WHERE catch_guid=?`, fish.FishGUID).
		Scan(&storedRod, &region, &caughtAt, &count); err != nil || count != 1 || storedRod != int(rodTypeTelescope) || region != "CN" {
		t.Fatalf("stored rod=%d region=%q rows=%d err=%v", storedRod, region, count, err)
	}
	board := store.LeaderboardKey{Scope: "weekly", Period: leaderboardWeekStart(time.Unix(int64(caughtAt), 0)).Unix(), Kind: "TL", Region: "CN"}
	rows, err := db.LeaderboardCatches(ctx, board)
	if err != nil || len(rows) != 1 || rows[0].WeightG != 500 || rows[0].UID != uid {
		t.Fatalf("settled rank rows=%+v err=%v", rows, err)
	}
}

func TestFishLeaderboardTackleFromEquippedDefinitions(t *testing.T) {
	srv, _ := newRigTestServer(t)
	sess := newProbeSess(srv)
	for _, tc := range []struct {
		rod, reel, power string
		rodType, size    int64
	}{
		{"cast_10055_CSM68UL", "", "UL", rodTypeCasting, 0},
		{"cast_10055_CSF60L", "", "L", rodTypeCasting, 0},
		{"picker_10052_P300-MH", "spin_5003", "MH", rodTypePicker, 3},
		{"feeder_10048_FD390", "spin_5020", "", rodTypeFeeder, 4},
		{"pilkr_10208_f88", "", "", rodTypePilker, 0},
		{"boatr_10213_012", "", "", rodTypeMarine, 0},
	} {
		rod, err := srv.CreateItem(t.Context(), sess.Userid, tc.rod, "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		if tc.reel != "" {
			reel, err := srv.CreateItem(t.Context(), sess.Userid, tc.reel, "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			mountGearForTest(t, srv, sess, rod.GUID, reel.GUID)
		}
		got := srv.captureLeaderboardTackle(t.Context(), sess.Userid, rod.GUID)
		want := store.LeaderboardTackle{RodType: tc.rodType, RodPower: tc.power, ReelSize: tc.size}
		if got == nil || *got != want {
			t.Errorf("%s with %s: got %+v want %+v", tc.rod, tc.reel, got, want)
		}
	}
}
