package gateway

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestPlayerPresenceMarineCatalogMatchesLauncher(t *testing.T) {
	data, err := os.ReadFile("../../cmd/rf4login/player_presence_marine_boat_assets.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]struct{ Levels []string }
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(catalog[presenceWoodBoat].Levels, []string{playerPresenceLevel}) {
		t.Fatal("the legacy rental boat must match the original lake")
	}
	delete(catalog, presenceWoodBoat)
	for model, rule := range presenceVehicles {
		if !rule.rental {
			continue
		}
		if !slices.Equal(catalog[model].Levels, rule.levels) {
			t.Errorf("%s map scope = %v, launcher declares %v", model, rule.levels, catalog[model].Levels)
		}
		delete(catalog, model)
	}
	if len(catalog) != 0 {
		t.Errorf("launcher has unsupported rental models: %v", catalog)
	}
}
