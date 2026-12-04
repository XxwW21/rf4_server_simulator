package gateway

import (
	"math"
	"slices"
	"testing"

	"rf4server/internal/store"
)

func TestPlayerPresenceRackHeightBounds(t *testing.T) {
	for _, group := range []struct {
		model     string
		low, high float64
	}{
		{"rod_pod", .601, .834},
		{"rod_pod_03al", .458, .615},
	} {
		rack := presenceObjectPose{ID: 1, Kind: "rodPod", Model: group.model,
			Position: []float64{0, 0, 0}, Rotation: []float64{0, 0, 0, 1}}
		rack.RackHeight = []float64{group.low, group.high}
		if !rack.valid() {
			t.Errorf("%s rejected its inclusive stock height range %v", group.model, rack.RackHeight)
		}
		for _, bad := range [][]float64{
			{group.low}, {group.low, group.high, group.high},
			{group.low - .001, group.high}, {group.low, group.high + .001},
			{math.NaN(), group.high}, {group.low, math.Inf(1)},
		} {
			rack.RackHeight = bad
			if rack.valid() {
				t.Errorf("%s accepted invalid height data %v", group.model, bad)
			}
		}
	}
	boat := presenceObjectPose{ID: 1, Kind: "boat", Model: presenceWoodBoat,
		Position: []float64{0, 0, 0}, Rotation: []float64{0, 0, 0, 1}, RackHeight: []float64{.5, .6}}
	if boat.valid() {
		t.Error("a non-rack object accepted rack heights")
	}
}

func TestPlayerPresenceRackOwnershipUsesCatalogIdentity(t *testing.T) {
	db := openGateTestDB(t)
	const uid = 1000001
	for _, item := range []store.Item{
		{GUID: "al", UID: uid, NumericID: 11664},
		{GUID: "bm-legacy-row", UID: uid, ItemID: "ROD_POD_03BM"},
		{GUID: "red-stale-text", UID: uid, ItemID: "rod_pod_03g", NumericID: 11670},
		{GUID: "legacy-rack", UID: uid, ItemID: "rod_pod", NumericID: 11671},
		{GUID: "other-player", UID: uid + 1, ItemID: "rod_pod_03g", NumericID: 11669},
	} {
		item.Container, item.Qty = "backpack", 1
		if err := db.InsertItem(t.Context(), &item); err != nil {
			t.Fatal(err)
		}
	}
	var pose presencePeer
	for i, model := range []string{"rod_pod_03al", "rod_pod_03al", "rod_pod_03bm", "rod_pod_03r", "rod_pod_03g", "rod_pod"} {
		rack := presenceObjectPose{ID: uint32(i + 1), Kind: "rodPod", Model: model,
			Position: []float64{0, 0, 0}, Rotation: []float64{0, 0, 0, 1}}
		if !rack.valid() {
			t.Fatalf("shipped rack %q was rejected", model)
		}
		pose.Objects = append(pose.Objects, rack)
	}
	if err := ownedPresenceObjects(t.Context(), db, &clientSession{userid: uid}, &pose, playerPresenceLevel, false); err != nil {
		t.Fatal(err)
	}
	var ids []uint32
	for _, rack := range pose.Objects {
		ids = append(ids, rack.ID)
	}
	if !slices.Equal(ids, []uint32{1, 3, 4}) {
		t.Fatalf("rack samples allowed by holdings = %v, want [1 3 4]", ids)
	}
}
