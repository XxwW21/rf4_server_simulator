package gameserver

import (
	"slices"
	"testing"

	"rf4server/internal/proto"
)

func TestSocialPlayerSearch(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := t.Context()
	if _, err := env.db.SQL.ExecContext(ctx, `
		INSERT INTO profile(uid,name,level,role,region,banned) VALUES
			(100,'访客',1,0,'CN',0),
			(199,'老河鲈',6,0,'CN',0),
			(200,'河鲈',18,0,'RU',0),
			(201,'河鲈王',30,2,'CN',0),
			(202,'河鲈',11,0,'CN',0),
			(203,'河鲈',7,0,'CN',1),
			(208,'Reel_100%',10,0,'CN',0),
			(420,'钓友200号',9,0,'CN',0),
			(2147483647,'河鲈助手',1,0,'CN',0);
		INSERT INTO catch_log(uid,ts,loc,fish_key,weight_g,grade,source)
			VALUES(200,1700000001,'water_1','perch',1700,3,'release');
		WITH RECURSIVE sequence(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM sequence WHERE n<55)
		INSERT INTO profile(uid,name) SELECT 1000+n,'测试批量昵称'||n FROM sequence;
	`); err != nil {
		t.Fatal(err)
	}
	online := newProbeSess(env.srv)
	online.Userid = 201
	online.SetState("channel", map[string]any{"name": "nav2_01"})
	registerProbeSession(env.srv, online, 11)
	t.Cleanup(func() { online.Close("search-test") })

	search := func(q string, want ...uint32) *proto.Value {
		t.Helper()
		request := env.ctx(24, 11, proto.Args524(proto.StrVal(q)))
		response := env.srv.dispatch.executeRequest(request, true)
		if !response.hasResponse || response.failed || response.nativeFailure {
			t.Fatalf("query %q: %+v", q, response)
		}
		v, n, err := proto.DecodeValue(response.body, 0, env.srv.Table())
		if err != nil || n != len(response.body) || v.Kind != proto.KindArgs || v.ArgCodeStr() != "183" {
			t.Fatalf("query %q: %x, %v", q, response.body, err)
		}
		got := make([]uint32, 0, len(v.Items))
		for _, card := range v.Items {
			if card.TypeID != 2002 || card.Fields[7].U32() != 4 {
				t.Fatalf("query %q: invalid player card %+v", q, card)
			}
			got = append(got, card.Fields[0].U32())
		}
		if !slices.Equal(got, want) {
			t.Fatalf("query %q: got %v, want %v", q, got, want)
		}
		return v
	}
	cards := search(" 河鲈 ", 200, 202, 201, 199).Items
	if card := cards[0]; card.Fields[1].StrOr() != "河鲈" || card.Fields[4].U32() != 18 ||
		card.Fields[5].U32() != 1 || card.Fields[6].U32() != 0 {
		t.Fatalf("offline card: %+v", card)
	}
	if card := cards[2]; card.Fields[3].U32() != 2 || card.Fields[4].U32() != 30 || card.Fields[6].U32() != 1 {
		t.Fatalf("other-channel online card: %+v", card)
	}
	search("200", 200, 420)
	search("rEEl_100%", 208)
	search("_", 208)
	search("%", 208)
	search("没有这个人")
	search("  ")
	search("2147483647")
	var limit []uint32
	for n := range 50 {
		limit = append(limit, uint32(1001+n))
	}
	search("测试批量", limit...)

	foundUID := cards[0].Fields[0].U32()
	profile := decodeWrappedBytes(t, env.invoke(t, 24, 18, proto.Args524(proto.U32(foundUID))))
	if profile.TypeID != 2003 || profile.Fields[0].U32() != foundUID || profile.Fields[2].Val.Fields[0].U32() != 1 {
		t.Fatalf("search result has no matching public profile: %+v", profile)
	}
	if reason := env.srv.dispatch.checkRegisteredResponse(24, 11, emptyArgsBody(), env.srv.Table()); reason == "" {
		t.Fatal("24/11 must reject the fallback Object[] array")
	}
}
