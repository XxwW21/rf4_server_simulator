//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"rf4server/internal/componentupdate"
)

const launcherFixtureEnv = "RF4_TEST_LAUNCHER_SELF_UPDATE"

func TestMain(m *testing.M) {
	dir := os.Getenv(launcherFixtureEnv)
	if dir != "" && len(os.Args) > 1 {
		var err error
		embeddedComponentPublicKey = os.Getenv("RF4_TEST_LAUNCHER_PUBLIC_KEY")
		switch os.Args[1] {
		case "--stage-test-launcher":
			err = stageTestLauncher(dir)
		case installLauncherArg:
			err = installLauncherUpgrade(os.Args[2:])
		case resumeLauncherArg, skipLauncherUpdateArg:
			err = os.WriteFile(filepath.Join(dir, "restarted"), []byte(os.Args[1]), 0o600)
		default:
			err = errors.New("unexpected launcher test flag")
		}
		if err != nil {
			_ = os.WriteFile(filepath.Join(dir, "fixture-error"), []byte(err.Error()), 0o600)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func stageTestLauncher(dir string) error {
	target, err := os.Executable()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "offer.json"))
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(embeddedComponentPublicKey)
	if err != nil {
		return err
	}
	release, err := componentupdate.VerifyLauncherUpgrade(raw, key, supportedEquipmentAssembly, currentLauncherVersion())
	if err != nil {
		return err
	}
	payload, err := os.ReadFile(filepath.Join(dir, "payload.bin"))
	if err != nil {
		return err
	}
	oldHash, err := fileSHA256(target)
	if err != nil {
		return err
	}
	lock, err := windows.CreateMutex(nil, false, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)
	update := componentupdate.LauncherUpgrade{Launcher: release, Envelope: raw,
		Download: func(root *os.Root, name string) error { return root.WriteFile(name, payload, 0o600) }}
	if err := prepareLauncherUpgrade(context.Background(), target, lock, update); err != nil {
		return fmt.Errorf("stage: %w", err)
	}
	if before, err := fileSHA256(target); err != nil || before != oldHash {
		return errors.New("launcher was replaced while the original process was active")
	}
	return nil
}

func TestLauncherSelfUpdateWindowsHandoff(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	// A portable executable may include a file overlay. This makes the signed
	// candidate a different file while retaining the real Windows entry point.
	newExe := append(append([]byte{}, old...), 0x23, 0x5a)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sha := sha256.Sum256(newExe)
	newHash := hex.EncodeToString(sha[:])
	oldSum := sha256.Sum256(old)
	oldHash := hex.EncodeToString(oldSum[:])
	artifact := componentupdate.Artifact{SHA256: strings.Repeat("a", 64), Size: 16}
	manifest := componentupdate.Manifest{
		Schema: 1, Revision: 2, Assembly: supportedEquipmentAssembly, Expires: time.Now().Add(time.Hour),
		Components: []componentupdate.Component{{ID: "gear", SHA256: artifact.SHA256, Size: 16, Full: artifact}},
		Launcher:   &componentupdate.Launcher{Version: "v1.3.20", SHA256: newHash, Size: int64(len(newExe)), Full: artifact},
	}
	offer, err := componentupdate.Sign(manifest, private)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		file     []byte
		restart  string
		lockFile bool
	}{
		{"restart from original name", newExe, resumeLauncherArg, false},
		{"recover if Windows prevents replacement", newExe, skipLauncherUpdateArg, true},
		{"reject changed bytes", append(append([]byte{}, old...), 0x21, 0x59), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "rf4start-test.exe")
			for name, data := range map[string][]byte{"rf4start-test.exe": old, "offer.json": offer, "payload.bin": tc.file} {
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.lockFile {
				path := windows.StringToUTF16Ptr(target)
				holder, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ,
					nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(holder)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, target, "--stage-test-launcher")
			child.Env = append(os.Environ(), launcherFixtureEnv+"="+dir,
				"RF4_TEST_LAUNCHER_PUBLIC_KEY="+base64.StdEncoding.EncodeToString(public))
			if err := child.Run(); (err == nil) != (tc.restart != "") {
				failure, _ := os.ReadFile(filepath.Join(dir, "fixture-error"))
				t.Fatalf("unexpected staging outcome %v: %s", err, failure)
			}
			if tc.restart != "" {
				for {
					restarted, err := os.ReadFile(filepath.Join(dir, "restarted"))
					if err == nil {
						if string(restarted) != tc.restart {
							t.Fatalf("unexpected restart type: %s", restarted)
						}
						break
					}
					select {
					case <-ctx.Done():
						failure, _ := os.ReadFile(filepath.Join(dir, "fixture-error"))
						t.Fatalf("launcher did not restart: %s", failure)
					case <-time.After(30 * time.Millisecond):
					}
				}
			}
			got, err := fileSHA256(target)
			want := oldHash
			if tc.restart == resumeLauncherArg {
				want = newHash
			}
			if err != nil || got != want {
				t.Fatalf("installed file hash = %s, want %s (%v)", got, want, err)
			}
		})
	}
}
