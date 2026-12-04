package gameserver

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/tunnel"
	"rf4server/internal/wiregen"
)

func testCompetitionRoom(name string, format, rule, fee uint32, locked bool) *proto.Value {
	return wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		2: proto.StrVal(name), 5: proto.U32(format), 6: proto.U32(3), 7: proto.U32(4),
		8: proto.StrVal("level_001_lake"), 9: proto.U32(boolU32(locked)), 10: proto.U64(uint64(fee)),
		13: proto.U32(1), 14: proto.U32(80), 21: proto.U32(rule), 22: proto.ArrayOf(nil),
	})
}

func competitionTestPlayers(t *testing.T, env *dlineTestEnv, players ...int64) {
	t.Helper()
	for _, id := range players {
		if _, err := env.db.EnsureProfile(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		if _, err := env.db.SQL.ExecContext(t.Context(), `UPDATE profile SET level=12,silver=10000,gold=20000 WHERE uid=?`, id); err != nil {
			t.Fatal(err)
		}
	}
}

func competitionReject(t *testing.T, env *dlineTestEnv, sub uint8, tree *proto.Value) {
	t.Helper()
	result := env.srv.dispatch.executeRequest(env.ctx(6, sub, tree), true)
	if !result.hasResponse || !result.nativeFailure {
		t.Fatalf("6/%d 没有返回比赛拒绝: %+v", sub, result)
	}
}

func competitionTestRoomID(t *testing.T, env *dlineTestEnv, v *proto.Value, password *proto.Value) string {
	t.Helper()
	room := env.invoke(t, 6, 4, proto.Args524(v, password))
	if room.TypeID != 1 || room.Fields[1].U32() != uint32(env.sess.Userid) ||
		room.Fields[6].U32() != 3 || room.Fields[23].Val.ArgCodeStr() != "5" {
		t.Fatalf("客户端比赛房间字段错误: %+v", room)
	}
	return room.Fields[0].StrOr()
}

func TestCompetitionTicketsLobbyAndCancellation(t *testing.T) {
	env := newDLineTestEnv(t, 101)
	competitionTestPlayers(t, env, 101, 102, 103, 104, 105)
	ctx := t.Context()
	if _, err := env.db.SQL.ExecContext(ctx, `UPDATE profile SET membership=1,membership_exp=? WHERE uid=101`,
		time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.SQL.ExecContext(ctx, `UPDATE profile SET level=9 WHERE uid=105`); err != nil {
		t.Fatal(err)
	}
	room := testCompetitionRoom("码头杯", 2, 2, 2000, true)
	room.Fields[7].Num = ptrU64(2)
	id := competitionTestRoomID(t, env, room, proto.StrVal("pond-pass"))
	join := func(pass string) *proto.Value { return proto.Args524(proto.StrVal(id), proto.StrVal(pass)) }
	filter := wiregen.MustMakeObj("gdgdhaegibm", map[int]*proto.Value{
		0: proto.StrVal("码头"), 1: proto.StrVal("level_001_lake"), 4: proto.U32Arr([]uint32{2}),
		6: proto.U32Arr([]uint32{3}), 7: proto.U32Arr([]uint32{1}), 8: proto.StrVal("CN"),
	})
	list := env.invoke(t, 6, 1, proto.Args524(filter))
	if len(list.Items) != 1 || list.Items[0].Fields[0].StrOr() != id || list.Items[0].Fields[26].StrOr() != "CN" {
		t.Fatal("比赛大厅筛选错误")
	}
	env.sess.Userid = 105
	competitionReject(t, env, 7, join("pond-pass"))
	env.sess.Userid = 102
	competitionReject(t, env, 7, join("wrong"))
	j := env.invoke(t, 6, 7, join("pond-pass"))
	if j.Fields[23].Val.Items[1].Fields[1].U32() != 2 {
		t.Fatal("没有分配第二支队")
	}
	env.invoke(t, 6, 7, join("pond-pass"))
	own := env.invoke(t, 3, 1, proto.Args524())
	if own.Fields[7].U64() != 8000 || own.Fields[19].U64() != 3000 {
		t.Fatal("参赛费重复扣付或剩余额度错误")
	}
	competitionReject(t, env, 4, proto.Args524(testCompetitionRoom("第二场", 1, 2, 0, false), proto.Null()))
	env.sess.Userid = 103
	competitionReject(t, env, 7, join("pond-pass"))
	env.sess.Userid = 102
	env.invoke(t, 6, 10, proto.Args524(proto.Bool(true)))
	env.sess.Userid = 101
	next := testCompetitionRoom("码头杯更新", 2, 2, 2000, true)
	next.Fields[0].Str = proto.S(id)
	next.Fields[7].Num = ptrU64(2)
	env.invoke(t, 6, 5, proto.Args524(next))
	competitionReject(t, env, 12, proto.Args524())
	env.invoke(t, 6, 6, proto.Args524(proto.U32(102)))
	guest, err := env.db.EnsureProfile(ctx, 102)
	if err != nil || guest.Silver != 10000 {
		t.Fatalf("踢人退款失败: %+v / %v", guest, err)
	}
	env.sess.Userid = 102
	env.invoke(t, 6, 7, join("pond-pass"))
	env.sess.Userid = 101
	env.invoke(t, 6, 8, proto.Args524())
	c, err := env.db.GetCompetition(ctx, id)
	if err != nil || c.State != store.CompetitionAborted {
		t.Fatalf("房主取消状态 %v / %v", c, err)
	}
	for _, uid := range []int64{101, 102} {
		p, err := env.db.EnsureProfile(ctx, uid)
		if err != nil || p.Silver != 10000 {
			t.Fatalf("取消未退款: %+v / %v", p, err)
		}
	}
	if len(env.invoke(t, 6, 1, proto.Args524()).Items) != 0 {
		t.Fatal("已取消比赛仍在大厅")
	}
}

func TestCompetitionSettlementFreezesCutoffAndPaysTies(t *testing.T) {
	env := newDLineTestEnv(t, 111)
	competitionTestPlayers(t, env, 111, 112, 113)
	ctx := t.Context()
	v := testCompetitionRoom("关门杯", 1, 2, 2000, false)
	v.Fields[15].Num = ptrU64(1)
	v.Fields[16].Num = ptrU64(1)
	v.Fields[17].Num = ptrU64(1)
	v.Fields[18].Num = ptrU64(4)
	v.Fields[19].Num = ptrU64(1)
	v.Fields[20].Num = ptrU64(3)
	v.Fields[29].Num = ptrU64(1)
	v.Fields[30].Num = ptrU64(1)
	v.Fields[22].Val = proto.ArrayOf([]string{"7065726368"})
	id := competitionTestRoomID(t, env, v, proto.Null())
	for _, u := range []int64{112, 113} {
		env.sess.Userid = u
		env.invoke(t, 6, 7, proto.Args524(proto.StrVal(id), proto.Null()))
		env.invoke(t, 6, 10, proto.Args524(proto.Bool(true)))
	}
	env.sess.Userid = 111
	env.invoke(t, 6, 12, proto.Args524())
	competitionReject(t, env, 8, proto.Args524())
	start := competitionNow() - 5600
	end := start + 5400
	if _, err := env.db.SQL.ExecContext(ctx, `UPDATE competition SET started_ts=? WHERE id=?`, start, id); err != nil {
		t.Fatal(err)
	}
	catch := func(id int, uid int64, ts float64, water, key string, weight, rig int64, power string, excluded bool) {
		t.Helper()
		_, err := env.db.SQL.ExecContext(ctx, `INSERT INTO catch_log(uid,ts,loc,loc_level,fish_key,weight_g,grade,source,catch_guid,tackle_cat,competition_rig_type,board_rod_type,board_rod_power,board_excluded)
			VALUES(?,?,?,?,?,?,3,'catch',?,1,?,3,?,?)`, uid, ts, water, water, key, weight, fmt.Sprintf("%032x", id), rig, power, excluded)
		if err != nil {
			t.Fatal(err)
		}
	}
	catch(1, 111, start, "level_001_lake", "perch", 600, 4, "UL", false)
	catch(2, 112, end-1, "level_001_lake", "perch", 600, 4, "UL", false)
	catch(3, 113, end, "level_001_lake", "perch", 4500, 4, "UL", false)
	catch(4, 113, start-1, "level_001_lake", "perch", 4500, 4, "UL", false)
	catch(5, 113, start+1, "level_012_north_sea", "perch", 4500, 4, "UL", false)
	catch(6, 113, start+1, "level_001_lake", "perch", 4500, 5, "UL", false)
	catch(7, 113, start+1, "level_001_lake", "perch", 4500, 4, "H", false)
	catch(8, 113, start+1, "level_001_lake", "perch", 4500, 4, "UL", true)
	catch(9, 113, start+1, "level_001_lake", "roach", 4500, 4, "UL", false)
	if _, err := env.db.SQL.ExecContext(ctx, `CREATE TRIGGER reject_competition_prize BEFORE INSERT ON txn
		WHEN new.kind='competition_prize' BEGIN SELECT RAISE(ABORT,'wallet fault'); END`); err != nil {
		t.Fatal(err)
	}
	if changed, err := env.srv.finishCompetition(ctx, id, end+200); changed || err == nil {
		t.Fatalf("结算失败未回滚: %t / %v", changed, err)
	}
	c, _ := env.db.GetCompetition(ctx, id)
	if c.State != store.CompetitionRunning {
		t.Fatal("失败结算更新了比赛状态")
	}
	if _, err := env.db.SQL.ExecContext(ctx, `DROP TRIGGER reject_competition_prize`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		changed, err := env.srv.finishCompetition(ctx, id, end+200)
		if err != nil || changed != (i == 0) {
			t.Fatalf("结算次数 %d: %t / %v", i, changed, err)
		}
	}
	first := env.invoke(t, 6, 3, proto.Args524())
	rows := first.Fields[0].Val
	if rows.ArgCodeStr() != "8" || len(rows.Items) != 3 ||
		rows.Items[0].Fields[0].U32() != 1 || rows.Items[1].Fields[0].U32() != 1 || rows.Items[2].Fields[0].U32() != 0 ||
		rows.Items[0].Fields[2].U64() != 2550 || rows.Items[1].Fields[2].U64() != 2550 {
		t.Fatalf("并列成绩或奖池错误: %+v", rows)
	}
	c, err := env.db.GetCompetition(ctx, id)
	if err != nil || c.State != store.CompetitionFinished || c.FinishedTS != end {
		t.Fatalf("截止时间漂移: %+v / %v", c, err)
	}
	if _, err := env.db.SQL.ExecContext(ctx, `DELETE FROM catch_log WHERE uid IN (111,112)`); err != nil {
		t.Fatal(err)
	}
	later := env.invoke(t, 6, 3, proto.Args524())
	if later.Fields[0].Val.Items[0].Fields[4].Val.Fields[1].U32() != 600 {
		t.Fatal("封存成绩被后续渔获操作改变")
	}
	env.invoke(t, 6, 8, proto.Args524())
	if got := env.invoke(t, 6, 2, proto.Args524()); got.Kind != proto.KindNull {
		t.Fatal("确认结束后没有退出比赛")
	}
	p, err := env.db.EnsureProfile(ctx, 111)
	if err != nil || p.Silver != 10550 {
		t.Fatalf("最终奖款错误: %+v / %v", p, err)
	}
}

func TestCompetitionScoresAndTeamStandings(t *testing.T) {
	c := &store.Competition{ID: "calc", Members: []store.CompetitionMember{{UID: 1, Team: 1}, {UID: 2, Team: 1}, {UID: 3, Team: 2}}}
	fish := []store.CompetitionCatch{
		{UID: 1, Species: "perch", WeightG: 500}, {UID: 1, Species: "perch", WeightG: 450},
		{UID: 2, Species: "roach", WeightG: 300}, {UID: 3, Species: "roach", WeightG: 800}, {UID: 3, Species: "perch", WeightG: 400},
	}
	tests := []struct{ condition, a, b int64 }{{1, 950, 800}, {2, 500, 800}, {3, 1375, 1800}, {4, 2, 1}, {5, 3, 2},
		{6, 2, 2}, {7, 950, 800}, {8, 1250, 1200}, {9, 1375, 1800}, {10, 450, 400}, {11, 300, 400}}
	for _, tt := range tests {
		storeCompetitionRules(c, store.CompetitionRules{Version: 1, Format: 2, WinCond: tt.condition})
		out := calculateCompetitionResults(c, fish)
		if out.Teams[0].Score != tt.a || out.Teams[1].Score != tt.b {
			t.Fatalf("赛制 %d 队伍成绩 %d / %d，期望 %d / %d", tt.condition, out.Teams[0].Score, out.Teams[1].Score, tt.a, tt.b)
		}
	}
}

func TestCompetitionTunnelLifecycle(t *testing.T) {
	env := newDLineTestEnv(t, 201)
	competitionTestPlayers(t, env, 201, 202)
	link, peer := cleanupTestTunnel(t, "isolated-competition")
	go env.srv.handleTunnel(link)
	type packet struct {
		sid uint64
		env *proto.Envelope
	}
	incoming := make(chan packet, 32)
	go func() {
		defer close(incoming)
		for {
			kind, sid, raw, err := peer.ReadRecord()
			if err != nil {
				return
			}
			if msg, ok := proto.ParseEnvelope(raw); ok && kind == tunnel.TypeData {
				select {
				case incoming <- packet{sid, msg}:
				case <-t.Context().Done():
					return
				}
			}
		}
	}()
	next := func(want func(packet) bool) packet {
		t.Helper()
		wait := time.NewTimer(5 * time.Second)
		defer wait.Stop()
		for {
			select {
			case p, ok := <-incoming:
				if !ok {
					t.Fatal("测试隧道已关闭")
				}
				if want(p) {
					return p
				}
			case <-wait.C:
				t.Fatal("未收到比赛隧道应答")
			}
		}
	}
	for i, u := range []int64{201, 202} {
		open, _ := json.Marshal(tunnel.OpenPayload{Token: fmt.Sprintf("local|test|%d|competition", u), Userid: u, Reconnect: true})
		if err := peer.WriteRecord(tunnel.TypeOpen, uint64(i+1), open); err != nil {
			t.Fatal(err)
		}
	}
	request := func(sid uint64, call uint32, sub uint8, body *proto.Value) *proto.Value {
		t.Helper()
		raw, err := proto.EncodeValue(body, wiregen.Table())
		if err != nil {
			t.Fatal(err)
		}
		if err := peer.WriteRecord(tunnel.TypeData, sid, proto.BuildRequestEnvelope(call, 6, sub, append(raw, 0))); err != nil {
			t.Fatal(err)
		}
		p := next(func(p packet) bool { return p.sid == sid && p.env.Marker < -1 && p.env.CallID == call })
		if p.env.Marker != -2 {
			t.Fatalf("比赛请求 6/%d 失败: %x", sub, p.env.Body)
		}
		v, n, err := proto.DecodeValue(p.env.Body, 0, wiregen.Table())
		if err != nil || n != len(p.env.Body) {
			t.Fatalf("比赛响应无效: %d / %v", n, err)
		}
		return v
	}
	created := request(1, 1001, 4, proto.Args524(testCompetitionRoom("隧道回归", 1, 2, 0, false), proto.Null()))
	id := created.Fields[0].StrOr()
	request(2, 1002, 7, proto.Args524(proto.StrVal(id), proto.Null()))
	push := next(func(p packet) bool { return p.sid == 1 && p.env.Marker == -1 && p.env.Main == 6 && p.env.Sub == 16 })
	members := decodeTreeValue(t, env.srv, push.env.Body).Items[0].Fields[23].Val
	if len(members.Items) != 2 {
		t.Fatalf("房主未收到完整成员更新: %+v", members)
	}
	request(2, 1003, 10, proto.Args524(proto.Bool(true)))
	request(1, 1004, 12, proto.Args524())
	raw, _ := proto.EncodeValue(proto.Args524(proto.StrVal("比赛聊天"), proto.U32(0)), wiregen.Table())
	if err := peer.WriteRecord(tunnel.TypeData, 2, proto.BuildRequestEnvelope(1005, 6, 11, append(raw, 1))); err != nil {
		t.Fatal(err)
	}
	p := next(func(p packet) bool { return p.sid == 1 && p.env.Marker == -1 && p.env.Main == 6 && p.env.Sub == 15 })
	message := decodeTreeValue(t, env.srv, p.env.Body).Items[0]
	if message.TypeID != 401 || message.Fields[1].StrOr() != "比赛聊天" || message.Fields[2].U32() != 202 {
		t.Fatal("聊天室成员、文本或发送人错误")
	}
	if _, err := env.db.SQL.ExecContext(t.Context(), `UPDATE competition SET started_ts=? WHERE id=?`, competitionNow()-5500, id); err != nil {
		t.Fatal(err)
	}
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go env.srv.RunCompetitions(runCtx)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		persisted, err := env.db.CompetitionFinal(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if persisted != "" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("选手离线后后台未封存比赛")
}
