package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// LoadCAPool 从随包分发的 ca.crt 构建证书池：登陆器自身的 API 调用只信这张 CA，
// 不依赖系统信任区（证书可能还没装进去）。
func LoadCAPool(path string) (*x509.CertPool, error) {
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 CA 证书 %s: %w", path, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("CA 证书 %s 不是有效的 PEM", path)
	}
	return pool, nil
}

// PostAccountSession 调 Portal 账号登录接口；成功即把本机出口 IP 绑定到账号。
// server 为 "域名" 或 "域名:端口"。
func PostAccountSession(ctx context.Context, server, username, password string, pool *x509.CertPool) (string, int64, error) {
	host := server
	if !strings.Contains(server, ":") {
		host = server + ":443"
	}
	url := "https://" + host + "/portal/api/account/session"
	// TLS  ServerName 必须是不带端口的主机名。
	serverName, _, err := net.SplitHostPort(host)
	if err != nil {
		serverName = server
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			ServerName: serverName,
			MinVersion: tls.VersionTLS12,
		}},
	}
	body := strings.NewReader(fmt.Sprintf(`{"username":%s,"password":%s}`,
		jsonString(username), jsonString(password)))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("连接服务器失败: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		var failResp struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &failResp)
		if failResp.Error != "" {
			return "", 0, fmt.Errorf("%s", failResp.Error)
		}
		return "", 0, fmt.Errorf("登录失败（HTTP %d）", resp.StatusCode)
	}
	var okResp struct {
		Token string `json:"token"`
		UID   int64  `json:"uid"`
	}
	if err := json.Unmarshal(data, &okResp); err != nil || okResp.Token == "" {
		return "", 0, fmt.Errorf("登录响应格式异常")
	}
	return okResp.Token, okResp.UID, nil
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
