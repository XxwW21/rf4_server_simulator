package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/componentupdate"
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

func TestBrowserDownloadsFollowSignedLauncherRelease(t *testing.T) {
	dir := t.TempDir()
	const ticketPath = "/launchers/rf4start-v1.3.20.exe"
	const latestPath = "/launchers/rf4start-v1.3.28.exe"
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, strings.TrimPrefix(path, "/")), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "launchers"), 0700); err != nil {
		t.Fatal(err)
	}
	write(ticketPath, "original")
	write(latestPath, "released")
	files, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	db, err := openDB(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ticketPub, ticketKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	releasePub, releaseKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h := &downloadServer{files: files, db: db, verifyKey: ticketPub, releaseKey: releasePub,
		origin: "files.test", limits: budgets{10000, 10000, 10000},
		rate: 100 << 20, slots: make(chan struct{}, 2), clients: make(map[string]int)}
	grant := func() string {
		t.Helper()
		id, err := launcherauth.RandomID()
		if err != nil {
			t.Fatal(err)
		}
		token, err := launcherauth.Seal(ticketKey, launcherauth.Claims{Kind: launcherauth.Web,
			Audience: "files.test", Path: ticketPath, AccountID: 7, ID: id, Until: time.Now().Add(time.Minute).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	signed := func(revision uint64, version, content string, key ed25519.PrivateKey) string {
		t.Helper()
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		blob := componentupdate.Artifact{SHA256: digest, Size: int64(len(content))}
		raw, err := componentupdate.Sign(componentupdate.Manifest{Schema: 1, Revision: revision,
			Assembly: digest, Expires: time.Now().Add(time.Hour),
			Components: []componentupdate.Component{{ID: "patch/test.js", SHA256: digest, Size: blob.Size, Full: blob}},
			Launcher:   &componentupdate.Launcher{Version: version, SHA256: digest, Size: blob.Size, Full: blob}}, key)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	post := func(path, token string, status int, filename, content string) {
		t.Helper()
		r := httptest.NewRequest("POST", "https://files.test"+path, strings.NewReader(url.Values{"ticket": {token}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("POST %s returned %d, want %d: %s", path, w.Code, status, w.Body.String())
		}
		if status == 200 && (w.Body.String() != content ||
			w.Header().Get("Content-Disposition") != fmt.Sprintf("attachment; filename=%q", filename)) {
			t.Fatalf("unexpected browser download %q with headers %v", w.Body.String(), w.Header())
		}
	}
	old := signed(1, "v1.3.20", "original", releaseKey)
	next := signed(2, "v1.3.28", "released", releaseKey)
	write("manifest.json", old)
	post(ticketPath, grant(), 200, "rf4start-v1.3.20.exe", "original")
	write("manifest.json", next)
	token := grant()
	post(latestPath, token, 401, "", "")
	post(ticketPath, token, 200, "rf4start-v1.3.28.exe", "released")
	post(ticketPath, token, 401, "", "")

	token = grant()
	write("manifest.json", signed(3, "v1.3.28", "released", ticketKey))
	post(ticketPath, token, 503, "", "")
	write("manifest.json", next)
	write(latestPath, "modified")
	post(ticketPath, token, 503, "", "")
	write(latestPath, "released")
	post(ticketPath, token, 200, "rf4start-v1.3.28.exe", "released")

	basic, err := issue(db, "versioned test", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "https://files.test"+ticketPath, nil)
	r.SetBasicAuth("rf4", basic)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "original" {
		t.Fatalf("versioned download returned %d: %s", w.Code, w.Body.String())
	}
	write("manifest.json", signed(4, "v1.3.20", "original", releaseKey))
	post(ticketPath, grant(), 200, "rf4start-v1.3.20.exe", "original")
}
