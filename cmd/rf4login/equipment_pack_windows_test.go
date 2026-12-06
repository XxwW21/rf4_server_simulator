//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestEquipmentLauncherInstallsBundledAssets(t *testing.T) {
	launcher := os.Getenv("RF4_EQUIPMENT_RELEASE_EXE")
	original := os.Getenv("RF4_EQUIPMENT_BASE_GAME")
	if launcher == "" || original == "" {
		t.Skip("set RF4_EQUIPMENT_RELEASE_EXE and RF4_EQUIPMENT_BASE_GAME to validate the distributable")
	}
	dir := t.TempDir()
	var entries []equipmentFile
	if err := json.Unmarshal(equipmentPackManifest, &entries); err != nil {
		t.Fatal(err)
	}

	copyClientFile(t, filepath.Join(original, "GameAssembly.dll"), filepath.Join(dir, "GameAssembly.dll"))
	wantUpdates := 0
	for _, asset := range entries {
		relative := filepath.FromSlash(asset.Path)
		destination := filepath.Join(dir, relative)
		copyClientFile(t, filepath.Join(original, relative), destination)
		hash, err := fileSHA256(destination)
		if err != nil {
			t.Fatal(err)
		}
		if hash != asset.SHA256 {
			wantUpdates++
		}
	}
	if wantUpdates == 0 {
		t.Fatal("test source has already been updated")
	}
	calls := 0
	if err := updateEquipmentPack(t.Context(), dir, launcher, func(string) { calls++ }); err != nil {
		t.Fatal(err)
	}
	if calls != wantUpdates {
		t.Fatalf("installed %d resource files, want %d", calls, wantUpdates)
	}
	for _, asset := range entries {
		name := filepath.Join(dir, filepath.FromSlash(asset.Path))
		hash, err := fileSHA256(name)
		if err != nil || hash != asset.SHA256 {
			t.Fatalf("installed asset %s failed its checksum: %v", asset.Path, err)
		}
	}
	if err := updateEquipmentPack(t.Context(), dir, filepath.Join(dir, "archive-not-needed.exe"), func(string) {
		t.Fatal("repeat launch attempted extraction")
	}); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, ".rf4-pikachu-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("unexpected installation files left behind: %v, %v", files, err)
	}
}

func TestCombinedEquipmentLauncherInstallsAndKeepsAssets(t *testing.T) {
	launcher := os.Getenv("RF4_EQUIPMENT_RELEASE_EXE")
	original := os.Getenv("RF4_EQUIPMENT_BASE_GAME")
	patch := os.Getenv("RF4_AMETHYST_RELEASE_PATCH")
	if launcher == "" || original == "" || patch == "" {
		t.Skip("set RF4_EQUIPMENT_RELEASE_EXE, RF4_EQUIPMENT_BASE_GAME and RF4_AMETHYST_RELEASE_PATCH to validate the combined release")
	}
	dir := t.TempDir()
	gamePath := filepath.Join(dir, "rf4_x64.exe")
	for _, relative := range []string{"GameAssembly.dll", "rf4_x64_Data/Data/reels_beluga", "rf4_x64_Data/Data/rods_kingfisher"} {
		copyClientFile(t, filepath.Join(original, relative), filepath.Join(dir, relative))
	}
	payload, err := os.ReadFile(patch)
	if err != nil {
		t.Fatal(err)
	}
	var entries []equipmentFile
	if err := json.Unmarshal(equipmentPackManifest, &entries); err != nil {
		t.Fatal(err)
	}

	equipmentUpdates, amethystUpdates := 0, 0
	install := func() {
		t.Helper()
		if err := updateEquipmentPack(t.Context(), dir, launcher, func(string) { equipmentUpdates++ }); err != nil {
			t.Fatal(err)
		}
		if err := applyAmethystPack(t.Context(), gamePath, payload, func(string) { amethystUpdates++ }); err != nil {
			t.Fatal(err)
		}
	}
	install()
	if equipmentUpdates != len(entries) || amethystUpdates != 6 {
		t.Fatalf("first install wrote %d equipment and %d Amethyst files, want %d and 6", equipmentUpdates, amethystUpdates, len(entries))
	}
	for _, asset := range entries {
		expected := asset.SHA256
		if asset.AmethystSHA256 != "" {
			expected = asset.AmethystSHA256
		}
		hash, err := fileSHA256(filepath.Join(dir, asset.Path))
		if err != nil || hash != expected {
			t.Fatalf("installed asset %s failed its checksum: %v", asset.Path, err)
		}
	}
	install()
	if equipmentUpdates != len(entries) || amethystUpdates != 6 {
		t.Fatalf("repeat install unexpectedly rewrote resources: %d equipment and %d Amethyst writes", equipmentUpdates, amethystUpdates)
	}
}

func TestEquipmentInstallRollbackRestoresOriginals(t *testing.T) {
	dir := t.TempDir()
	tracks := []equipmentUpdate{
		{destination: filepath.Join(dir, "first"), staged: filepath.Join(dir, "first-new")},
		{destination: filepath.Join(dir, "second"), staged: filepath.Join(dir, "missing")},
	}
	for name, value := range map[string]string{
		tracks[0].destination: "first-original",
		tracks[0].staged:      "first-replacement",
		tracks[1].destination: "second-original",
	} {
		if err := os.WriteFile(name, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyEquipmentFile(&tracks[0], filepath.Join(dir, "first-backup")); err != nil {
		t.Fatal(err)
	}
	if err := applyEquipmentFile(&tracks[1], filepath.Join(dir, "second-backup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("install with missing staging file did not fail as expected: %v", err)
	}
	if err := restoreEquipmentFiles(tracks); err != nil {
		t.Fatal(err)
	}
	for name, expected := range map[string]string{
		tracks[0].destination: "first-original",
		tracks[1].destination: "second-original",
	} {
		data, err := os.ReadFile(name)
		if err != nil || string(data) != expected {
			t.Fatalf("backup not restored for %s: %v", name, err)
		}
	}
}

func copyClientFile(t *testing.T, source, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	from, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	to, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(to, from)
	if err := errors.Join(err, to.Close()); err != nil {
		t.Fatal(err)
	}
}
