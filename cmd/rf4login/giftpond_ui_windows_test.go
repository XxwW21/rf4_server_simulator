//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGiftPondNativeUIPrompt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "ready.json"),
		[]byte(`{"ready":true}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	ui := &giftPondNativeUI{controlDir: dir, done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	result := make(chan string, 1)
	errs := make(chan error, 1)
	go func() {
		currency, err := ui.prompt(ctx, "request-1", 100000, 5)
		result <- currency
		errs <- err
	}()

	controlPath := filepath.Join(dir, "control.json")
	deadline := time.Now().Add(2 * time.Second)
	for {
		raw, err := os.ReadFile(controlPath)
		if err == nil {
			var command giftPondUICommand
			if json.Unmarshal(raw, &command) == nil &&
				command.Show &&
				command.RequestID == "request-1" &&
				command.Silver == 100000 &&
				command.Gold == 5 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("control.json was not written")
		}
		time.Sleep(10 * time.Millisecond)
	}

	raw, _ := json.Marshal(giftPondUIChoice{
		RequestID: "request-1",
		Currency:  "gold",
	})
	if err := os.WriteFile(filepath.Join(dir, "choice.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got != "gold" {
		t.Fatalf("currency=%q, want gold", got)
	}
	if err := <-errs; err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if _, err := os.Stat(controlPath); !os.IsNotExist(err) {
		t.Fatalf("control.json should be removed after selection")
	}
}

func TestGiftPondNativeUIRequiresReadySignal(t *testing.T) {
	ui := &giftPondNativeUI{
		controlDir: t.TempDir(),
		done:       make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := ui.prompt(ctx, "request-1", 100000, 5); !errors.Is(err, errGiftPondUIUnavailable) {
		t.Fatalf("err=%v, want unavailable", err)
	}
}

func TestGiftPondNativeUINotifyWritesFile(t *testing.T) {
	dir := t.TempDir()
	ui := &giftPondNativeUI{controlDir: dir, done: make(chan struct{})}
	if err := ui.notify("福袋，开出：银币 50"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	var notice giftPondUINotify
	if err := json.Unmarshal(raw, &notice); err != nil {
		t.Fatal(err)
	}
	if notice.ID == "" || notice.Text != "福袋，开出：银币 50" {
		t.Fatalf("unexpected notification: %+v", notice)
	}
}
