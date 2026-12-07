package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"rf4server/internal/componentupdate"
)

func TestDownloadAuthenticationAndPersistentQuota(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	dbPath := filepath.Join(t.TempDir(), "tickets.db")
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	now := time.Now()
	first, err := issue(db, "first", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	second, err := issue(db, "second", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	expired, err := issue(db, "expired", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	h := &downloadServer{files: files, db: db, limits: budgets{5, 20, 5}, rate: 100 << 20,
		slots: make(chan struct{}, 1), clients: make(map[string]int)}
	try := func(method, path, token, byteRange string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "https://files.test"+path, nil)
		if token != "" {
			r.SetBasicAuth("rf4", token)
		}
		r.Header.Set("Range", byteRange)
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		if want == 401 && w.Header().Get("WWW-Authenticate") != componentupdate.DownloadChallenge {
			t.Fatal("missing download challenge")
		}
	}
	const p = "/manifest.json"
	try("GET", p, "", "", 401)
	try("GET", p, expired, "", 401)
	try("GET", "/blobs/%2e%2e/manifest.json", first, "", 404)
	try("GET", p+"?token=unused", first, "", 404)
	try("HEAD", p, first, "", 200)
	try("GET", p, first, "bytes=0-1", 416)
	try("GET", p, first, "", 200)
	try("GET", p, first, "", 429)
	db.Close()
	db, err = openDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	h.db = db
	try("GET", p, second, "", 429)
	if _, err := db.Exec("DELETE FROM ticket WHERE label='second'"); err != nil {
		t.Fatal(err)
	}
	try("HEAD", p, second, "", 401)
}
