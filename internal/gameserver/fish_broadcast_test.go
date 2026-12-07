package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/tunnel"
)

// registerProbeSession 把探针会话登记进 srv.sessions，模拟第二名在线玩家。
func registerProbeSession(srv *Server, sess *Session, sid uint64) {
	sess.ID = sid
	srv.mu.Lock()
	srv.sessions[sid] = sess
	srv.mu.Unlock()
}

func TestAdminBroadcastUsesOfficialSystemSender(t *testing.T) {
	srv, _ := newRigTestServer(t)
	first, firstConn := newTunnelProbe(t, srv)
	second, secondConn := newTunnelProbe(t, srv)
	first.Userid, second.Userid = 101, 202
	registerProbeSession(srv, first, 77)
	registerProbeSession(srv, second, 78)
	srv.setLevel(first.Userid, "level_001_lake")
	srv.setLevel(second.Userid, "level_012_north_sea")

	const notice = "【维护公告】预计 1 分钟后重启。"
	srv.execAdminCmd(&AdminCommand{Op: "broadcast", Text: notice, NoticeID: "test-notice"})

	for _, conn := range []*tunnel.Conn{firstConn, secondConn} {
		env := awaitPushEnvelope(t, conn)
		if env.Main != 24 || env.Sub != 27 {
			t.Fatalf("notice push = %d/%d, want 24/27", env.Main, env.Sub)
		}
		reply, _, err := proto.DecodeValue(env.Body, 0, srv.Table())
		if err != nil {
			t.Fatal(err)
		}
		message := reply.ArgItem(0)
		kind, body, sender := message.Field(0), message.Field(1), message.Field(2)
		if kind.U32() != 100 || body.StrOr() != notice || sender.Num == nil || sender.U32() != 0 {
			t.Fatalf("notice kind=%d, text=%q, sender=%v", kind.U32(), body.StrOr(), sender.Num)
		}
		if place := reply.ArgItem(1); place.Str == nil || *place.Str != "" {
			t.Fatalf("notice should be accepted on every map, got %v", place)
		}
	}
	confirmed, _, err := srv.DB.KVGet(t.Context(), "system-notice:test-notice")
	if err != nil || confirmed != "2" {
		t.Fatalf("notice confirmation = %q, err=%v, want 2 recipients", confirmed, err)
	}
}

// fish_tv_broadcast=1 时，奖杯/蓝冠上鱼除本人模板播报外，其他在线玩家
// 收到同一条官方钓获模板，且 401.f2 是上鱼人的 UID。
func TestFishLandedBroadcastToAllSessions(t *testing.T) {
	srv, _ := newRigTestServer(t)
	fisher, gc1 := newTunnelProbe(t, srv)
	other, gc2 := newTunnelProbe(t, srv)
	registerProbeSession(srv, other, 78)

	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{"fish_tv_broadcast": 1}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()

	srv.notifyFishLanded(fisher, &RolledFish{Species: "g_tench", Grade: 3, WeightG: 4100}, false)

	// 本人仍是模板播报（kind=26）。
	env := awaitPushEnvelope(t, gc1)
	if env.Main != 24 || env.Sub != 27 {
		t.Fatalf("本人播报应走 24/27，实得 %d/%d", env.Main, env.Sub)
	}
	dec, _, err := proto.DecodeValue(env.Body, 0, srv.Table())
	if err != nil {
		t.Fatalf("本人推送 body 不可解码: %v", err)
	}
	if got := dec.Items[0].Field(0).Num; got == nil || *got != 26 {
		t.Fatalf("本人奖杯播报应走模板 kind=26，实得 %v", got)
	}

	// 其他在线玩家收到奖杯模板，发送者必须是上鱼人。
	env2 := awaitPushEnvelope(t, gc2)
	if env2.Main != 24 || env2.Sub != 27 {
		t.Fatalf("全服播报应走 24/27，实得 %d/%d", env2.Main, env2.Sub)
	}
	dec2, _, err := proto.DecodeValue(env2.Body, 0, srv.Table())
	if err != nil {
		t.Fatalf("全服推送 body 不可解码: %v", err)
	}
	if got := dec2.Items[0].Field(0).Num; got == nil || *got != 26 {
		t.Fatalf("全服奖杯播报应走模板 kind=26，实得 %v", got)
	}
	if got := dec2.Items[0].Field(2).Num; got == nil || *got != uint64(fisher.Userid) {
		t.Fatalf("全服播报发送者应为上鱼人 uid=%d，实得 %v", fisher.Userid, got)
	}
	if dec2.Items[0].Field(4).Val == nil {
		t.Fatal("奖杯全服播报必须带鱼名/重量模板参数")
	}
}

func TestFishLandedBroadcastBlueCrownUsesKind25(t *testing.T) {
	srv, _ := newRigTestServer(t)
	fisher, gc1 := newTunnelProbe(t, srv)
	other, gc2 := newTunnelProbe(t, srv)
	registerProbeSession(srv, other, 79)

	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{"fish_tv_broadcast": 1}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()

	srv.notifyFishLanded(fisher, &RolledFish{Species: "g_tench", Grade: 4, WeightG: 6300}, false)
	awaitPushEnvelope(t, gc1) // 本人先收到自己的模板播报

	env := awaitPushEnvelope(t, gc2)
	dec, _, err := proto.DecodeValue(env.Body, 0, srv.Table())
	if err != nil {
		t.Fatalf("全服蓝冠推送不可解码: %v", err)
	}
	if got := dec.Items[0].Field(0).Num; got == nil || *got != 25 {
		t.Fatalf("蓝冠全服播报应走模板 kind=25，实得 %v", got)
	}
	if got := dec.Items[0].Field(2).Num; got == nil || *got != uint64(fisher.Userid) {
		t.Fatalf("蓝冠全服播报发送者应为上鱼人 uid=%d，实得 %v", fisher.Userid, got)
	}
}

func TestFishLandedBroadcastQualifiedGrade(t *testing.T) {
	srv, _ := newRigTestServer(t)
	fisher, gc1 := newTunnelProbe(t, srv)
	other, gc2 := newTunnelProbe(t, srv)
	registerProbeSession(srv, other, 80)

	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{
		"fish_tv_broadcast": 1,
	}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()

	srv.notifyFishLanded(fisher, &RolledFish{Species: "g_tench", Grade: 2, WeightG: 5000}, false)
	awaitPushEnvelope(t, gc1) // 本人仍先收到自己的普通钓获模板

	env := awaitPushEnvelope(t, gc2)
	dec, _, err := proto.DecodeValue(env.Body, 0, srv.Table())
	if err != nil {
		t.Fatalf("电视鱼推送不可解码: %v", err)
	}
	if got := dec.Items[0].Field(0).Num; got == nil || *got != 3 {
		t.Fatalf("重量阈值普通鱼应走 kind=3，实得 %v", got)
	}
	if got := dec.Items[0].Field(2).Num; got == nil || *got != uint64(fisher.Userid) {
		t.Fatalf("电视鱼发送者应为上鱼人 uid=%d，实得 %v", fisher.Userid, got)
	}
	if dec.Items[0].Field(4).Val == nil {
		t.Fatal("电视鱼播报必须带鱼名/重量模板参数")
	}
}

// 开关关闭（默认）时其他玩家收不到播报；达标鱼（grade 2）开了开关也不广播。
func TestFishLandedBroadcastOffOrLowGradeSilent(t *testing.T) {
	srv, _ := newRigTestServer(t)
	fisher, _ := newTunnelProbe(t, srv)
	other, gc2 := newTunnelProbe(t, srv)
	registerProbeSession(srv, other, 78)

	// 默认关：奖杯也不广播。
	srv.notifyFishLanded(fisher, &RolledFish{Species: "g_tench", Grade: 3, WeightG: 4100}, false)
	assertNoPush(t, gc2, 300*time.Millisecond, "播报开关关闭时其他玩家不应收到推送")

	// 打开开关：未达标鱼不广播。
	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{"fish_tv_broadcast": 1}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()
	srv.notifyFishLanded(fisher, &RolledFish{Species: "g_tench", Grade: 1, WeightG: 800}, false)
	assertNoPush(t, gc2, 300*time.Millisecond, "未达标鱼不应触发全服播报")
}
