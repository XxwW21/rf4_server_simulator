package main

import (
	"context"
	"crypto/x509"
	"encoding/base64"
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

func TestEmbeddedCAWorksWithoutSidecar(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	saved := embeddedServerCA
	t.Cleanup(func() { embeddedServerCA = saved })
	embeddedServerCA = base64.StdEncoding.EncodeToString(pemBytes)
	pool, err := loadReleaseCAPool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Certificate().Verify(x509.VerifyOptions{Roots: pool}); err != nil {
		t.Fatalf("embedded certificate did not establish trust: %v", err)
	}
	embeddedServerCA = "invalid!"
	if _, err := loadReleaseCAPool(filepath.Dir(writeTestCA(t, server))); err == nil {
		t.Fatal("invalid embedded certificate must not fall back to a sidecar")
	}
}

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
