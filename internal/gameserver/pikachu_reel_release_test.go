package gameserver

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ulikunitz/xz/lzma"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestPikachuEditionShelfPurchaseAndMotor(t *testing.T) {
	const custom = "conv_5713_pikachu_edition"
	const stock = "conv_5713"
	const customFamily = "reef_electroRaptor_pikachu"
	const stockFamily = "reef_electroRaptor_de"
	const alternateShop = "fishing_store_02"
	const uid = 1000001
	dir := os.Getenv("RF4_PIKACHU_FIXTURE")
	if dir == "" {
		t.Skip("local playtest fixture not configured")
	}
	ctx := t.Context()
	t.Setenv("RF4_COMPAT_FILE", filepath.Join(dir, "compat_parts.json"))
	db, err := store.OpenWithStatic(filepath.Join(t.TempDir(), "player.db"), filepath.Join(dir, "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE profile SET gold=50000 WHERE uid=?", uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, store.GiftPondGoldTunable, "125", "Pikachu playtest"); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "pikachu-edition"}}, logging.Discard(), nil)
	srv.SetDB(db)
	request := func(v *proto.Value) []byte {
		data, err := proto.EncodeValue(v, srv.Table())
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	client := newReceiptTestSession(t, srv, 1, "pikachu-edition-isolated-test")
	client.send(1, 5, 10, request(proto.Args524()), 0)
	versions := waitReceiptResponse(t, client).Body
	if len(versions) != 399 || versions[0] != 4 || binary.LittleEndian.Uint16(versions[1:3]) != 9 {
		t.Fatal("invalid config version list")
	}
	for _, entry := range []struct {
		typ, count uint32
	}{
		{1, 16440}, {2, 12616},
	} {
		client.send(1, 4, 10+entry.typ, request(proto.Args524(proto.U32(entry.typ))), 0)
		body := waitReceiptResponse(t, client).Body
		if len(body) < 5 || body[0] != 8 || int(binary.LittleEndian.Uint32(body[1:5])) != len(body)-5 {
			t.Fatalf("invalid config body for type %d", entry.typ)
		}
		blob := body[5:]
		digest := sha1.Sum(blob)
		start := 3 + (entry.typ-1)*44 + 4
		if string(versions[start:start+40]) != hex.EncodeToString(digest[:]) {
			t.Fatalf("config hash mismatch for type %d", entry.typ)
		}
		reader, err := lzma.NewReader(bytes.NewReader(blob))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil || len(data) < 7 || uint32(binary.LittleEndian.Uint16(data[5:7])) != entry.count {
			t.Fatalf("invalid decoded config for type %d: %v", entry.typ, err)
		}
		for _, name := range []string{stock, custom, "reef_fb_cnvPika200", "rengine_pika150"} {
			if !bytes.Contains(data, appendGiftPondString(nil, name)) {
				t.Fatalf("type %d missing %s", entry.typ, name)
			}
		}
		if entry.typ == 1 {
			if !bytes.Contains(data, appendGiftPondString(nil, "tour_gift_pond_30")) {
				t.Fatal("gift pond tour disappeared from extended catalog")
			}
			for _, product := range []struct{ name, family string }{{stock, stockFamily}, {custom, customFamily}} {
				prefix := append(appendGiftPondString(nil, product.name), 0xff)
				fields := appendGiftPondString(appendGiftPondString(prefix, "reef"), product.family)
				if !bytes.Contains(data, fields) {
					t.Fatalf("client groups product %s outside its own series %s", product.name, product.family)
				}
			}
		}
	}
	client.send(22, 1, 30, request(proto.Args524(proto.StrVal(alternateShop))), 0)
	legacy := waitReceiptResponse(t, client)
	if legacy.Marker != -2 || bytes.Contains(legacy.Body, []byte(custom)) ||
		bytes.Contains(legacy.Body, []byte("boatr_10222_80_100_pikachu_edition")) {
		t.Fatal("legacy client could see a limited edition")
	}
	client.send(22, 3, 31, request(proto.Args524(proto.StrVal(alternateShop), proto.StrVal(custom), proto.U64(32114))), 0)
	if rejected := waitReceiptResponse(t, client); rejected.Marker != -3 {
		t.Fatal("legacy client can purchase a limited edition")
	}
	client.sess.equipmentPack = true
	for i, shop := range []string{"belugastore_006", "craft_baits_012"} {
		client.send(22, 1, 32+uint32(i)*2, request(proto.Args524(proto.StrVal(shop))), 0)
		response := waitReceiptResponse(t, client)
		if response.Marker != -2 || bytes.Contains(response.Body, []byte(custom)) {
			t.Fatalf("limited edition appeared at specialty shop %s", shop)
		}
		client.send(22, 3, 33+uint32(i)*2, request(proto.Args524(proto.StrVal(shop), proto.StrVal(custom), proto.U64(32114))), 0)
		if rejected := waitReceiptResponse(t, client); rejected.Marker != -3 {
			t.Fatalf("limited edition purchased at specialty shop %s", shop)
		}
	}
	client.send(22, 1, 1, request(proto.Args524(proto.StrVal(alternateShop))), 0)
	shelf, _, err := proto.DecodeValue(waitReceiptResponse(t, client).Body, 0, srv.Table())
	if err != nil || shelf.ArgCodeStr() != "140" {
		t.Fatalf("22/1: %v", err)
	}
	price := map[string]uint64{}
	for _, item := range shelf.Items {
		price[item.Fields[0].StrOr()] = item.Fields[2].U64()
	}
	if _, ok := price[stock]; !ok || price[custom] != 32114 {
		t.Fatalf("want base and 321.14 gold custom on one shelf: %v/%d", ok, price[custom])
	}
	client.send(22, 3, 2, request(proto.Args524(proto.StrVal(alternateShop), proto.StrVal(custom), proto.U64(price[custom]))), 0)
	response := waitReceiptResponse(t, client)
	if response.Marker != -2 {
		t.Fatalf("purchase rejected: %x", response.Body)
	}
	items, err := db.ListItemsByContainer(ctx, uid, "backpack")
	if err != nil {
		t.Fatal(err)
	}
	var purchased *store.Item
	for _, item := range items {
		if item.ItemID == custom {
			if purchased != nil {
				t.Fatal("multiple reel instances")
			}
			purchased = item
		}
	}
	if purchased == nil || purchased.NumericID != 16435 {
		t.Fatalf("purchase did not persist custom reel: %+v", purchased)
	}
	baseItem, err := srv.CreateItem(ctx, uid, stock, "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		item            *store.Item
		drag, motor     string
		dragKg, motorKg float64
	}{
		{purchased, "reef_fb_cnvPika200", "rengine_pika150", 200, 150},
		{baseItem, "reef_fb_cnvEG84", "rengine_2", 38.1, 47},
	} {
		fields, err := FieldsFromJSON(want.item.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		_, drag, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatWasher)
		if !ok || drag.ItemID != want.drag {
			t.Fatalf("%s wrong drag definition: %+v", want.item.ItemID, drag)
		}
		motor, motorDef, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatMotor)
		if !ok || motorDef.ItemID != want.motor || motor.TypeID != 1470 ||
			childWireFloat(motor, "npnlhobgfen") != want.motorKg || childWireFloat(motor, "mbbdpnidheg") != 190 {
			t.Fatalf("%s wrong motor definition: %+v", want.item.ItemID, motorDef)
		}
		performance, err := srv.syncReelPerformance(ctx, want.item)
		if err != nil || math.Abs(performance.BaseDragKg-want.dragKg) > 0.001 {
			t.Fatalf("%s wrong computed drag: %+v, %v", want.item.ItemID, performance, err)
		}
		t.Logf("%s drag %.2f kg, engine %.0f kg, speed %.0f m/min, computed lock %.2f kg", want.item.ItemID,
			performance.BaseDragKg, childWireFloat(motor, "npnlhobgfen"), childWireFloat(motor, "mbbdpnidheg"), performance.LockedDragKg)
	}
	reel, err := db.GetItemDefByItemID(ctx, custom)
	if err != nil {
		t.Fatal(err)
	}
	original, err := db.GetItemDefByItemID(ctx, stock)
	if err != nil {
		t.Fatal(err)
	}
	if reel.Brand != customFamily || original.Brand != stockFamily {
		t.Fatalf("catalog families custom=%s stock=%s", reel.Brand, original.Brand)
	}
	attrs := defAttrs(reel)
	baseAttrs := defAttrs(original)
	for _, slot := range []string{"mlfjkaoicdn", "dfjpnambjcj"} {
		delete(attrs, slot)
		delete(baseAttrs, slot)
	}
	if !reflect.DeepEqual(attrs, baseAttrs) {
		t.Fatal("a non-custom reel attribute changed")
	}
	var gold int64
	if err := db.SQL.QueryRowContext(ctx, "SELECT gold FROM profile WHERE uid=?", uid).Scan(&gold); err != nil || gold != 17886 {
		t.Fatalf("wallet after purchase=%d, %v", gold, err)
	}
}
