package gateway

import (
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"rf4server/internal/gameserver"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func TestPlayerPresenceLureBranchLimits(t *testing.T) {
	part := presenceTerminalPart{Kind: "lure"}
	branch := presenceLureBranch{Slot: "rootRing", Position: []float64{0, -1, 0}, Rotation: []float64{0, 0, 0, 1}, Scale: []float64{.01, 1, 12}}
	for _, slot := range presenceLureBranchSlots {
		value := branch
		value.Slot = slot
		part.Branches = append(part.Branches, value)
	}
	if !part.validBranches() {
		t.Fatal("the closed stock slot list or its inclusive pose bounds were rejected")
	}
	part.Branches = append(part.Branches, branch)
	if part.validBranches() {
		t.Fatal("accepted more branch entries than supported slots")
	}
	for _, bad := range []presenceLureBranch{
		{Slot: "../spinnerBlade", Position: branch.Position, Rotation: branch.Rotation},
		{Slot: branch.Slot, Position: []float64{.75, .75, 0}, Rotation: branch.Rotation},
		{Slot: branch.Slot, Position: []float64{math.Inf(1), 0, 0}, Rotation: branch.Rotation},
		{Slot: branch.Slot, Position: branch.Position, Rotation: []float64{0, 0, 0, 2}},
		{Slot: branch.Slot, Position: branch.Position, Rotation: branch.Rotation, Scale: []float64{1, 1, .009}},
		{Slot: branch.Slot, Position: branch.Position, Rotation: branch.Rotation, Scale: []float64{1, 1, math.NaN()}},
	} {
		part.Branches = []presenceLureBranch{bad}
		if part.validBranches() {
			t.Errorf("accepted invalid lure branch %+v", bad)
		}
	}
	part.Branches = []presenceLureBranch{branch, branch}
	if part.validBranches() {
		t.Error("accepted duplicate lure branch slots")
	}
	part.Kind, part.Branches = "bait", []presenceLureBranch{branch}
	if part.validBranches() {
		t.Error("accepted branch data on a bait rather than a lure")
	}
}

func TestPlayerPresenceMountedBaitModels(t *testing.T) {
	db := openGateTestDB(t)
	ctx := t.Context()
	const uid = 31
	const rod = "20000000000000000000000000000001"
	const bait = "20000000000000000000000000000002"
	_, err := db.SQL.ExecContext(ctx, `INSERT INTO item_def(numeric_id, item_id, category, attrs_json)
		VALUES(1, 'corn', 27, '{"chfafilgifj":"corn","icjbboidfga":"bloodworm"}')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertItem(ctx, &store.Item{GUID: bait, UID: uid, NumericID: 1, Container: "rig"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRigComponent(ctx, rod, 27, bait, 0); err != nil {
		t.Fatal(err)
	}

	selection := presenceRodSelection{guid: rod}
	held := selection.rigModels(ctx, db, uid, rod, time.Unix(100, 0), true).terminal
	placed, err := readPlacedTerminalModels(ctx, db, uid, []any{rod})
	if err != nil {
		t.Fatal(err)
	}
	request := []presenceTerminalPart{{Kind: "bait", Model: "corn"}, {Kind: "bait", Model: "corn"}, {Kind: "bait", Model: "bloodworm"}}
	for _, source := range []struct {
		name   string
		models presenceMountedTerminals
	}{{"held", held}, {"placed", placed[rod]}} {
		if got := source.models.filter(slices.Clone(request)); !reflect.DeepEqual(got, request[:1]) {
			t.Errorf("%s bait poses = %v, want one model from the actual mounted bait", source.name, got)
		}
	}
}

func TestPlayerPresenceMountedLureHooks(t *testing.T) {
	db := openGateTestDB(t)
	ctx := t.Context()
	const uid = 30
	const rod = "10000000000000000000000000000001"
	const lure = "10000000000000000000000000000002"
	const otherRod = "10000000000000000000000000000003"
	const otherLure = "10000000000000000000000000000004"
	_, err := db.SQL.ExecContext(ctx, `INSERT INTO item_def(numeric_id, item_id, category) VALUES
		(1, 'c_hook_20712', 12), (2, 'c_hook_20713', 12), (3, 'c_hook_20714', 12),
		(4, 'pilkerlures_2692', 17), (5, 'corn', 27)`)
	if err != nil {
		t.Fatal(err)
	}
	hook := func(guid string, numericID uint32) *proto.Value {
		t.Helper()
		item, err := wiregen.MakeObj("agedjipcnpe", map[int]*proto.Value{
			1: proto.Guid(guid), 2: proto.Guid(lure), 3: proto.U32(4), 4: proto.U32(numericID),
		})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	lureFields := func(hooks ...*proto.Value) string {
		t.Helper()
		item, err := wiregen.MakeObj("ioombppcnlh", map[int]*proto.Value{0: proto.Args(proto.S("60"), hooks...)})
		if err != nil {
			t.Fatal(err)
		}
		fields, err := gameserver.FieldsToJSON(item.Fields)
		if err != nil {
			t.Fatal(err)
		}
		return fields
	}
	factory := hook("10000000000000000000000000000005", 1)
	replacement := hook("10000000000000000000000000000006", 2)
	other := hook("10000000000000000000000000000007", 3)
	invalid := hook("10000000000000000000000000000008", 5)
	for _, mount := range []struct {
		rod, lure, fields string
		uid               int64
	}{
		{rod, lure, lureFields(factory, replacement, proto.Null(), invalid), uid},
		{otherRod, otherLure, lureFields(other), uid + 1},
	} {
		// Older normalized instances can carry their numeric ID without an item_id.
		if err := db.InsertItem(ctx, &store.Item{GUID: mount.lure, UID: mount.uid, NumericID: 4, Container: "rig", FieldsJSON: mount.fields}); err != nil {
			t.Fatal(err)
		}
		if err := db.UpsertRigComponent(ctx, mount.rod, 17, mount.lure, 0); err != nil {
			t.Fatal(err)
		}
	}
	selection := presenceRodSelection{guid: rod}
	now := time.Unix(100, 0)
	want := presenceMountedTerminals{{"lure", "pilkerlures_2692"}: 1, {"hook", "c_hook_20712"}: 1, {"hook", "c_hook_20713"}: 1}
	if got := selection.rigModels(ctx, db, uid, rod, now, true).terminal; !reflect.DeepEqual(got, want) {
		t.Fatalf("held lure terminal models = %v, want %v", got, want)
	}
	placed, err := readPlacedTerminalModels(ctx, db, uid, []any{rod, otherRod})
	if err != nil || len(placed) != 1 || !reflect.DeepEqual(placed[rod], want) {
		t.Fatalf("placed lure terminal models = %v, err = %v, want only %v", placed, err, want)
	}
	if err := db.UpdateItemWire(ctx, lure, "ioombppcnlh", 141, lureFields(replacement), 1); err != nil {
		t.Fatal(err)
	}
	delete(want, presenceTerminalKey{"hook", "c_hook_20712"})
	if got := selection.rigModels(ctx, db, uid, rod, now.Add(time.Second), true).terminal; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed factory hook remained visible: %v, want %v", got, want)
	}
}
