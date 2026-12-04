package gameserver

import (
	"reflect"
	"testing"

	"rf4server/internal/proto"
)

func TestPublicProfileRecordCardsMatchOwner(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	for _, uid := range []int64{100, 200, 300} {
		if _, err := env.db.EnsureProfile(t.Context(), uid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.db.SQL.Exec(`
		INSERT INTO catch_log(uid,ts,loc,fish_key,weight_g,grade,source,bait,xp,silver,tackle_cat) VALUES
			(100,1700000001,'viewer','perch',80000,4,'keep','worm',90000,90000,1),
			(200,1700000001,'sea','coalfish',8000,2,'release','pilker',800,900,11),
			(200,1700000002,'float','perch',900,1,'keep','worm',150,100,1),
			(200,1700000003,'lure','perch',1500,3,'keep','spinner_test',3200,2000,0),
			(200,1700000004,'bottom','perch',3000,4,'keep','corn',2200,5200,3),
			(200,1700000005,'other','perch',300,1,'keep','spinner_test',500,300,0);`); err != nil {
		t.Fatal(err)
	}
	check := func(target uint32, fields map[int]uint32) {
		t.Helper()
		env.sess.Userid = 100
		public := decodeWrappedBytes(t, env.invoke(t, 24, 18, proto.Args524(proto.U32(target)))).Fields[2].Val
		env.sess.Userid = int64(target)
		self := env.invoke(t, 3, 2, proto.Args524())
		for f, weight := range fields {
			pub, own := public.Fields[f].Val, self.Fields[f].Val
			if !reflect.DeepEqual(pub, own) {
				t.Fatalf("321.f%d 展示纪录不一致: public=%+v self=%+v", f, pub, own)
			}
			if weight == 0 && pub.Kind != proto.KindNull {
				t.Fatalf("321.f%d 缺数据时应为空，实际 %+v", f, pub)
			}
			if weight > 0 && (pub.TypeID != 320 || pub.Fields[2].U32() != weight) {
				t.Fatalf("321.f%d 错误: want weight=%d got %+v", f, weight, pub)
			}
		}
		for _, f := range []int{11, 13} {
			if public.Fields[f].U64() != self.Fields[f].U64() {
				t.Fatalf("321.f%d 数值不一致", f)
			}
		}
		if target == 200 && (public.Fields[11].U64() != 5200 || public.Fields[13].U64() != 3200) {
			t.Fatalf("最高售价与最高经验错误: %d / %d", public.Fields[11].U64(), public.Fields[13].U64())
		}
	}
	check(200, map[int]uint32{7: 8000, 8: 8000, 9: 0, 10: 3000, 12: 1500, 14: 900, 15: 1500, 16: 3000})
	check(300, map[int]uint32{7: 0, 8: 0, 9: 0, 10: 0, 12: 0, 14: 0, 15: 0, 16: 0})
}

func TestPublicProfilePagesAndVisibility(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := t.Context()
	for _, uid := range []int64{100, 200, 300} {
		if _, err := env.db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
	}
	read := func(uid uint32) *proto.Value {
		return decodeWrappedBytes(t, env.invoke(t, 24, 18, proto.Args524(proto.U32(uid))))
	}
	empty := read(300)
	if empty.TypeID != 2003 || empty.Fields[1].Val.TypeID != 322 || empty.Fields[2].Val.TypeID != 321 {
		t.Fatalf("统计对象缺失: %+v", empty)
	}
	codes := map[int]string{3: "186", 5: "185", 6: "132", 7: "207", 9: "364"}
	for field, code := range codes {
		list := empty.Fields[field].Val
		if list.Kind != proto.KindArgs || list.Code == nil || *list.Code != code || len(list.Items) != 0 {
			t.Fatalf("2003.f%d 空数组不符合 %s: %+v", field, code, list)
		}
	}
	if ach := empty.Fields[4].Val; ach.Kind != proto.KindU32Arr || len(ach.Items) != 0 {
		t.Fatalf("成就空数组: %+v", ach)
	}
	if _, err := env.db.SQL.ExecContext(ctx, `
		UPDATE profile SET email='private@example.test', silver=123456789, region='RU' WHERE uid=200;
		INSERT INTO catch_log(uid,ts,loc,fish_key,weight_g,grade,source) VALUES
			(100,1700000001,'water_1','roach',10000,4,'keep'),
			(200,1700000001,'water_1','roach',1700,3,'release'),
			(200,1700000002,'water_1','roach',2000,4,'keep'),
			(200,1700000003,'water_2','roach',800,2,'catch'),
			(200,1700000004,'water_2','perch',650,3,'catch');
		INSERT INTO player_achievements(uid,ach_id,unlocked) VALUES (100,960,1),(200,957,1),(200,959,0);
		INSERT INTO player_qualifications(uid,rule_id,completed_ts) VALUES
			(200,1001,1700000000),(200,1002,1700000001),(200,1003,1700000002),
			(200,1101,1700000010),(200,1103,1700000011),(200,1201,1700000030),
			(100,2001,1700000000),(100,2002,1700000001),(100,2003,1700000002);
		INSERT INTO player_counters(uid,key,value) VALUES (200,'escapes',7),(200,'rod_breaks',2),(200,'reel_breaks',3);
		INSERT INTO item(guid,uid,item_id,numeric_id,wire_class,type_id,container,qty,created_ts) VALUES
			('0123456789abcdef0123456789abcde1',200,'ft_big_bear_cup_medal_1',6807,'enikeammfen',2015,'house',1,1700000000),
			('0123456789abcdef0123456789abcde2',200,'ft_big_bear_cup_medal_2',6808,'enikeammfen',2015,'house',1,1700000001),
			('0123456789abcdef0123456789abcde3',100,'ft_big_bear_cup_medal_3',6809,'enikeammfen',2015,'house',1,1700000002);
	`); err != nil {
		t.Fatal(err)
	}
	hidden := mustItem(t, env.db, "0123456789abcdef0123456789abcde2")
	if err := setRewardVisibility(ctx, env.db, hidden, true); err != nil {
		t.Fatal(err)
	}
	if err := env.db.AddPublicProfilePlaytime(ctx, 200, 1000, 4600); err != nil {
		t.Fatal(err)
	}
	seedTradingCards(t, env.db)
	if _, err := env.srv.CreateItem(ctx, 200, "tcdeck_test", "backpack", 1); err != nil {
		t.Fatal(err)
	}
	p := read(200)
	if p.Fields[0].U32() != 200 || p.Fields[8].StrOr() != "" {
		t.Fatalf("目标 UID 或公开房屋字段错误: %+v", p)
	}
	main := p.Fields[1].Val
	if main.Fields[0].U32() != 1440 || main.Fields[2].U32() != 2 || main.Fields[3].U32() != 3 {
		t.Fatalf("通用统计错误: %+v", main)
	}
	stats := p.Fields[2].Val
	if stats.Fields[0].U32() != 4 || stats.Fields[1].U32() != 3 ||
		stats.Fields[3].U32() != 7 || stats.Fields[22].U32() != 1 {
		t.Fatalf("鱼统计错误: %+v", stats)
	}
	fish := stats.Fields[6].Val.Items
	if len(fish) != 2 || fish[0].Fields[2].U32() != 2000 ||
		fish[0].Fields[9].U32() != 3 || fish[0].Fields[10].U32() != 2 || fish[0].Fields[11].U32() != 1 {
		t.Fatalf("鱼种纪录错误: %+v", fish)
	}
	waters := p.Fields[6].Val.Items
	if len(waters) != 2 || waters[0].Fields[0].StrOr() != "water_1" ||
		len(waters[0].Fields[1].Val.Items) != 1 || waters[0].Fields[1].Val.Items[0].Fields[2].U32() != 2000 ||
		len(waters[1].Fields[1].Val.Items) != 1 || waters[1].Fields[1].Val.Items[0].Fields[0].StrOr() != "perch" {
		t.Fatalf("水域奖杯错误: %+v", waters)
	}
	if achievements := p.Fields[4].Val; achievements.Kind != proto.KindU32Arr ||
		len(achievements.Items) != 1 || achievements.Items[0].Num != 957 {
		t.Fatalf("成就公开状态错误: %+v", achievements)
	}
	if awards := p.Fields[5].Val.Items; len(awards) != 1 || awards[0].Fields[5].U32() != 6807 {
		t.Fatalf("公开奖赏错误: %+v", awards)
	}
	ranks := p.Fields[7].Val.Items
	if len(ranks) != 1 || ranks[0].TypeID != 5010 || ranks[0].Fields[0].U32() != 1 ||
		ranks[0].Fields[1].U32() != 1 || u64Of(ranks[0].Fields[2].Num) != 133444736020000000 {
		t.Fatalf("资格等级或时间错误: %+v", ranks)
	}
	if decks := p.Fields[9].Val.Items; len(decks) != 1 || decks[0].TypeID != 11304 ||
		*decks[0].Fields[0].Val.Code != "362" {
		t.Fatalf("公开卡册错误: %+v", decks)
	}
	card := decodeWrappedBytes(t, env.invoke(t, 24, 19, proto.Args524(proto.U32(200))))
	if card.Fields[5].U32() != 2 || card.Fields[7].U32() != 4 || card.Fields[8].U32() != 65537 {
		t.Fatalf("资料卡奖杯、区域或称号错误: %+v", card)
	}
	if err := setRewardVisibility(ctx, env.db, hidden, false); err != nil {
		t.Fatal(err)
	}
	if got := len(read(200).Fields[5].Val.Items); got != 2 {
		t.Fatalf("打开档案后奖赏可见性未更新: %d", got)
	}
}

func TestPublicProfileRejectsInvalidTargets(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	if _, err := env.db.SQL.Exec(`INSERT INTO profile(uid,banned) VALUES(200,1)`); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []uint8{18, 19} {
		for _, arg := range []*proto.Value{proto.U32(0), proto.U32(200), proto.U32(999), proto.U64(4294967496), proto.StrVal("200")} {
			c := env.ctx(24, sub, proto.Args524(arg))
			result := env.srv.dispatch.executeRequest(c, true)
			if !result.hasResponse || !result.nativeFailure || result.failed {
				t.Fatalf("24/%d 没有返回目标不可用: %+v", sub, result)
			}
		}
	}
}
