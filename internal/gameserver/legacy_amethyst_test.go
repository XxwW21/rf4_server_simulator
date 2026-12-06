package gameserver

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"math"
	"reflect"
	"testing"

	"github.com/ulikunitz/xz/lzma"
	"rf4server/internal/proto"
)

func TestLegacyAmethystCatalog(t *testing.T) {
	const stock = "carp_10140_13_4_50"
	const custom = stock + "_amethyst"
	const stockGuide = "kf_ts_sic_feeder"
	const guide = stockGuide + "_amethyst"
	const uid = 1000001
	const rodID = 16445
	const guideID = 16446
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	original, err := db.GetItemDefByItemID(ctx, stock)
	if err != nil {
		t.Fatal(err)
	}
	definition, err := db.GetItemDefByItemID(ctx, custom)
	if err != nil {
		t.Fatal(err)
	}
	if definition == nil || definition.NumericID != rodID || definition.Kind != original.Kind || definition.Brand != original.Brand || definition.Category != original.Category {
		t.Fatalf("Incorrect independent Legacy definition: %+v", definition)
	}
	if rodPowerKg(definition) != 230 || math.Abs(rodPowerKg(original)-80.2718811) > 0.0001 {
		t.Fatalf("Strength values custom=%v stock=%v", rodPowerKg(definition), rodPowerKg(original))
	}
	if strength, ok := strengthBitsFor(definition, 1); !ok || strength != 230 {
		t.Fatalf("Full durability strength=%v ok=%v", strength, ok)
	}
	wantAttrs := defAttrs(original)
	wantAttrs[gearAttrMaxLoad] = defAttrs(definition)[gearAttrMaxLoad]
	wantAttrs["ddbadcmdkcl"].(map[string]any)["nhjofmmmngl"] = guide
	if !reflect.DeepEqual(wantAttrs, defAttrs(definition)) {
		t.Fatal("A non-requested rod specification changed")
	}
	customGuide, err := db.GetItemDefByItemID(ctx, guide)
	if err != nil || customGuide == nil || customGuide.NumericID != guideID || customGuide.Category != 5 {
		t.Fatalf("Incorrect guide definition: %+v (%v)", customGuide, err)
	}
	for _, want := range []struct{ rod, guide string }{{stock, stockGuide}, {custom, guide}} {
		instance, err := srv.CreateItem(ctx, uid, want.rod, "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		fields, err := FieldsFromJSON(instance.FieldsJSON)
		if err != nil || len(fields) < 3 || srv.childSystemID(ctx, fields[2].Val) != want.guide {
			t.Fatalf("Factory guide did not materialize for %s: %v", want.rod, err)
		}
	}
	stockListed := false
	for _, shop := range []string{"fishing_store_01", "fishing_store_02", "craft_baits_012"} {
		shelf, err := db.ShopItems(ctx, shop)
		if err != nil {
			t.Fatal(err)
		}
		for _, offer := range shelf {
			if offer.ItemID == stock {
				stockListed = true
			}
			if offer.ItemID == custom || offer.ItemID == guide {
				t.Fatalf("Reward equipment appeared on %s shelf", shop)
			}
		}
		for _, gold := range []bool{false, true} {
			if price, err := srv.storePrice(ctx, shop, custom, 1, gold); err == nil || price != 0 {
				t.Fatalf("%s accepted an Amethyst purchase (gold=%v)", shop, gold)
			}
		}
	}
	if !stockListed {
		t.Fatal("The stock Legacy Ti disappeared from the checked shop shelves")
	}
	versions, err := configVersions()
	if err != nil {
		t.Fatal(err)
	}
	for _, number := range []int{1, 2, 3} {
		blob, err := configBlob(number)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha1.Sum(blob)
		if hex.EncodeToString(digest[:]) != string(versions[number-1]) {
			t.Fatalf("Type %d configuration checksum mismatch", number)
		}
		reader, err := lzma.NewReader(bytes.NewReader(blob))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		cfg, end, err := proto.DecodeValue(data, 0, srv.Table())
		if err != nil || end != len(data) {
			t.Fatalf("Client type %d failed to decode: %v", number, err)
		}
		switch number {
		case 1:
			if len(cfg.Items) != 16448 {
				t.Fatal("Incorrect equipment catalog size")
			}
			rod, component := cfg.Items[rodID], cfg.Items[guideID]
			if rod.TypeID != 12046 || rod.Fields[19].U64() != rodID || rod.Fields[20].StrOr() != custom ||
				proto.F32FromBits(uint32(rod.Fields[11].U64())) != 230 || rod.Fields[3].Val.Fields[2].StrOr() != guide ||
				component.TypeID != 12049 || component.Fields[1].U64() != guideID || component.Fields[2].StrOr() != guide {
				t.Fatal("Client Legacy Ti or guide entry differs from the server catalog")
			}
		case 2:
			if len(cfg.Items) != 12624 {
				t.Fatal("Incorrect catalog metadata size")
			}
			for i, sku := range []string{custom, guide} {
				row := cfg.Items[12622+i]
				if row.TypeID != 500 || row.Fields[0].StrOr() != sku || row.Fields[2].U64() != 0 || row.Fields[3].U64() != 0 {
					t.Fatalf("Incorrect client metadata for %s", sku)
				}
			}
		case 3:
			for _, row := range cfg.Items {
				if sku := row.Fields[0].StrOr(); sku == custom || sku == guide {
					t.Fatal("Client price table contains the reward-only equipment")
				}
			}
		}
	}
}
