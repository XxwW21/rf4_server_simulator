package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/launcherauth"
)

func TestAccountGrantsShareQuotaAndBrowserGrantIsSingleUse(t *testing.T) {
	root := t.TempDir()
	launcher := "/launchers/rf4start-v1.3.11.exe"
	if err := os.Mkdir(filepath.Join(root, "launchers"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/manifest.json", launcher} {
		if err := os.WriteFile(filepath.Join(root, p), []byte("12345"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	db, err := openDB(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h := &downloadServer{files: files, db: db, verifyKey: pub, origin: "files.test", limits: budgets{10, 100, 100},
		rate: 100 << 20, slots: make(chan struct{}, 2), clients: make(map[string]int)}
	grant := func(kind, audience, path string, account int64, expires time.Time) string {
		t.Helper()
		id, _ := launcherauth.RandomID()
		token, err := launcherauth.Seal(key, launcherauth.Claims{Kind: kind, Audience: audience, Path: path,
			AccountID: account, ID: id, Until: expires.Unix()})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	try := func(method, path, token string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, "https://files.test"+path, strings.NewReader(url.Values{"ticket": {token}}.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
	}
	now := time.Now()
	browser := grant(launcherauth.Web, "files.test", launcher, 7, now.Add(time.Minute))
	firstDevice := grant(launcherauth.Files, "files.test", "", 7, now.Add(time.Minute))
	anotherDevice := grant(launcherauth.Files, "files.test", "", 7, now.Add(time.Minute))
	try("GET", launcher, firstDevice, 401)
	try("GET", "/manifest.json", browser, 401)
	try("GET", "/manifest.json", grant(launcherauth.Files, "evil.test", "", 7, now.Add(time.Minute)), 401)
	try("GET", "/manifest.json", grant(launcherauth.Files, "files.test", "", 7, now.Add(-time.Minute)), 401)
	try("POST", launcher, browser, 200)
	try("POST", launcher, browser, 401)
	try("GET", "/manifest.json", firstDevice, 200)
	try("GET", "/manifest.json", anotherDevice, 429)
	try("GET", "/manifest.json", grant(launcherauth.Files, "files.test", "", 8, now.Add(time.Minute)), 200)
}
