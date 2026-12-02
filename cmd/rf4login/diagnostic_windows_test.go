//go:build windows && rf4logindiag

package main

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiagnosticLogsMetadataAndPreservesRequest(t *testing.T) {
	const body = `{"username":"fixture-user","password":"fixture-secret"}`
	const path = "/lv54/https://api.rf4game.ru/login.php"
	var output bytes.Buffer
	handler := observeDiagnosticRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded, err := io.ReadAll(r.Body)
		if err != nil || string(forwarded) != body || r.URL.Path != path ||
			r.URL.RawQuery != "token=fixture-token" || r.RemoteAddr != "203.0.113.20:5000" {
			t.Fatal("diagnostic wrapper changed the request or bypassed the unbound test address")
		}
		w.WriteHeader(http.StatusForbidden)
	}), log.New(&output, "", 0))
	req := httptest.NewRequest(http.MethodPost, path+"?token=fixture-token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden ||
		!strings.Contains(output.String(), "route=/lv54/login.php") ||
		!strings.Contains(output.String(), "fields=[password username] status=403") ||
		strings.Contains(output.String(), "fixture-") {
		t.Fatalf("unexpected diagnostic result: %s", output.String())
	}
}
