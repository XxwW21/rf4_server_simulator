//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResourcePatchSelectsBaseline(t *testing.T) {
	const path = "rf4_x64_Data/level24"
	const original, previous, fixed = "stockgood", "goodold", "goodmaterial"
	hash := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	manifest := []amethystAsset{{
		Path: path, Before: hash(previous), After: hash(fixed),
		Pieces: [][3]int64{{0, 0, 4}, {1, 0, 8}},
		Alternatives: []resourcePatchBaseline{{
			Before: hash(original), Pieces: [][3]int64{{0, 5, 4}, {1, 0, 8}},
		}},
	}}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.Create("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(entry).Encode(manifest); err != nil {
		t.Fatal(err)
	}
	entry, err = writer.Create(path + ".data")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("material")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, before := range []string{original, previous, fixed, "unknown"} {
		t.Run(before, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			var changes int
			game := filepath.Join(dir, "JunctionTestFixture.exe")
			err := installLuckyJunction(t.Context(), game, archive.Bytes(), func(string) { changes++ })
			got, readErr := os.ReadFile(file)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if before == "unknown" {
				if !errors.Is(err, errResourceBaseMismatch) || string(got) != before || changes != 0 {
					t.Fatalf("unexpected base changed: %q, %v, %d", got, err, changes)
				}
				return
			}
			wantChanges := 1
			if before == fixed {
				wantChanges = 0
			}
			if err != nil || string(got) != fixed || changes != wantChanges {
				t.Fatalf("installed %q with %d changes: %v", got, changes, err)
			}
		})
	}
}
