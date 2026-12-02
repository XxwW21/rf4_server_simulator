package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// 生成一张自签证书（可带 IP SAN），返回证书与信任它的池。
func testSelfSignedCert(t *testing.T, ips []net.IP) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              loginDomains,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	cert.Leaf, _ = x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("pool")
	}
	return cert, pool
}

func TestEnsureProxyCertRoundTrip(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "proxy.crt")
	keyPath := filepath.Join(dir, "proxy.key")

	cert, err := ensureProxyCert(certPath, keyPath)
	if err != nil {
		t.Fatalf("生成: %v", err)
	}
	if len(cert.Certificate) == 0 {
		t.Fatal("空证书")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range loginDomains {
		if err := leaf.VerifyHostname(d); err != nil {
			t.Fatalf("证书不覆盖 %s: %v", d, err)
		}
	}
	// 二次调用直接加载已有文件，结果一致。
	cert2, err := ensureProxyCert(certPath, keyPath)
	if err != nil {
		t.Fatalf("复载: %v", err)
	}
	if string(cert2.Certificate[0]) != string(cert.Certificate[0]) {
		t.Fatal("二次加载与生成的证书不一致")
	}
}

// 端到端回环：客户端（SNI=api.rf4game.ru）→ 本地反代 → 假上游 echo。
// 断言：上游收到的握手不带 SNI；数据双向通透；上游按 IP SAN 被校验。
func TestProxyEndToEnd(t *testing.T) {
	// 假上游：echo 服务，记录客户端是否发送了 SNI。
	upstreamCert, upstreamPool := testSelfSignedCert(t, []net.IP{net.ParseIP("127.0.0.1")})
	sniCh := make(chan string, 1)
	upstreamLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{upstreamCert},
		MinVersion:   tls.VersionTLS12,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			sniCh <- hello.ServerName
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer upstreamLn.Close()
	go func() {
		conn, err := upstreamLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn) // echo
	}()

	proxyCert, proxyPool := testSelfSignedCert(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	proxyLn, err := startProxy(ctx, net.JoinHostPort(proxyLoopbackIP, "0"), upstreamLn.Addr().String(), proxyCert, upstreamPool, func(string, ...any) {})
	if err != nil {
		t.Fatalf("startProxy: %v", err)
	}
	defer proxyLn.Close()
	proxyAddr := proxyLn.Addr().String()
	for _, serverName := range []string{"example.test", ""} {
		rejected, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", proxyAddr, &tls.Config{
			RootCAs:    proxyPool,
			ServerName: serverName,
		})
		if err == nil {
			rejected.Close()
			t.Fatalf("接受了非游戏域名 %q", serverName)
		}
	}
	select {
	case <-sniCh:
		t.Fatal("拒绝握手前已连接上游")
	default:
	}

	// 客户端：像游戏客户端一样带 SNI 连反代入口。
	conn, err := tls.Dial("tcp", proxyAddr, &tls.Config{
		RootCAs:    proxyPool,
		ServerName: loginDomains[0],
		MinVersion: tls.VersionTLS12,
	})
	if err != nil {
		t.Fatalf("客户端握手失败: %v", err)
	}
	defer conn.Close()

	msg := []byte("hello rf4")
	if _, err := conn.Write(msg); err != nil {
		t.Fatalf("写: %v", err)
	}
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("读回显: %v", err)
	}
	if string(buf) != string(msg) {
		t.Fatalf("回显不一致: %q", buf)
	}

	select {
	case sni := <-sniCh:
		if sni != "" {
			t.Fatalf("上游收到 SNI %q，应为空（IP 直连不发 SNI）", sni)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("上游未收到连接")
	}
	cancel()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(buf); err != io.EOF {
		t.Fatalf("取消后现有连接未关闭: %v", err)
	}
}
