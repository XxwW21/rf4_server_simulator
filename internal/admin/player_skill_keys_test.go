package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"rf4server/internal/store"
)

func TestPlayerDetailSkillNameKeys(t *testing.T) {
	db := testDB(t)
	const uid = int64(42)
	if _, err := db.EnsureProfile(context.Background(), uid); err != nil {
		t.Fatal(err)
	}
	keys := []string{
		"admin.skills.float_fishing", "admin.skills.spin_fishing", "admin.skills.bottom_fishing",
		"admin.skills.bait_harvesting", "admin.skills.nodes_801_815", "admin.skills.cooking",
		"admin.skills.groundbait_mixing", "admin.skills.lure_crafting", "admin.skills.nodes_1_18",
		"admin.skills.nodes_901_904", "admin.skills.sea_fishing", "admin.skills.unknown",
	}
	for i := range keys {
		id := i + 1
		if i == 11 {
			id = 99
		}
		if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO skill_cat_def(cat_id,ord,title_key) VALUES(?,?,?)`, id, i, "中文标题"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AddSkillPoints(context.Background(), uid, 4, 42.5); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	w := httptest.NewRecorder()
	s.handlePlayerDetail(w, httptest.NewRequest("GET", fmt.Sprintf("/api/players/detail?uid=%d", uid), nil))
	if w.Code != 200 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Skills []json.RawMessage `json:"skills"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Skills) != len(keys) {
		t.Fatalf("skills = %d, want %d", len(response.Skills), len(keys))
	}
	for i, data := range response.Skills {
		var skill store.AdminSkillView
		if err := json.Unmarshal(data, &skill); err != nil {
			t.Fatal(err)
		}
		if skill.NameKey != keys[i] {
			t.Errorf("skill %d name_key = %q, want %q", skill.SkillID, skill.NameKey, keys[i])
		}
		if skill.SkillID == 4 && skill.Points != 42.5 {
			t.Errorf("proficiency changed: %v", skill.Points)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		var legacyName string
		if err := json.Unmarshal(fields["name"], &legacyName); err != nil {
			t.Fatal(err)
		}
		if want := adminText(defaultLang, skill.NameKey, map[string]any{"id": skill.SkillID}); legacyName != want || legacyName == "" {
			t.Errorf("skill %d legacy name = %q, want %q", skill.SkillID, legacyName, want)
		}
	}
}
