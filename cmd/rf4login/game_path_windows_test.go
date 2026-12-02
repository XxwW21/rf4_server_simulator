package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindGameExecutable(t *testing.T) {
	dir := t.TempDir()
	saved := filepath.Join(t.TempDir(), "rf4_x64.exe")
	if got := findGameExecutable(dir, saved); got != "" {
		t.Fatalf("found nonexistent game: %s", got)
	}
	gameDir := filepath.Join(dir, "Game")
	if err := os.Mkdir(gameDir, 0o700); err != nil {
		t.Fatal(err)
	}
	nearby := filepath.Join(gameDir, "rf4_x64.exe")
	if err := os.WriteFile(nearby, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := findGameExecutable(dir, saved); got != nearby {
		t.Fatalf("fallback path = %q, want %q", got, nearby)
	}
	if err := os.WriteFile(saved, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := findGameExecutable(dir, saved); got != saved {
		t.Fatalf("preferred path = %q, want %q", got, saved)
	}
}
