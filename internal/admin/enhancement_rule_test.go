package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"rf4server/internal/store"
)

func TestEnhancementRuleAdminRoundTrip(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	const path = "/api/enhancement-rule"
	for _, method := range []string{"GET", "POST"} {
		if code, _ := accountCall(t, s, "", method, path, "{}"); code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s returned %d", method, code)
		}
	}
	read := func() store.EnhancementRule {
		t.Helper()
		code, response := accountCall(t, s, token, "GET", path, "")
		var rule store.EnhancementRule
		if code != http.StatusOK || json.Unmarshal([]byte(response), &rule) != nil {
			t.Fatalf("GET: %d %s", code, response)
		}
		return rule
	}
	checkPost := func(payload string, want int) {
		t.Helper()
		if code, response := accountCall(t, s, token, "POST", path, payload); code != want {
			t.Fatalf("%s: %d %s (want %d)", payload, code, response, want)
		}
	}
	want := store.EnhancementRule{TargetLevel: 1, Stones: 3, SilverCents: 10000, SuccessPercent: 70, FailureWearPercent: 5}
	if got := read(); got != want {
		t.Fatalf("fresh default: %+v", got)
	}
	for _, payload := range []string{
		`{"targetLevel":11,"stones":3,"silverCents":10000,"successPercent":70,"failureWearPercent":5}`,
		`{"targetLevel":0,"stones":3,"silverCents":10000,"successPercent":70,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":0,"silverCents":10000,"successPercent":70,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":3,"silverCents":0,"successPercent":70,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":3,"silverCents":0.1,"successPercent":70,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":3,"silverCents":10000,"successPercent":101,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":3,"silverCents":10000,"successPercent":70,"failureWearPercent":0}`,
		`{"targetLevel":1,"stones":3,"silverCents":10000,"successPercent":70,"failureWearPercent":100}`,
		`{"targetLevel":1,"stones":3,"silverCents":10000,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":3,"silverCents":10000,"successPercent":null,"failureWearPercent":5}`,
		`{"targetLevel":1,"stones":3,"silverCents":10000,"successPercent":100}`,
	} {
		checkPost(payload, http.StatusBadRequest)
	}
	raw := `{"key":"` + store.EnhancementRuleTunable + `","value":"{}"}`
	if code, _ := accountCall(t, s, token, "POST", "/api/tunables", raw); code != http.StatusBadRequest {
		t.Fatalf("raw tunable write: %d", code)
	}
	if got := read(); got != want {
		t.Fatalf("invalid edit changed rule: %+v", got)
	}
	for _, chance := range []int{0, 100} {
		want.SuccessPercent = chance
		want.SilverCents = 15025
		want.Stones = 7
		if chance == 100 {
			want.FailureWearPercent = 0
		}
		payload, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		checkPost(string(payload), http.StatusOK)
		if got := read(); got != want {
			t.Fatalf("saved rule: %+v, want %+v", got, want)
		}
		tx, err := db.SQL.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := store.GetEnhancementRuleTx(t.Context(), tx, 1)
		tx.Rollback()
		if err != nil || got != want {
			t.Fatalf("transaction read: %+v, %v", got, err)
		}
	}
	if _, err := db.SQL.Exec("CREATE TRIGGER fail_rule_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(FAIL,'test'); END"); err != nil {
		t.Fatal(err)
	}
	checkPost(`{"targetLevel":1,"stones":9,"silverCents":300,"successPercent":50,"failureWearPercent":10}`, http.StatusInternalServerError)
	if got := read(); got != want {
		t.Fatalf("audit failure left a partial rule: %+v", got)
	}
}

func TestEnhancementRuleLevels(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	const one, all = "/api/enhancement-rule", "/api/enhancement-rules"
	const baseKey = "equipment_enhancement_level_"
	const legacy = `{"targetLevel":1,"stones":9,"silverCents":10025,"successPercent":81,"failureWearPercent":12}`
	// An already configured +1 must survive the expansion.
	if err := db.TunableSet(t.Context(), store.EnhancementRuleTunable, legacy, "previous-admin"); err != nil {
		t.Fatal(err)
	}
	check := func(method, path, payload string, status int) string {
		t.Helper()
		code, response := accountCall(t, s, token, method, path, payload)
		if code != status {
			t.Fatalf("%s %s: %d %s (want %d)", method, path, code, response, status)
		}
		return response
	}
	read := func(path string) store.EnhancementRule {
		t.Helper()
		var rule store.EnhancementRule
		if err := json.Unmarshal([]byte(check("GET", path, "", 200)), &rule); err != nil {
			t.Fatal(err)
		}
		return rule
	}
	schedule := func() []store.EnhancementRule {
		t.Helper()
		var rules []store.EnhancementRule
		raw := check("GET", all, "", 200)
		if err := json.Unmarshal([]byte(raw), &rules); err != nil || len(rules) != 10 {
			t.Fatalf("schedule: %s (%v)", raw, err)
		}
		return rules
	}
	if code, _ := accountCall(t, s, "", "GET", all, ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous schedule: %d", code)
	}
	rules := schedule()
	var previous store.EnhancementRule
	if err := json.Unmarshal([]byte(legacy), &previous); err != nil {
		t.Fatal(err)
	}
	if rules[0] != previous || read(one) != previous {
		t.Fatalf("lost previous +1 rule: %+v", rules[0])
	}
	for n := 1; n <= 10; n++ {
		if got := read(fmt.Sprintf("%s?targetLevel=%d", one, n)); got != rules[n-1] {
			t.Fatalf("+%d default/schedule: %+v %+v", n, got, rules[n-1])
		}
		check("POST", "/api/tunables", fmt.Sprintf(`{"key":"%s%d","value":"{}"}`, baseKey, n), 400)
	}
	if rules[1].Stones != 10 || rules[1].SilverCents != 1_000_000 || rules[1].SuccessPercent != 90 ||
		rules[9].Stones != 90 || rules[9].SilverCents != 70_000_000 || rules[9].SuccessPercent != 10 {
		t.Fatalf("bad prices or odds at the ends of the schedule: +2 %+v, +10 %+v", rules[1], rules[9])
	}
	for _, q := range []string{"0", "11", "no", "2.5", "", "2&targetLevel=3"} {
		check("GET", one+"?targetLevel="+q, "", 400)
	}
	custom := store.EnhancementRule{TargetLevel: 10, Stones: 23, SilverCents: 1234567, SuccessPercent: 0, FailureWearPercent: 9}
	raw, err := json.Marshal(custom)
	if err != nil {
		t.Fatal(err)
	}
	check("POST", one+"?targetLevel=9", string(raw), 400)
	check("POST", one, string(raw), 200)
	after := schedule()
	rules[9] = custom
	for i := range rules {
		if after[i] != rules[i] {
			t.Fatalf("edit affected +%d: %+v want %+v", i+1, after[i], rules[i])
		}
	}
	if got := read(one + "?targetLevel=10"); got != custom {
		t.Fatalf("read +10: %+v", got)
	}
	for _, level := range []int{-1, 0, 11} {
		if _, err := db.GetEnhancementRule(t.Context(), level); err == nil {
			t.Fatalf("store accepted level %d", level)
		}
	}
	if err := db.TunableSet(t.Context(), baseKey+"10", legacy, "corrupt-fixture"); err != nil {
		t.Fatal(err)
	}
	check("GET", one+"?targetLevel=10", "", 500)
}
