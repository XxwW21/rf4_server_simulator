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

func TestPikachuPoseidonShelfPurchaseAndMarineRig(t *testing.T) {
	const stock = "boatr_10222_80_100"
	const rod = stock + "_pikachu_edition"
	const guide = "rings_10117_pikachu_edition"
	const stockFamily = "wta_Poseidon_ultra"
	const family = "wta_Poseidon_ultraPikachu"
	const uid = 1000001
	const shop = "fishingstore_012"
	const price = 19696
	dir := os.Getenv("RF4_PIKACHU_FIXTURE")
	if dir == "" {
		t.Skip("local Pikachu fixture not configured")
	}
	ctx := t.Context()
	db, err := store.OpenWithStatic(filepath.Join(t.TempDir(), "players.db"), filepath.Join(dir, "static.sqlite3"))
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
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "pikachu-poseidon"}}, logging.Discard(), nil)
	srv.SetDB(db)
	client := newReceiptTestSession(t, srv, 1, "pikachu-poseidon")
	encode := func(args *proto.Value) []byte {
		t.Helper()
		data, err := proto.EncodeValue(args, srv.Table())
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	client.send(1, 5, 1, encode(proto.Args524()), 0)
	versions := waitReceiptResponse(t, client).Body
	if len(versions) != 399 {
		t.Fatal("invalid config version list")
	}
	for _, typ := range []uint32{1, 2, 3} {
		client.send(1, 4, typ+1, encode(proto.Args524(proto.U32(typ))), 0)
		body := waitReceiptResponse(t, client).Body
		if len(body) <= 5 || body[0] != 8 || int(binary.LittleEndian.Uint32(body[1:5])) != len(body)-5 {
			t.Fatalf("invalid config body for type %d", typ)
		}
		digest := sha1.Sum(body[5:])
		start := 7 + (typ-1)*44
		if string(versions[start:start+40]) != hex.EncodeToString(digest[:]) {
			t.Fatalf("version mismatch for type %d", typ)
		}
		unpack, err := lzma.NewReader(bytes.NewReader(body[5:]))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(unpack)
		if err != nil || !bytes.Contains(data, appendGiftPondString(nil, stock)) || !bytes.Contains(data, appendGiftPondString(nil, rod)) {
			t.Fatalf("original and custom Poseidon definitions missing from type %d: %v", typ, err)
		}
		if typ == 1 && (!bytes.Contains(data, binary.LittleEndian.AppendUint32(nil, math.Float32bits(350))) ||
			!bytes.Contains(data, appendGiftPondString(nil, guide))) {
			t.Fatal("custom rod strength or guide missing in client definitions")
		}
		if typ == 1 {
			for _, product := range []struct{ name, family string }{{stock, stockFamily}, {rod, family}} {
				prefix := append(appendGiftPondString(nil, product.name), 0xff)
				fields := appendGiftPondString(appendGiftPondString(prefix, "wta"), product.family)
				if !bytes.Contains(data, fields) {
					t.Fatalf("client groups product %s outside its own series %s", product.name, product.family)
				}
			}
		}
	}

	client.sess.equipmentPack = true
	client.send(22, 1, 5, encode(proto.Args524(proto.StrVal(shop))), 0)
	shelf, _, err := proto.DecodeValue(waitReceiptResponse(t, client).Body, 0, srv.Table())
	if err != nil || shelf.ArgCodeStr() != "140" {
		t.Fatalf("22/1: invalid shelf: %v", err)
	}
	var offered uint64
	var stockListed bool
	for _, item := range shelf.Items {
		switch item.Fields[0].StrOr() {
		case stock:
			stockListed = true
		case rod:
			offered = item.Fields[2].U64()
		}
	}
	if !stockListed {
		t.Fatal("stock series disappeared from the shop shelf")
	}
	if offered != price {
		t.Fatalf("rod gold price %d, want %d", offered, price)
	}
	buy := encode(proto.Args524(proto.StrVal(shop), proto.StrVal(rod), proto.U64(price)))
	for i := 0; i < 2; i++ {
		client.send(22, 3, 6, buy, 0)
		if response := waitReceiptResponse(t, client); response.Marker != -2 {
			t.Fatalf("purchase rejected: %x", response.Body)
		}
	}
	items, err := db.ListItemsByContainer(ctx, uid, "backpack")
	if err != nil {
		t.Fatal(err)
	}
	var purchased *store.Item
	for _, row := range items {
		if row.ItemID == rod {
			if purchased != nil {
				t.Fatal("replayed purchase duplicated the rod")
			}
			purchased = row
		}
	}
	if purchased == nil || purchased.NumericID != 16438 {
		t.Fatalf("custom rod not persisted: %+v", purchased)
	}
	fields, err := FieldsFromJSON(purchased.FieldsJSON)
	if err != nil || len(fields) < 3 || srv.childSystemID(ctx, fields[2].Val) != guide {
		t.Fatalf("purchased rod did not materialize its custom guide: %v", err)
	}
	var gold int
	if err := db.SQL.QueryRowContext(ctx, "SELECT gold FROM profile WHERE uid=?", uid).Scan(&gold); err != nil || gold != 50000-price {
		t.Fatalf("purchase wallet %d: %v", gold, err)
	}
	custom, err := db.GetItemDefByItemID(ctx, rod)
	if err != nil {
		t.Fatal(err)
	}
	original, err := db.GetItemDefByItemID(ctx, stock)
	if err != nil {
		t.Fatal(err)
	}
	if rodPowerKg(custom) != 350 || math.Abs(rodPowerKg(original)-238.392) > 0.001 {
		t.Fatalf("strength custom=%g stock=%g", rodPowerKg(custom), rodPowerKg(original))
	}
	if strength, ok := strengthBitsFor(custom, 1); !ok || strength != 350 {
		t.Fatalf("full durability instance strength %g, valid %v", strength, ok)
	}
	customAttrs, originalAttrs := defAttrs(custom), defAttrs(original)
	customGuide := itemDefNested(custom, "ddbadcmdkcl")
	if customGuide["nhjofmmmngl"] != guide {
		t.Fatal("custom finish not attached to the factory guide")
	}
	customGuide["nhjofmmmngl"] = "rings_10117"
	customAttrs["ddbadcmdkcl"] = customGuide
	customBlank := itemDefNested(custom, "ajkflmejnih")
	if custom.Brand != family || original.Brand != stockFamily || customBlank["hbeoppcmhgg"] != family {
		t.Fatal("custom rod is still in the stock product family")
	}
	customBlank["hbeoppcmhgg"] = stockFamily
	customAttrs["ajkflmejnih"] = customBlank
	customAttrs[gearAttrMaxLoad] = originalAttrs[gearAttrMaxLoad]
	if !reflect.DeepEqual(customAttrs, originalAttrs) || custom.Category != original.Category ||
		custom.Kind != original.Kind {
		t.Fatal("another rod specification changed")
	}
	for _, rig := range []int64{55, 56} {
		if !srv.rigSetType(ctx, uid, purchased.GUID, rig) {
			t.Fatalf("marine bottom rig %d was rejected", rig)
		}
	}
	t.Logf("%s, SKU %d, strength %.0f kg, price %.2f gold, marine rigs 55 and 56 accepted",
		rod, purchased.NumericID, rodPowerKg(custom), float64(price)/100)
}
