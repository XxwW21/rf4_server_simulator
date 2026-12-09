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
	if code, _ := save(`{"enabled":true,"costMinor":-1,"prizes":[{"label":"空奖","silverMinor":0},{"label":"头奖","silverMinor":10}]}`); code != http.StatusBadRequest {
		t.Fatalf("invalid amount returned %d", code)
	}
	if code, body := save(`{"enabled":true,"costMinor":750,"prizes":[{"label":" 小礼 ","silverMinor":0},{"label":"头奖","silverMinor":2000}]}`); code != http.StatusOK {
		t.Fatalf("save HTTP %d: %s", code, body)
	}
	code, body := accountCall(t, server, token, http.MethodGet, "/api/lucky-junction", "")
	var config store.LuckyJunctionConfig
	if err := json.Unmarshal([]byte(body), &config); code != http.StatusOK || err != nil || !config.Enabled ||
		config.CostMinor != 750 || len(config.Prizes) != 2 || config.Prizes[0].Label != "小礼" || config.Prizes[1].SilverMinor != 2000 {
		t.Fatalf("persisted config HTTP %d: %s (%v)", code, body, err)
	}
	if countAudit(t, db, "tunable") != 1 {
		t.Fatal("expected only the accepted change to be audited")
	}
}
