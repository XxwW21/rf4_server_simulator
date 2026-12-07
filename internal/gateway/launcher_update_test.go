package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"rf4server/internal/componentupdate"
)

func TestLauncherUpdateDiscovery(t *testing.T) {
	const manifest = "https://cdn.example.test/updates/manifest.json"
	for _, test := range []struct {
		url, method, configured string
		status                  int
	}{
		{"https://game.test", http.MethodGet, manifest, http.StatusOK},
		{"https://game.test", http.MethodGet, "", http.StatusNotFound},
		{"http://game.test", http.MethodGet, manifest, http.StatusNotFound},
		{"https://game.test", http.MethodPost, manifest, http.StatusMethodNotAllowed},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(test.method, test.url+componentupdate.DiscoveryPath, nil)
		serveLauncherUpdateSource(w, r, test.configured)
		if w.Code != test.status {
			t.Fatalf("status=%d want %d", w.Code, test.status)
		}
		if w.Code == http.StatusOK {
			var source componentupdate.Source
			if err := json.Unmarshal(w.Body.Bytes(), &source); err != nil || source.ManifestURL != manifest {
				t.Fatalf("unexpected discovery body: %s", w.Body.String())
			}
		}
	}
}
