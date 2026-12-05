package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"rf4server/internal/store"
)

func TestStoreValidationLocalization(t *testing.T) {
	srv, _, call := mailTestAPI(t)
	for _, tc := range []struct{ path, body, key string }{
		{"/api/stores/items", "", "shop_store_required"},
		{"/api/stores/items/update", `{"store_id":" ","item_id":"worm_01"}`, "shop_ids_required"},
		{"/api/stores/items/update", `{"store_id":"test","item_id":"worm_01","silver":-1}`, "shop_nonnegative"},
		{"/api/stores/items/update", `{"store_id":"test","item_id":"保存"}`, "shop_item_missing"},
		{"/api/fish/zones", `{"loc":"lake","kind":"circle","radius":1}`, "zone_radius"},
		{"/api/fish/zones", `{"loc":"lake","kind":"grid_cells"}`, "zone_cells_empty"},
		{"/api/fish/zones", `{"loc":"lake","kind":"grid_rect","mode":"bad"}`, "zone_mode"},
		{"/api/players/membership", `{"uid":9999999,"kind":0,"expiresAt":0}`, "membership_profile_missing"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			method := "POST"
			if tc.body == "" {
				method = "GET"
			}
			code, body := call(method, tc.path, tc.body)
			if code != 400 {
				t.Fatalf("HTTP %d: %s", code, body)
			}
			assertValidationMessage(t, []byte(body), "admin.api."+tc.key)
			if queued(srv) {
				t.Fatal("invalid input was enqueued")
			}
		})
	}
	// Sea zones remain rejected by the HTTP handler. Check the store validator's
	// presentation contract without changing that functional restriction.
	for _, zone := range []store.FishZone{
		{Loc: "sea", Kind: "sea_zone", SeaZone: -1},
		{Loc: "sea", Kind: "sea_zone", SeaZones: make([]int64, 301)},
	} {
		err := zone.Validate()
		if err == nil {
			t.Fatal("invalid sea zones accepted")
		}
		key := "admin.api.zone_sea_positive"
		if len(zone.SeaZones) > 300 {
			key = "admin.api.zone_sea_limit"
		}
		w := httptest.NewRecorder()
		httpError(w, 400, fmt.Errorf("context: %w", err))
		var payload map[string]any
		if decodeErr := json.Unmarshal(w.Body.Bytes(), &payload); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if payload["error_key"] != key || payload["error"] != "context: "+err.Error() {
			t.Fatalf("%s", w.Body.String())
		}
	}
	var saved int
	if err := srv.db.SQL.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM shop_item_override`).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != 0 {
		t.Fatal("invalid shop overrides were saved")
	}
}

func TestRecordAndActivityErrorSources(t *testing.T) {
	srv, _, call := mailTestAPI(t)
	if _, err := srv.db.SQL.Exec(`INSERT INTO map_fish_roster(loc,fish_key) VALUES('level_test','test-fish')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ body, key string }{
		{`{"uid":1000001,"level":"level_test","changes":[{"fish_key":"test-fish","grade":5}]}`, "admin.record_validation.grade"},
		{`{"uid":1000001,"level":"level_test","changes":[{"fish_key":"test-fish","grade":1,"weight_g":4294967296}]}`, "admin.record_validation.weight"},
		{`{"loc":"lake","fish_key":"test-fish","temp_weight":1}`, "admin.ecology.active_snapshot_missing"},
	} {
		path := "/api/players/records"
		if tc.key == "admin.ecology.active_snapshot_missing" {
			path = "/api/fish/active-zones/update"
		}
		code, body := call("POST", path, tc.body)
		if code != 400 {
			t.Fatalf("HTTP %d: %s", code, body)
		}
		var payload struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatal(err)
		}
		want := adminText("zh", tc.key, map[string]any{"item": "test-fish"})
		if payload.Error != want {
			t.Fatalf("source diagnostic drift: got %q, want %q", payload.Error, want)
		}
		if queued(srv) {
			t.Fatal("invalid records or activity edits were enqueued")
		}
	}
	var saved int
	if err := srv.db.SQL.QueryRow(`SELECT COUNT(*) FROM catch_log`).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != 0 {
		t.Fatal("invalid catch records were saved")
	}
}

func TestEventValidationLocalization(t *testing.T) {
	srv, _, call := mailTestAPI(t)
	for _, tc := range []struct{ key, value, message string }{
		{"event_branches", "8", "event_branches"},
		{"event_stage_gifts", "bad-json", "event_json"},
		{"event_stage_gifts", `{"8":{"1":[]}}`, "event_reward_branch"},
		{"event_stage_gifts", `{"13":{"99":[]}}`, "event_stage"},
		{"event_stage_gifts", `{"13":{"1":[]}}`, "event_empty"},
		{"event_stage_gifts", `{"13":{"1":[{"item":"","qty":1}]}}`, "event_item_empty"},
		{"event_stage_gifts", `{"13":{"1":[{"item":"worm_01","qty":100}]}}`, "event_qty"},
		{"event_stage_gifts", `{"13":{"1":[{"item":"missing","qty":1}]}}`, "event_item_missing"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			raw, err := json.Marshal(map[string]string{"key": tc.key, "value": tc.value})
			if err != nil {
				t.Fatal(err)
			}
			code, body := call("POST", "/api/tunables", string(raw))
			if code != 400 {
				t.Fatalf("HTTP %d: %s", code, body)
			}
			assertValidationMessage(t, []byte(body), "admin.api."+tc.message)
			if queued(srv) {
				t.Fatal("invalid settings were enqueued")
			}
		})
	}
}

func TestHappyHourErrorLocalization(t *testing.T) {
	_, _, call := mailTestAPI(t)
	for _, tc := range []struct {
		path, body, key string
		code            int
	}{
		{"/api/tunables", `{"key":"happy_hour_daily_minutes","value":"1441"}`, "admin.happy_hour.daily_range", 400},
		{"/api/players/happy-hour/reset", `{}`, "admin.api.invalid_parameters", 400},
		{"/api/players/happy-hour/reset", `{"uid":9999999}`, "admin.api.player_missing", 404},
	} {
		code, body := call("POST", tc.path, tc.body)
		if code != tc.code {
			t.Fatalf("HTTP %d: %s", code, body)
		}
		assertValidationMessage(t, []byte(body), tc.key)
	}
}

func TestIconValidationLocalization(t *testing.T) {
	name := writeTestIconZip(t, []zipEntry{{name: "item_icons/a.webp", body: []byte("icon")}})
	for _, tc := range []struct {
		key      string
		size     int64
		entries  int
		fileSize uint64
	}{
		{"icon_archive_size", 1, 100, 1024},
		{"icon_archive_entries", maxIconArchiveBytes, 0, 1024},
		{"icon_archive_empty", maxIconArchiveBytes, 100, 1},
	} {
		t.Run(tc.key, func(t *testing.T) {
			_, err := readIconArchiveLimit(name, tc.size, tc.entries, tc.fileSize)
			if err == nil {
				t.Fatal("invalid icon archive accepted")
			}
			w := httptest.NewRecorder()
			httpError(w, 400, err)
			assertValidationMessage(t, w.Body.Bytes(), "admin.api."+tc.key)
		})
	}
}

func TestMailValidationMessagesStaySeparate(t *testing.T) {
	srv, _, call := mailTestAPI(t)
	code, body := call("POST", "/api/mail/send", `{"uid":1000001,"text":"test","items":[{"item_id":"保存；删除","qty":1},{"item_id":"关闭","qty":1}]}`)
	if code != 400 {
		t.Fatalf("HTTP %d: %s", code, body)
	}
	var response struct {
		Error    string   `json:"error"`
		Messages []string `json:"error_messages"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Messages) != 2 || response.Messages[0] != "附件 保存；删除 物品不存在" || response.Messages[1] != "附件 关闭 物品不存在" {
		t.Fatalf("diagnostics lost raw item IDs or message boundaries: %s", body)
	}
	if want := response.Messages[0] + "；" + response.Messages[1]; response.Error != want {
		t.Fatalf("legacy error = %q, want %q", response.Error, want)
	}
	if queued(srv) {
		t.Fatal("invalid attachments were enqueued")
	}
}

func assertValidationMessage(t *testing.T, body []byte, key string) {
	t.Helper()
	var response struct {
		Key   string         `json:"error_key"`
		Vars  map[string]any `json:"error_vars"`
		Error string         `json:"error"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Key != key {
		t.Fatalf("key = %q, want %q; body: %s", response.Key, key, body)
	}
	if want := adminText("zh", key, response.Vars); response.Error != want {
		t.Fatalf("source error = %q, want %q", response.Error, want)
	}
	for _, lang := range []string{"en", "ru", "ja", "fr"} {
		text := adminText(lang, key, response.Vars)
		if text == response.Error || messageVariable.MatchString(text) {
			t.Errorf("%s: untranslated error: %s", lang, text)
		}
	}
}
