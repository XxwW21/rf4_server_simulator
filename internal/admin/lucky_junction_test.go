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
	const mixed = `{"enabled":true,"prizes":[{"label":"组合奖励","silverMinor":1200,"goldMinor":300,
		"items":[{"itemId":"wheel_rod","qty":2,"name":"伪造名称"}]},{"label":"未中奖","silverMinor":0}]}`
	if code, _ := save(mixed); code != http.StatusBadRequest {
		t.Fatalf("unknown reward item returned %d", code)
	}
	if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO item_def(numeric_id,item_id,category) VALUES(8001,'wheel_rod',4)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO item_catalog(item_id,name_zh) VALUES('wheel_rod','转盘测试竿')`); err != nil {
		t.Fatal(err)
	}
	if code, body := save(mixed); code != http.StatusOK {
		t.Fatalf("mixed prize save HTTP %d: %s", code, body)
	}
	code, body = accountCall(t, server, token, http.MethodGet, "/api/lucky-junction", "")
	if err := json.Unmarshal([]byte(body), &config); code != http.StatusOK || err != nil || len(config.Prizes) != 2 ||
		config.Prizes[0].GoldMinor != 300 || len(config.Prizes[0].Items) != 1 ||
		config.Prizes[0].Items[0].Name != "转盘测试竿" || config.Prizes[0].Items[0].Qty != 2 {
		t.Fatalf("mixed prize did not reload: %d %s (%v)", code, body, err)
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

	for _, invalid := range []string{
		`{"prizes":[{"label":"头奖","probabilityBps":4500},{"label":"未中奖","probabilityBps":5400}]}`,
		`{"prizes":[{"label":"头奖","probabilityBps":10000},{"label":"未中奖"}]}`,
		`{"prizes":[{"label":"头奖","probabilityBps":-1},{"label":"未中奖","probabilityBps":10001}]}`,
	} {
		if code, body := save(invalid); code != http.StatusBadRequest {
			t.Fatalf("invalid probability accepted: %d %s", code, body)
		}
	}
	const weighted = `{"prizes":[{"label":"头奖","probabilityBps":1250},{"label":"小奖","probabilityBps":0},
		{"label":"未中奖","probabilityBps":8750}]}`
	if code, body := save(weighted); code != http.StatusOK {
		t.Fatalf("custom odds rejected: %d %s", code, body)
	}
	code, body = accountCall(t, server, token, http.MethodGet, "/api/lucky-junction", "")
	if err := json.Unmarshal([]byte(body), &config); code != http.StatusOK || err != nil || len(config.Prizes) != 3 {
		t.Fatalf("reload failed: %d %s (%v)", code, body, err)
	}
	for i, want := range []int{1250, 0, 8750} {
		if got := config.Prizes[i].ProbabilityBps; got == nil || *got != want {
			t.Fatalf("prize %d probability = %v, want %d bps", i, got, want)
		}
	}
}
