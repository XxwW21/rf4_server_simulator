package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestGiftPondRejectsCorruptBundleBeforeChangingGame(t *testing.T) {
	game, bundle := t.TempDir(), t.TempDir()
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	files := []pondFile{{"one", hash("original"), hash("patch")}, {"two", hash("original"), hash("patch")}}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(game, f.path), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bundle, "one"), []byte("patch"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "two"), []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := syncPondFiles(game, bundle, files, true); err == nil {
		t.Fatal("expected corrupt patch to be rejected")
	}
	for _, f := range files {
		if got, err := pondHash(filepath.Join(game, f.path)); err != nil || got != f.original {
			t.Fatalf("%s changed: %s, %v", f.path, got, err)
		}
	}
}

func TestGiftPondPatchRoundTrip(t *testing.T) {
	game, bundle := t.TempDir(), t.TempDir()
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	files := []pondFile{{"one", hash("original"), hash("patch")}, {"two", hash("old"), hash("new")}}
	for i, f := range files {
		os.WriteFile(filepath.Join(game, f.path), []byte([]string{"original", "old"}[i]), 0600)
		os.WriteFile(filepath.Join(bundle, f.path), []byte([]string{"patch", "new"}[i]), 0600)
	}
	for _, enabled := range []bool{true, true, false, false} {
		if err := syncPondFiles(game, bundle, files, enabled); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			want := f.original
			if enabled {
				want = f.patched
			}
			if got, err := pondHash(filepath.Join(game, f.path)); err != nil || got != want {
				t.Fatalf("%s: %s, %v", f.path, got, err)
			}
		}
	}
}

func TestGiftPondMigratesPreviousPatchedResources(t *testing.T) {
	game, bundle := t.TempDir(), t.TempDir()
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	const path = "rf4_x64_Data/resources.assets"
	f := pondFile{path, hash("original"), hash("new-patch")}
	oldPatch := hash("old-patch")
	pondPreviousPatched[path] = []string{oldPatch}
	t.Cleanup(func() { delete(pondPreviousPatched, path) })

	live := filepath.Join(game, path)
	if err := os.MkdirAll(filepath.Dir(live), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte("old-patch"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live+".rf4login-original", []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(bundle, path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, path), []byte("new-patch"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := syncPondFiles(game, bundle, []pondFile{f}, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := pondHash(live); got != f.patched {
		t.Fatalf("live=%s, want new patch", got)
	}
	if err := syncPondFiles(game, bundle, []pondFile{f}, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := pondHash(live); got != f.original {
		t.Fatalf("live=%s, want original", got)
	}
}

func TestAwaitPondConsentUsesDialogResult(t *testing.T) {
	for _, answer := range []bool{true, false} {
		var show func()
		queued := make(chan struct{})
		done := make(chan bool, 1)
		go func() {
			done <- awaitPondConsent(func(f func()) { show = f; close(queued) }, func() bool { return answer })
		}()
		<-queued
		show()
		if got := <-done; got != answer {
			t.Fatalf("dialog returned %v, launcher used %v", answer, got)
		}
	}
}
