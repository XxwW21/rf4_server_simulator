package gameserver

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const (
	viiveriHouse = "level_003_viiveri_lake_house"
	northHouse   = "level_012_north_sea_house"
)

func TestPublicHouseSelectionAndVisit(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := t.Context()
	for _, uid := range []int64{100, 200, 300} {
		if _, err := env.db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.db.SetPlayerLocation(ctx, 100, "level_003_viiveri_lake", "fishing_scene", 9); err != nil {
		t.Fatal(err)
	}
	before, err := env.db.GetPlayerLocation(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.PlaceAccessInsert(ctx, 100, northHouse, "house"); err != nil {
		t.Fatal(err)
	}
	if err := env.db.PlaceAccessInsert(ctx, 200, viiveriHouse, "house"); err != nil {
		t.Fatal(err)
	}
	caller := env.sess
	read := func(uid uint32, want string) {
		t.Helper()
		env.sess = &Session{ID: 2, Userid: 300, Srv: env.srv, log: caller.log}
		defer func() { env.sess = caller }()
		profile := decodeWrappedBytes(t, env.invoke(t, 24, 18, proto.Args524(proto.U32(uid))))
		if profile.Fields[0].U32() != uid || profile.Fields[8].StrOr() != want || profile.Fields[3].Val.ArgCodeStr() != "186" {
			t.Fatalf("访客档案的房屋错误，uid=%d，房屋=%q，期望 %q", uid, profile.Fields[8].StrOr(), want)
		}
	}
	set := func(house string) {
		t.Helper()
		c := env.ctx(3, 35, proto.Args524(proto.StrVal(house)))
		result := env.srv.dispatch.executeRequest(c, true)
		if !result.hasResponse || result.failed || result.nativeFailure || len(result.body) != 1 || result.body[0] != 0 || len(c.afterResponse) != 1 {
			t.Fatalf("公开房屋响应错误，房屋=%s，结果=%+v", house, result)
		}
		own := env.invoke(t, 3, 1, proto.Args524())
		if own.TypeID != 307 || own.Fields[21].StrOr() != house {
			t.Fatalf("房主档案房屋=%q，期望 %q", own.Fields[21].StrOr(), house)
		}
	}
	read(100, "")
	for _, house := range []string{store.LakeHouse, store.AmericanPondHouse, northHouse, northHouse} {
		set(house)
		read(100, house)
	}
	for _, args := range []*proto.Value{
		proto.Args524(), proto.Args524(proto.U32(200)), proto.Args524(proto.StrVal("")),
		proto.Args524(proto.StrVal("level_010_made_up_house")), proto.Args524(proto.StrVal(viiveriHouse)),
		proto.Args524(proto.StrVal(viiveriHouse), proto.U32(200)),
	} {
		result := env.srv.dispatch.executeRequest(env.ctx(3, 35, args), true)
		if !result.hasResponse || !result.nativeFailure {
			t.Fatalf("错误选择未被拒绝，结果=%+v", result)
		}
	}
	read(100, northHouse)
	read(200, "")
	env.sess = &Session{ID: 3, Userid: 200, Srv: env.srv, log: caller.log}
	selected := env.invoke(t, 3, 35, proto.Args524(proto.StrVal(viiveriHouse)))
	if selected.Kind != proto.KindNull {
		t.Fatalf("已购房屋选择失败: %+v", selected)
	}
	read(200, viiveriHouse)
	if _, err := env.db.SQL.ExecContext(ctx, `DELETE FROM place_access WHERE uid=200 AND place=? AND kind='house'`, viiveriHouse); err != nil {
		t.Fatal(err)
	}
	read(200, "")
	for _, entered := range []bool{true, false} {
		c := env.ctx(3, 29, proto.Args524(proto.StrVal(northHouse), proto.Bool(entered)))
		c.Sess = caller
		c.ExpectResponse = false
		if result := env.srv.dispatch.executeRequest(c, true); result.hasResponse || result.failed {
			t.Fatalf("房屋场景通知回了数据: %+v", result)
		}
	}
	after, err := env.db.GetPlayerLocation(ctx, 100)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("房屋操作改变了地图位置: %v → %v，err=%v", before, after, err)
	}
}

func seedPublicHouseExhibits(t *testing.T, env *dlineTestEnv) {
	t.Helper()
	ctx, uid := t.Context(), env.sess.Userid
	add := func(i int, key string, id int64, category int64, fields string) *store.Item {
		t.Helper()
		class := categoryWireClass[category]
		row := &store.Item{GUID: fmt.Sprintf("%032x", i), UID: uid, ItemID: key, NumericID: id, WireClass: class.Class,
			TypeID: class.TypeID, Qty: 1, CreatedTS: 1700000000, Container: "house", FieldsJSON: fields}
		if err := env.db.InsertItem(ctx, row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	bind := func(slot uint32, item *store.Item) {
		t.Helper()
		v := env.invoke(t, 11, 2, proto.Args524(proto.U32(slot), proto.Guid(item.GUID)))
		if v.TypeID != 136 || v.Fields[0].U16() != uint16(slot) {
			t.Fatalf("绑定陈列失败，展位=%d", slot)
		}
	}
	rod := add(1, "rod_house_test", 10001, houseRod, "[]")
	bind(40, rod)
	bind(41, rod) // 经快捷栏别名保持第二个展位。
	bind(90, rod)
	bind(60, rod) // 竿不能出现在轮展位。
	bind(61, add(2, "reel_house_test", 10002, houseReel, "[]"))
	bind(50, add(3, "ft_big_bear_cup_medal_1", 6807, houseReward, "[]"))
	hidden := add(4, "ft_big_bear_cup_medal_2", 6808, houseReward, "[]")
	bind(51, hidden)
	if err := setRewardVisibility(ctx, env.db, hidden, true); err != nil {
		t.Fatal(err)
	}
	bind(5, add(5, "ft_big_bear_cup_medal_3", 6809, houseReward, "[]"))
	bind(71, add(6, "fish_board_empty", 10006, houseMount, "[]"))
	_ = add(7, "house_private_rod", 10007, houseRod, "[]")
	board := add(8, "fish_board_s_01", 10008, houseMount, "[]")
	fields, err := FieldsToJSON(wiregen.MustMakeObj("focdogajjcc", map[int]*proto.Value{
		1: buildKeepnet25(&store.KeepnetEntry{EchoGUID: fmt.Sprintf("%032x", 10), Species: "perch", WeightG: 1150,
			LengthM: 0.42, Cat: 4, KeepBait: "worm_01", TS: 1700000000}, "level_001_2_lake", 0, "a_perch_f1"),
	}).Fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.UpdateItemFields(ctx, board.GUID, fields, 1, 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	bind(70, board)
}

func TestPublicHouseDisplaysAndPrivacy(t *testing.T) {
	env := newDLineTestEnv(t, 100)
	ctx := t.Context()
	for _, uid := range []int64{100, 200} {
		if _, err := env.db.EnsureProfile(ctx, uid); err != nil {
			t.Fatal(err)
		}
	}
	seedPublicHouseExhibits(t, env)
	owner := env.sess
	visitor := &Session{ID: 2, Userid: 200, Srv: env.srv, log: owner.log}
	read := func() []*proto.Value {
		t.Helper()
		env.sess = visitor
		defer func() { env.sess = owner }()
		p := decodeWrappedBytes(t, env.invoke(t, 24, 18, proto.Args524(proto.U32(100))))
		return p.Fields[3].Val.Items
	}
	items := read()
	var slots []uint16
	for _, v := range items {
		if v.TypeID != 2016 || v.Fields[1].StrOr() == "" {
			t.Fatalf("陈列结构错误: %+v", v)
		}
		slots = append(slots, v.Fields[0].U16())
	}
	if !reflect.DeepEqual(slots, []uint16{40, 41, 50, 61, 70}) {
		t.Fatalf("公开展位=%v", slots)
	}
	if items[0].Fields[2].Val.Kind != proto.KindNull || items[1].Fields[1].StrOr() != "rod_house_test" ||
		items[2].Fields[2].Val.TypeID != 2015 || items[2].Fields[2].Val.Fields[5].U32() != 6807 ||
		items[3].Fields[1].StrOr() != "reel_house_test" {
		t.Fatal("钓具或奖赏投影不匹配")
	}
	fish := items[4].Fields[2].Val
	if fish.TypeID != 320 || fish.Fields[0].StrOr() != "perch" || fish.Fields[2].U32() != 1150 ||
		fish.Fields[3].U32() != proto.F32Bits(0.42) || fish.Fields[13].StrOr() != "a_perch_f1" {
		t.Fatalf("鱼标本投影错误: %+v", fish)
	}
	if err := env.db.PlaceAccessInsert(ctx, 100, viiveriHouse, "house"); err != nil {
		t.Fatal(err)
	}
	env.invoke(t, 3, 35, proto.Args524(proto.StrVal(viiveriHouse)))
	items = read()
	if len(items) != 1 || items[0].Fields[0].U16() != 90 {
		t.Fatalf("切换后陈列错误: %+v", items)
	}
	env.invoke(t, 11, 3, proto.Args524(proto.U32(90)))
	if len(read()) != 0 {
		t.Fatal("已撤下的展品仍可见")
	}
	env.invoke(t, 3, 35, proto.Args524(proto.StrVal(store.LakeHouse)))
	if err := setRewardVisibility(ctx, env.db, mustItem(t, env.db, fmt.Sprintf("%032x", 3)), true); err != nil {
		t.Fatal(err)
	}
	if got := len(read()); got != 4 {
		t.Fatalf("更新奖赏可见性后仍有 %d 个展品", got)
	}
	env.sess = visitor
	v := env.invoke(t, 4, 4, proto.Args524(proto.U32(10), proto.U32(uint32(owner.Userid))))
	if len(v.Items) != 0 {
		t.Fatalf("访客查询到了房主仓库: %+v", v)
	}
}

func TestPublicHouseSelectionSurvivesReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "public-house.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.SetPublicHouse(ctx, 321, store.AmericanPondHouse); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got, err := db.PublicHouse(ctx, 321); err != nil || got != store.AmericanPondHouse {
		t.Fatalf("重开库后房屋=%q，err=%v", got, err)
	}
}
