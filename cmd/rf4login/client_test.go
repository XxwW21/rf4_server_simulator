package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeTestCA 把 httptest TLS 服务器的证书写成 PEM 文件，模拟随包分发的 ca.crt。
func writeTestCA(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPostAccountSession(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/portal/api/account/session" {
			t.Errorf("意外路径: %s", r.URL.Path)
		}
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("请求体非 JSON: %v", err)
		}
		if req.Username == "alice" && req.Password == "secret123" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"abc123","uid":1000042}`))
			return
		}
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":"账号或密码错误"}`))
	}))
	defer ts.Close()

	pool, err := LoadCAPool(writeTestCA(t, ts))
	if err != nil {
		t.Fatal(err)
	}
	server := strings.TrimPrefix(ts.URL, "https://")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	token, uid, err := PostAccountSession(ctx, server, "alice", "secret123", pool)
	if err != nil {
		t.Fatal(err)
	}
	if token != "abc123" || uid != 1000042 {
		t.Fatalf("解析错误: token=%q uid=%d", token, uid)
	}

	// 401 → 带服务器文案的 error
	_, _, err = PostAccountSession(ctx, server, "alice", "wrong", pool)
	if err == nil || !strings.Contains(err.Error(), "账号或密码错误") {
		t.Fatalf("401 应返回服务器文案: %v", err)
	}

	// 不受信证书必须失败（TLS 校验不能省）
	badPool := x509.NewCertPool()
	if _, _, err := PostAccountSession(ctx, server, "alice", "secret123", badPool); err == nil {
		t.Fatal("空证书池不应通过 TLS 校验")
	}
}

func TestLoadCAPoolRejectsGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(path, []byte("not a pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCAPool(path); err == nil {
		t.Fatal("非法 PEM 应报错")
	}
}

func TestGiftPondPurchaseAPI(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/portal/api/giftpond/pending":
			_, _ = w.Write([]byte(`{"pending":true,"requestID":"req-1","notification":{"id":"n-1","text":"福袋，开出：银币 50","createdAt":1}}`))
		case "/portal/api/giftpond/purchase":
			var req struct {
				RequestID string `json:"requestID"`
				Currency  string `json:"currency"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil ||
				req.RequestID != "req-1" || req.Currency != "gold" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	pool, err := LoadCAPool(writeTestCA(t, ts))
	if err != nil {
		t.Fatal(err)
	}
	server := strings.TrimPrefix(ts.URL, "https://")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	state, err := GetGiftPondPending(ctx, server, "token-1", pool)
	if err != nil || state.RequestID != "req-1" {
		t.Fatalf("pending state=%+v err=%v", state, err)
	}
	if state.Notification == nil || state.Notification.ID != "n-1" || state.Notification.Text == "" {
		t.Fatalf("notification missing: %+v", state.Notification)
	}
	if err := ResolveGiftPondPurchase(ctx, server, "token-1", "req-1", "gold", pool); err != nil {
		t.Fatal(err)
	}
}
