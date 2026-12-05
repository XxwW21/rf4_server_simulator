package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rf4server/internal/config"
)

func TestDashboardWarningLanguage(t *testing.T) {
	s := &Server{cfg: config.Admin{Username: "admin", Password: config.DefaultAdminPassword, JWTSecret: "secret"}}
	for _, tc := range []struct {
		name, query, cookie, accept, want string
	}{
		{"query", "?lang=ru", "en", "en", "Панель управления использует стандартный пароль admin123"},
		{"cookie", "", "en", "ru", "The admin console still uses the default password admin123"},
		{"header", "", "", "ru-RU,ru;q=0.9", "Панель управления использует стандартный пароль admin123"},
		{"default", "", "", "", "管理后台仍使用默认密码 admin123"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/dashboard"+tc.query, nil)
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: "lang", Value: tc.cookie})
			}
			r.Header.Set("Accept-Language", tc.accept)
			w := httptest.NewRecorder()
			s.handleDashboard(w, r)
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			var warnings []string
			if err := json.Unmarshal(payload["warnings"], &warnings); err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 1 || !strings.HasPrefix(warnings[0], tc.want) {
				t.Fatalf("warnings = %v, want prefix %q", warnings, tc.want)
			}
			for _, key := range []string{"sessions", "players", "items", "audits", "tunables"} {
				if _, ok := payload[key]; ok {
					t.Errorf("anonymous response contains %s", key)
				}
			}
		})
	}
}
