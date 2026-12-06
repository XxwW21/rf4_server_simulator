package gameserver

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"reflect"
	"testing"

	"github.com/ulikunitz/xz/lzma"
	"rf4server/internal/limitedgear"
	"rf4server/internal/proto"
)

func TestBloodySeries200Catalog(t *testing.T) {
	const stock = "clas_20550"
	const hook = limitedgear.BloodyHook
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	oldDef, err := db.GetItemDefByItemID(ctx, stock)
	if err != nil || oldDef == nil {
		t.Fatalf("original hook: %v", err)
	}
	def, err := db.GetItemDefByItemID(ctx, hook)
	if err != nil || def == nil || def.NumericID != 16447 || def.Brand != oldDef.Brand ||
		def.Category != oldDef.Category || def.Kind != oldDef.Kind {
		t.Fatalf("wrong hook identity: %+v (%v)", def, err)
	}
	if kg, ok := strengthBitsFor(def, 1); !ok || kg != 200 {
		t.Fatalf("new hook strength is %v kg", kg)
	}
	wantAttrs := defAttrs(oldDef)
	wantAttrs[gearAttrMaxLoad] = float64(proto.F32Bits(200))
	if !reflect.DeepEqual(defAttrs(def), wantAttrs) {
		t.Fatal("the new hook differs from the original beyond strength")
	}
	for _, shop := range []string{"fishing_store_01", "craft_baits_012", "fishing_store_02"} {
		original, err := db.ShopItemGet(ctx, shop, stock)
		if err != nil || original == nil {
			t.Fatalf("original hook missing in %s: %v", shop, err)
		}
		price, err := db.ShopItemGet(ctx, shop, hook)
		if err != nil || price == nil || price.Gold != 300 || price.Silver != 0 {
			t.Fatalf("wrong price in %s: %+v (%v)", shop, price, err)
		}
	}
	const shop = "fishing_store_01"
	if err := db.SetAdminShopOverride(ctx, shop, hook, 150, 1, 12, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.storePrice(ctx, shop, hook, 150, false); err == nil {
		t.Fatal("silver checkout accepted a stale override")
	}
	if price, err := srv.storePrice(ctx, shop, hook, 1, true); err != nil || price != 300 {
		t.Fatalf("gold checkout returned %v (%v)", price, err)
	}

	versions, err := configVersions()
	if err != nil {
		t.Fatal(err)
	}
	for typ := 1; typ <= 3; typ++ {
		blob, err := configBlob(typ)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha1.Sum(blob)
		if hex.EncodeToString(sum[:]) != string(versions[typ-1]) {
			t.Fatalf("client config %d hash mismatch", typ)
		}
		r, err := lzma.NewReader(bytes.NewReader(blob))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		array, end, err := proto.DecodeValue(raw, 0, srv.Table())
		if err != nil || end != len(raw) {
			t.Fatalf("client config %d cannot be decoded in full: %v (%d/%d)", typ, err, end, len(raw))
		}
		switch typ {
		case 1:
			item := array.Items[16447]
			original := array.Items[4697]
			if item.TypeID != original.TypeID || len(array.Items) != 16448 || item.Fields[6].U64() != 16447 ||
				item.Fields[7].StrOr() != hook || item.Fields[4].U64() != uint64(proto.F32Bits(200)) {
				t.Fatal("incorrect client hook definition")
			}
			for i, old := range original.Fields {
				if i != 4 && i != 6 && i != 7 && !reflect.DeepEqual(old, item.Fields[i]) {
					t.Fatalf("client hook field %d differs from the original", i)
				}
			}
		case 2:
			item := array.Items[12621]
			if item.TypeID != 500 || item.Fields[0].StrOr() != hook || item.Fields[3].U64() != 300 {
				t.Fatal("incorrect client hook metadata")
			}
		case 3:
			item := array.Items[5028]
			if item.TypeID != 501 || item.Fields[0].StrOr() != hook || item.Fields[1].U64() != 0 || item.Fields[2].U64() != 300 {
				t.Fatal("incorrect client hook price")
			}
		}
	}
}
