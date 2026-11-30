package gateway

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// 公网部署需要一张证书同时覆盖登录域名、.com 变体与自有域名（登陆器以自有域名
// 做 TLS ServerName）；EnsureCert 必须支持额外 SAN，否则按 deploy.md 部署后
// 登陆器第一步 TLS 握手必败。
func TestEnsureCertWithExtraSANs(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "server.crt")
	keyFile := filepath.Join(dir, "server.key")
	extra := []string{"api.rf4game.com", "rf4.example.com"}
	if err := EnsureCert(certFile, keyFile, "api.rf4game.ru", extra); err != nil {
		t.Fatal(err)
	}
	pemBytes, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("证书不是有效 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"api.rf4game.ru", "localhost", "api.rf4game.com", "rf4.example.com"} {
		if !slices.Contains(cert.DNSNames, want) {
			t.Fatalf("证书 SAN 缺 %s: %v", want, cert.DNSNames)
		}
	}
}

// 公网 IP 直连模式：SAN 里的 IP 字面量必须进 IPAddresses 而不是 DNSNames，
// 否则 TLS 校验 IP 主机名时不匹配。
func TestEnsureCertWithIPSAN(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "server.crt")
	keyFile := filepath.Join(dir, "server.key")
	extra := []string{"203.0.113.50", "rf4.example.com"}
	if err := EnsureCert(certFile, keyFile, "api.rf4game.ru", extra); err != nil {
		t.Fatal(err)
	}
	pemBytes, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(pemBytes)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ip := range cert.IPAddresses {
		if ip.String() == "203.0.113.50" {
			found = true
		}
	}
	if !found {
		t.Fatalf("证书 IP SAN 缺 203.0.113.50: %v", cert.IPAddresses)
	}
	if !slices.Contains(cert.DNSNames, "rf4.example.com") {
		t.Fatalf("域名 SAN 不应受 IP 影响: %v", cert.DNSNames)
	}
}
