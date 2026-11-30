package gameserver

import (
	"strings"
	"testing"
	"time"

	"rf4server/internal/proto"
)

// registerProbeSession 把探针会话登记进 srv.sessions，模拟第二名在线玩家。
func registerProbeSession(srv *Server, sess *Session, sid uint64) {
	sess.ID = sid
	srv.mu.Lock()
	srv.sessions[sid] = sess
	srv.mu.Unlock()
}

// fish_tv_broadcast=1 时，奖杯/蓝冠上鱼除本人模板播报外，其他在线玩家
// 收到一条含玩家名的公屏文本播报。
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

	// 其他在线玩家收到公屏文本播报，含档位、鱼种与重量。
	env2 := awaitPushEnvelope(t, gc2)
	if env2.Main != 24 || env2.Sub != 27 {
		t.Fatalf("全服播报应走 24/27，实得 %d/%d", env2.Main, env2.Sub)
	}
	dec2, _, err := proto.DecodeValue(env2.Body, 0, srv.Table())
	if err != nil {
		t.Fatalf("全服推送 body 不可解码: %v", err)
	}
	if got := dec2.Items[0].Field(0).Num; got == nil || *got != 0 {
		t.Fatalf("全服播报应走纯文本 kind=0，实得 %v", got)
	}
	mf1 := dec2.Items[0].Field(1)
	txt := mf1.StrOr()
	if !strings.Contains(txt, "恭喜") || !strings.Contains(txt, "钓获奖杯") || !strings.Contains(txt, "4.10kg") {
		t.Fatalf("全服播报文本不符: %q", txt)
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

	// 打开开关：达标鱼不广播。
	srv.tunMu.Lock()
	srv.tunCache = map[string]float64{"fish_tv_broadcast": 1}
	srv.tunAt = time.Now()
	srv.tunMu.Unlock()
	srv.notifyFishLanded(fisher, &RolledFish{Species: "g_tench", Grade: 2, WeightG: 800}, false)
	assertNoPush(t, gc2, 300*time.Millisecond, "达标鱼不应触发全服播报")
}
