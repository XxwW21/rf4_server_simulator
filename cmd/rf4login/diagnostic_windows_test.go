//go:build windows && rf4logindiag

package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/config"
	"rf4server/internal/gateway"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestDiagnosticGameLoginOpensSession(t *testing.T) {
	dir := t.TempDir()
	staticPath, err := filepath.Abs("../../server_data/static.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenWithStatic(filepath.Join(dir, "player.db"), staticPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(diagnosticFixtureGameCredential()), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	account, err := db.CreateAccount(t.Context(), diagnosticFixtureUser, string(hash))
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Gateway{
		LoginDomain: loginDomains[0], RequireAccount: true, TokenTTL: 1,
		AdvertiseHost: "127.0.0.1", Region: "CN",
		CertFile: filepath.Join(dir, "server.crt"), KeyFile: filepath.Join(dir, "server.key"),
		UseridMapFile: filepath.Join(dir, "ip-uids.json"),
	}
	if err := gateway.EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain, nil); err != nil {
		t.Fatal(err)
	}
	logs := &diagnosticTestLog{session: make(chan struct{}, 1)}
	report := log.New(logs, "", 0)
	logger := logging.Discard()
	storage := gateway.NewSQLiteStore(db, logger)
	address, stop, err := startDiagnosticGame(db, storage, cfg, account.Userid, report)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AdvertisePort, err = strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	login, err := gateway.NewLoginServer(cfg, storage, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := observeDiagnosticRequests(adaptDiagnosticLogin(login.DiagnosticHandler(), report), report)
	query := url.Values{"login": {diagnosticFixtureUser}, "password": {diagnosticFixtureGameCredential()}}
	req := httptest.NewRequest(http.MethodGet, "https://api.rf4game.ru/login.php?"+query.Encode(), nil)
	req.TLS = &tls.ConnectionState{}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	var reply struct {
		Token string `xml:"token"`
		User  int64  `xml:"userid"`
		Port  int    `xml:"port"`
	}
	if res.Code != http.StatusOK || xml.Unmarshal(res.Body.Bytes(), &reply) != nil ||
		reply.Token == "" || reply.User != account.Userid || reply.Port != cfg.AdvertisePort {
		t.Fatalf("unexpected game login response status %d", res.Code)
	}

	conn, err := net.DialTimeout("tcp", address, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	auth := append([]byte{proto.AuthMagic, 0}, proto.PackU32(uint32(len(reply.Token)))...)
	if _, err := conn.Write(append(auth, reply.Token...)); err != nil {
		t.Fatal(err)
	}
	greeting := make([]byte, len(gateway.GreetingUUID))
	if _, err := io.ReadFull(conn, greeting); err != nil || string(greeting) != gateway.GreetingUUID {
		t.Fatalf("realtime greeting: %v", err)
	}
	if _, err := conn.Write(proto.BuildFrame(0, 1, []byte("<hermes></hermes>"))); err != nil {
		t.Fatal(err)
	}
	select {
	case <-logs.session:
	case <-time.After(5 * time.Second):
		t.Fatal("realtime connection did not open a gameserver session")
	}
}

type diagnosticTestLog struct{ session chan struct{} }

func (l *diagnosticTestLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("realtime=game_session_open")) {
		l.session <- struct{}{}
	}
	return len(p), nil
}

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
