//go:build windows && rf4logindiag

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDiagnosticGameLoginRequiresSuccessfulPortalCheck(t *testing.T) {
	var logs bytes.Buffer
	issued := 0
	handler := adaptDiagnosticLogin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/portal/api/account/session" {
			var body map[string]string
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil ||
				body["username"] != diagnosticFixtureUser || r.RemoteAddr != "203.0.113.20:5000" {
				t.Fatal("game credentials were not presented to Portal")
			}
			if body["password"] != diagnosticFixtureGameCredential() {
				w.WriteHeader(http.StatusUnauthorized)
			}
			return
		}
		if r.URL.Query().Has("login") || r.URL.Query().Has("password") || r.URL.Query().Get("region") != "CN" {
			t.Fatal("gateway must receive the original game route without credentials")
		}
		issued++
	}), log.New(&logs, "", 0))
	for _, tc := range []struct {
		password string
		status   int
	}{{strings.Repeat("0", 40), 401}, {diagnosticFixtureGameCredential(), 200},
		{strings.Repeat("0", 40), 401}, {diagnosticFixturePassword, 401}} {
		query := url.Values{"login": {diagnosticFixtureUser}, "password": {tc.password}, "region": {"CN"}}
		req := httptest.NewRequest(http.MethodGet, "/login.php?"+query.Encode(), nil)
		req.RemoteAddr = "203.0.113.20:5000"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.status {
			t.Fatalf("status = %d, want %d", res.Code, tc.status)
		}
	}
	if issued != 1 || strings.Contains(logs.String(), diagnosticFixturePassword) || strings.Contains(logs.String(), "fixture-wrong") {
		t.Fatal("unexpected token issuance or credential value in logs")
	}
}

func TestDiagnosticLogsMetadataAndPreservesRequest(t *testing.T) {
	const body = `{"username":"fixture-user","password":"fixture-secret"}`
	const path = "/lv54/https://api.rf4game.ru/login.php"
	var output bytes.Buffer
	handler := observeDiagnosticRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded, err := io.ReadAll(r.Body)
		if err != nil || string(forwarded) != body || r.URL.Path != path ||
			r.URL.RawQuery != "token=fixture-token" || r.RemoteAddr != "203.0.113.20:5000" ||
			r.Header.Get("Authorization") != "Bearer fixture-authorization" ||
			r.Header.Get("Cookie") != "sid=fixture-cookie" {
			t.Fatal("diagnostic wrapper changed the request or bypassed the unbound test address")
		}
		w.WriteHeader(http.StatusForbidden)
	}), log.New(&output, "", 0))
	req := httptest.NewRequest(http.MethodPost, path+"?token=fixture-token", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer fixture-authorization")
	req.Header.Set("Cookie", "sid=fixture-cookie")
	req.Header.Set("X-Login-Proof", "fixture-proof")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden ||
		!strings.Contains(output.String(), "route=/lv54/login.php") ||
		!strings.Contains(output.String(), "fields=[password username] query=[token]") ||
		!strings.Contains(output.String(), "headers=[Authorization Content-Type Cookie X-Login-Proof]") ||
		!strings.Contains(output.String(), "authorization=bearer cookie=true status=403") ||
		strings.Contains(output.String(), "fixture-") {
		t.Fatalf("unexpected diagnostic result: %s", output.String())
	}
}
