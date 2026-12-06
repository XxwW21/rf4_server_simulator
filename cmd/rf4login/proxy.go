package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"rf4server/internal/limitedgear"
)

// 客户端固定请求的登录域名（hosts 指向本地反代）。
var loginDomains = []string{"api.rf4game.ru", "api.rf4game.com"}

// upstreamServer 上游服务器地址（硬编码）：朋友侧无需也不应填写服务器。
// 上游 TLS 校验依赖其证书的 IP SAN（gateway.tls_extra_sans 须包含该 IP）。
const upstreamServer = "36.151.147.130"

// proxyListenAddr 本地反代监听地址：游戏客户端经 hosts 指向这里。
const (
	proxyLoopbackIP = "127.0.0.2"
	proxyListenAddr = proxyLoopbackIP + ":443"
)

// ensureProxyCert 确保本地反代证书存在（exe 旁 proxy.crt/proxy.key），缺失时生成
// 覆盖登录域名的自签证书。该证书会被装进系统信任区供游戏客户端使用；其私钥只留在
// 本机，与服务器 CA 私钥分离——朋友机器泄露不等于服务器 CA 泄露。
func ensureProxyCert(certPath, keyPath string) (tls.Certificate, error) {
	if cert, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil {
		return cert, nil
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("生成密钥失败: %w", err)
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("生成证书序号失败: %w", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: loginDomains[0]},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              loginDomains,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("生成证书失败: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("编码密钥失败: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, fmt.Errorf("写入 %s: %w", certPath, err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, fmt.Errorf("写入 %s: %w", keyPath, err)
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

type proxyOptions struct {
	storeSession   string
	equipmentPack  bool
	bloodyHookPack bool
}

// startProxy 启动本地 TLS 反代：在 listenAddr 终结游戏客户端的 TLS（SNI 不出本机，
// 云端按 SNI 的备案过滤无从命中），再以无 SNI 的 TLS（IP 直连：Go 对 IP 字面量不发
// SNI 扩展，按上游证书的 IP SAN 校验）转发到 upstreamAddr。
// 监听失败立即返回错误。取消会话会停止监听并关闭已接受的连接。
func startProxy(ctx context.Context, listenAddr, upstreamAddr string, cert tls.Certificate, caPool *x509.CertPool, logf func(string, ...any), options ...proxyOptions) (net.Listener, error) {
	ln, err := tls.Listen("tcp", listenAddr, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			for _, domain := range loginDomains {
				if strings.EqualFold(hello.ServerName, domain) {
					return nil, nil
				}
			}
			return nil, fmt.Errorf("不支持的 TLS 域名 %q", hello.ServerName)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("监听 %s 失败: %w", listenAddr, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	logf("本地反代已监听 %s → %s（游玩期间请勿关闭本窗口）", listenAddr, upstreamAddr)
	slots := make(chan struct{}, 32)
	go func() {
		defer stop()
		for {
			conn, err := ln.Accept()
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
					logf("反代接受连接失败: %v", err)
				}
				return
			}
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots }()
					proxyConn(ctx, conn.(*tls.Conn), upstreamAddr, caPool, logf, options...)
				}()
			default:
				_ = conn.Close()
			}
		}
	}()
	return ln, nil
}

// proxyConn 双向转发一条连接；任一侧结束即关闭两侧。
// 游戏登录连接生命周期短，不做半关闭管理。
func proxyConn(ctx context.Context, client *tls.Conn, upstreamAddr string, caPool *x509.CertPool, logf func(string, ...any), options ...proxyOptions) {
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	handshakeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if err := client.HandshakeContext(handshakeCtx); err != nil {
		cancel()
		return
	}
	cancel()
	host, _, err := net.SplitHostPort(upstreamAddr)
	if err != nil {
		host = upstreamAddr
	}
	dialer := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config: &tls.Config{
			RootCAs:    caPool,
			ServerName: host, // IP 字面量：不发 SNI，按 IP SAN 校验
			MinVersion: tls.VersionTLS12,
		},
	}
	upstream, err := dialer.DialContext(ctx, "tcp", upstreamAddr)
	if err != nil {
		if ctx.Err() == nil {
			logf("反代连上游失败: %v", err)
		}
		return
	}
	defer upstream.Close()
	var source io.Reader = proxyStream{client}
	if len(options) == 1 && (options[0].storeSession != "" || options[0].equipmentPack || options[0].bloodyHookPack) {
		buffer := bufio.NewReader(source)
		req, err := http.ReadRequest(buffer)
		if err != nil {
			return
		}
		defer req.Body.Close()
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/login.php") {
			if options[0].storeSession != "" {
				req.Header.Set("X-RF4-Store-Session", options[0].storeSession)
			}
			if options[0].equipmentPack {
				req.Header.Set(limitedgear.Header, limitedgear.Version)
				req.Header.Set(limitedgear.BraidHeader, limitedgear.BraidVersion)
			}
			if options[0].bloodyHookPack {
				req.Header.Set(limitedgear.BloodyHookHeader, limitedgear.BloodyHookVersion)
			}
		}
		if err := req.Write(proxyStream{upstream}); err != nil {
			return
		}
		source = buffer
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(proxyStream{upstream}, source); done <- struct{}{} }()
	go func() { _, _ = io.Copy(proxyStream{client}, proxyStream{upstream}); done <- struct{}{} }()
	<-done
}

// Limit stalled login streams so abandoned sockets cannot keep a proxy slot.
type proxyStream struct{ net.Conn }

func (c proxyStream) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Minute))
	return c.Conn.Read(p)
}

func (c proxyStream) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.Conn.Write(p)
}
