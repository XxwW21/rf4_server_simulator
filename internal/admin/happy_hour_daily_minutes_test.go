package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

// 欢乐时光每日时长是数值型参数，只接受 1~1440 的整数分钟；
// 其他值必须 400，避免后台把 0 或超大值写进全服配置。
func TestHappyHourDailyMinutesValidation(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "happy-minutes"); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Admin{JWTSecret: "happy-minutes"}, db, logging.Discard(), WebFS())
	call := func(path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, r)
		return w
	}
	var login struct {
		Token string `json:"token"`
	}
	w := call("/api/login", "", `{"username":"admin","password":"happy-minutes"}`)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &login) != nil || login.Token == "" {
		t.Fatalf("login=%s", w.Body)
	}
	set := func(value string) int {
		return call("/api/tunables", login.Token,
			`{"key":"happy_hour_daily_minutes","value":"`+value+`"}`).Code
	}
	for _, bad := range []string{"0", "1441", "-1", "abc", ""} {
		if got := set(bad); got != http.StatusBadRequest {
			t.Fatalf("happy_hour_daily_minutes=%q code=%d, want 400", bad, got)
		}
	}
	for _, ok := range []string{"1", "60", "1440"} {
		if got := set(ok); got != http.StatusOK {
			t.Fatalf("happy_hour_daily_minutes=%q code=%d, want 200", ok, got)
		}
	}
	if v, found, err := db.TunableGet(ctx, "happy_hour_daily_minutes"); err != nil || !found || v != "1440" {
		t.Fatalf("saved value=%q found=%v err=%v", v, found, err)
	}
}
