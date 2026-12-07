package gateway

import (
	"encoding/json"
	"net/http"

	"rf4server/internal/componentupdate"
)

func serveLauncherUpdateSource(w http.ResponseWriter, r *http.Request, manifestURL string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil || manifestURL == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(componentupdate.Source{ManifestURL: manifestURL})
}
