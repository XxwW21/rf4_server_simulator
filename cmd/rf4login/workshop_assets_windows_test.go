//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkshopOverlayAppliesAndRestoresVerifiedResources(t *testing.T) {
	dir := t.TempDir()
	backup := filepath.Join(dir, ".rf4-workshop-production-originals")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(dir, "rf4_x64.exe")
	if err := os.WriteFile(game, nil, 0600); err != nil {
		t.Fatal(err)
	}
	hash := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	var entries []workshopAssetEntry
	for name := range workshopResourcePaths {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		base, next := []byte("base "+name), []byte("native "+name)
		if err := os.WriteFile(path, base, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(backup, filepath.Base(path)), base, 0600); err != nil {
			t.Fatal(err)
		}
		w, err := archive.Create(name + ".data")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(next); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, workshopAssetEntry{Path: name, Before: hash(base), After: hash(next), Pieces: [][3]int64{{1, 0, int64(len(next))}}})
	}
	w, err := archive.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(w).Encode(entries); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	for _, restore := range []bool{false, false, true} {
		if err := updateWorkshopAssets(t.Context(), game, payload.Bytes(), restore); err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			want := e.After
			if restore {
				want = e.Before
			}
			got, err := workshopAssetDigest(t.Context(), filepath.Join(dir, filepath.FromSlash(e.Path)))
			if err != nil || got != want {
				t.Fatalf("%s restored=%v hash=%v error=%v", e.Path, restore, got, err)
			}
		}
	}
}
