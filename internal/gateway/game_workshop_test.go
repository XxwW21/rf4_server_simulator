package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/store"
)

func TestWorkshopForwardingRequiresTLSAndLauncherSession(t *testing.T) {
	secret := strings.Repeat("a", 64)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/game-workshop/quote" || r.Header.Get(store.GameStoreSessionHeader) != secret {
			t.Errorf("unexpected internal request: %s", r.URL.Path)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"title":"无法强化","detail":"请维修"}`))
	}))
	defer upstream.Close()
	s := &LoginServer{cfg: config.Gateway{NativeGameLogin: true}}
	if err := s.SetWorkshopUpstream("192.0.2.1:9502"); err == nil {
		t.Fatal("non-local workshop endpoint accepted")
	}
	if err := s.SetWorkshopUpstream(strings.TrimPrefix(upstream.URL, "http://")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		url, key string
		status   int
	}{
		{"http://example.test/game-workshop/quote", secret, http.StatusUnauthorized},
		{"https://example.test/game-workshop/quote", "", http.StatusUnauthorized},
		{"https://example.test/game-workshop/other", secret, http.StatusNotFound},
		{"https://example.test/game-workshop/quote", secret, http.StatusConflict},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader("{}"))
		r.Header.Set(store.GameStoreSessionHeader, tc.key)
		w := httptest.NewRecorder()
		s.workshop.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s got %d, want %d: %s", tc.url, w.Code, tc.status, w.Body.String())
		}
	}
}
