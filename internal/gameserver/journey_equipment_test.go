package gameserver

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/ulikunitz/xz/lzma"
	"rf4server/internal/proto"
)

// Exercise the client configuration as well as a newly materialized fishing item.
// The intermediate values are the published nearest-five-kilogram schedule.
func TestJourneyEquipmentCatalog(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	blob, err := configBlob(1)
	if err != nil {
		t.Fatal(err)
	}
	r, err := lzma.NewReader(bytes.NewReader(blob))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	catalog, end, err := proto.DecodeValue(data, 0, srv.Table())
	if err != nil || end != len(data) || len(catalog.Items) < 16519 {
		t.Fatalf("incomplete product catalog at %d: %v", end, err)
	}
	field := func(t *testing.T, obj *proto.Value, name string) proto.Field {
		t.Helper()
		if obj == nil {
			t.Fatalf("no configuration for %s", name)
		}
		idx := fieldIdxByCS(obj.Class, name)
		if idx < 0 || idx >= len(obj.Fields) {
			t.Fatalf("%s has no %s", obj.Class, name)
		}
		return obj.Fields[idx]
	}
	power := func(t *testing.T, obj *proto.Value, name string) float64 {
		t.Helper()
		f := field(t, obj, name)
		return float64(proto.F32FromBits(uint32(f.U64())))
	}
	for _, family := range []struct {
		base                     string
		first                    int
		rod, drag, locked, motor []float64
	}{
		{"elcon_6003", 16449, nil, []float64{100, 135, 165, 200, 235, 265, 300, 335, 365, 400},
			[]float64{300, 355, 410, 465, 520, 580, 635, 690, 745, 800}, []float64{120, 140, 160, 180, 200, 220, 240, 260, 280, 300}},
		{"boatr_10222_SBH80_100", 16459, []float64{250, 285, 315, 350, 385, 415, 450, 485, 515, 550}, nil, nil, nil},
		{"spin_5691", 16469, nil, []float64{60, 80, 100, 125, 145, 165, 185, 210, 230, 250}, []float64{300, 320, 345, 365, 390, 410, 435, 455, 480, 500}, nil},
		{"carp_10140_13_4_50", 16479, []float64{100, 135, 165, 200, 235, 265, 300, 335, 365, 400}, nil, nil, nil},
	} {
		for i := 0; i < 10; i++ {
			sku := fmt.Sprintf("%s_plus%d", family.base, i+1)
			t.Run(sku, func(t *testing.T) {
				id := family.first + i
				cfg := catalog.Items[id]
				name := field(t, cfg, "nhjofmmmngl")
				if name.StrOr() != sku {
					t.Fatalf("product %d = %q", id, name.StrOr())
				}
				row, err := srv.CreateItem(ctx, 1000001, sku, "backpack", 1)
				if err != nil || row.NumericID != int64(id) {
					t.Fatalf("cannot create %s: %v", sku, err)
				}
				def, err := db.GetItemDef(ctx, row.NumericID)
				if err != nil {
					t.Fatal(err)
				}
				tree, err := srv.ItemToTree(ctx, row)
				if err != nil {
					t.Fatal(err)
				}
				if len(family.rod) > 0 {
					if native := power(t, cfg, gearAttrMaxLoad); native != family.rod[i] || rodPowerKg(def) != native {
						t.Fatalf("rod definition: wire %.2f, server %.2f, want %.2f", native, rodPowerKg(def), family.rod[i])
					}
					if strength, ok := wireFloatAt(tree, csStrength); !ok || strength != family.rod[i] {
						t.Fatalf("rod inventory instance strength = %.2f, want %.2f", strength, family.rod[i])
					}
					return
				}
				washer := field(t, cfg, "mlfjkaoicdn").Val
				washerName := field(t, washer, "nhjofmmmngl")
				_, part, _, ok := srv.selectedReelPart(ctx, tree.Fields, reelPartCatWasher)
				if !ok || part.ItemID != washerName.StrOr() || power(t, washer, gearAttrDragMax) != family.drag[i] || itemDefF32(part, gearAttrDragMax) != family.drag[i] {
					t.Fatalf("factory washer does not match the client drag rating %g", family.drag[i])
				}
				perf, err := srv.syncReelPerformance(ctx, row)
				if err != nil {
					t.Fatal(err)
				}
				root := reelRootStrengthForTest(t, tree.Fields, tree.Class)
				if math.Abs(perf.BaseDragKg-family.drag[i]) > 0.001 || math.Abs(perf.LockedDragKg-family.locked[i]) > 0.001 || math.Abs(root-family.locked[i]) > 0.001 {
					t.Fatalf("expected drag/lock %.1f/%.1f, got %.2f/%.2f and native root %.2f", family.drag[i], family.locked[i], perf.BaseDragKg, perf.LockedDragKg, root)
				}
				if len(family.motor) > 0 {
					motor := field(t, cfg, "dfjpnambjcj").Val
					child, part, _, ok := srv.selectedReelPart(ctx, tree.Fields, reelPartCatMotor)
					want := family.motor[i]
					if !ok || itemDefF32(part, electricMotorPowerAttr) != want || power(t, motor, electricMotorPowerAttr) != want || power(t, child, "npnlhobgfen") != want {
						t.Fatalf("factory motor does not match client and instance rating %g", want)
					}
				}
			})
		}
	}
}
