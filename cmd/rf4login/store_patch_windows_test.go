//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStoreCheckoutRequiresNativeConfirmation(t *testing.T) {
	var purchases atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/game-store/quote":
			_, _ = w.Write([]byte(`{"name":"3 天会员","currency":"金币","priceMinor":300}`))
		case "/game-store/purchase":
			var order struct {
				SKU       string `json:"sku"`
				Quantity  int    `json:"quantityHundredths"`
				Price     int    `json:"priceMinor"`
				RequestID string `json:"requestId"`
			}
			if err := json.NewDecoder(r.Body).Decode(&order); err != nil ||
				order.SKU != "rf4.premium.3d" || order.Quantity != 100 || order.Price != 300 || order.RequestID == "" {
				http.Error(w, "unexpected order", http.StatusBadRequest)
				return
			}
			purchases.Add(1)
			_, _ = w.Write([]byte("{}"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	bridge := &storeBridge{client: upstream.Client(), upstream: strings.TrimPrefix(upstream.URL, "https://")}
	for _, confirmed := range []bool{false, true} {
		launcher, game := net.Pipe()
		_ = game.SetDeadline(time.Now().Add(3 * time.Second))
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			defer launcher.Close()
			bridge.confirmAndBuy(t.Context(), launcher, bufio.NewReader(launcher), "rf4.premium.3d", 100)
		}()
		messages := json.NewDecoder(game)
		var quote storeDialogMessage
		if err := messages.Decode(&quote); err != nil || !quote.Confirm || !strings.Contains(quote.Detail, "3.00 金币") || purchases.Load() != 0 {
			_ = game.Close()
			t.Fatalf("quote should wait for game confirmation: %+v, %v", quote, err)
		}
		if confirmed {
			if _, err := game.Write([]byte("yes\n")); err != nil {
				_ = game.Close()
				t.Fatal(err)
			}
			var receipt storeDialogMessage
			if err := messages.Decode(&receipt); err != nil || receipt.Title != "购买成功" || receipt.Confirm {
				_ = game.Close()
				t.Fatalf("native confirmation should produce a receipt: %+v, %v", receipt, err)
			}
		}
		_ = game.Close()
		<-exited
	}
	if got := purchases.Load(); got != 1 {
		t.Fatalf("expected one purchase after Yes, got %d", got)
	}
}

func TestInstallStorePatchFileReusesAndRepairs(t *testing.T) {
	dir := t.TempDir()
	const name = "store_patch.js"
	path := filepath.Join(dir, name)
	contents := []byte("packaged store patch")
	if err := installStorePatchFile(dir, name, contents); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := installStorePatchFile(dir, name, contents); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("matching patch should be reused: %v %v", info, err)
	}
	if err := os.WriteFile(path, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installStorePatchFile(dir, name, contents); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != string(contents) {
		t.Fatalf("repair did not restore packaged content: %q %v", saved, err)
	}
}
