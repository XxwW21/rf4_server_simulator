package admin

import (
	"encoding/json"
	"net/http"
	"testing"

	"rf4server/internal/store"
)

func TestAdminLuckyJunctionConfig(t *testing.T) {
	server, db, token := newAccountAdmin(t)
	if code, _ := accountCall(t, server, "", http.MethodGet, "/api/lucky-junction", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous config read returned %d", code)
	}
	save := func(value string) (int, string) {
		t.Helper()
		data, err := json.Marshal(map[string]string{"key": store.LuckyJunctionTunable, "value": value})
		if err != nil {
			t.Fatal(err)
		}
		return accountCall(t, server, token, http.MethodPost, "/api/tunables", string(data))
	}
	if code, _ := save(`{"enabled":true,"prizes":[{"label":"空奖","silverMinor":0},{"label":"头奖","silverMinor":-1}]}`); code != http.StatusBadRequest {
		t.Fatalf("invalid amount returned %d", code)
	}
	if code, body := save(`{"enabled":true,"costMinor":750,"prizes":[{"label":" 小礼 ","silverMinor":0},{"label":"头奖","silverMinor":2000}]}`); code != http.StatusOK {
		t.Fatalf("save HTTP %d: %s", code, body)
	}
	code, body := accountCall(t, server, token, http.MethodGet, "/api/lucky-junction", "")
	var config store.LuckyJunctionConfig
	if err := json.Unmarshal([]byte(body), &config); code != http.StatusOK || err != nil || !config.Enabled ||
		len(config.Prizes) != 2 || config.Prizes[0].Label != "小礼" || config.Prizes[1].SilverMinor != 2000 {
		t.Fatalf("persisted config HTTP %d: %s (%v)", code, body, err)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &payload); err != nil || payload["costMinor"] != nil {
		t.Fatalf("legacy price must no longer be editable: %s (%v)", body, err)
	}
	if countAudit(t, db, "tunable") != 1 {
		t.Fatal("expected only the accepted change to be audited")
	}
	full := store.DefaultLuckyJunctionConfig()
	bodyBytes, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := save(string(bodyBytes)); code != http.StatusOK {
		t.Fatalf("saving all 24 prizes returned %d: %s", code, body)
	}
	full.Prizes = append(full.Prizes, full.Prizes[0])
	bodyBytes, err = json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := save(string(bodyBytes)); code != http.StatusBadRequest {
		t.Fatalf("saving a 25th prize returned %d: %s", code, body)
	}
}
