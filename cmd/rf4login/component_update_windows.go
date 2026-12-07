//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rf4server/internal/componentupdate"
)

// Only the release verification key is linked into the launcher.
var embeddedComponentPublicKey string

func checkComponentUpdates(ctx context.Context, dir, gamePath string, pool *x509.CertPool, progress func(string)) (map[string][]byte, map[string]bool, error) {
	if embeddedComponentPublicKey == "" {
		return nil, nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(embeddedComponentPublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, nil, errors.New("内置组件签名公钥无效")
	}
	assembly, err := fileSHA256(filepath.Join(dir, "GameAssembly.dll"))
	if err != nil || assembly != supportedEquipmentAssembly {
		return nil, nil, nil // Embedded compatibility checks still run.
	}
	targets, err := componentTargets()
	if err != nil {
		return nil, nil, err
	}
	progress("正在检查启动器组件更新…")
	direct := &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: upstreamServer, MinVersion: tls.VersionTLS12},
	}}
	defer direct.CloseIdleConnections()
	cdn := &http.Client{Timeout: 15 * time.Minute, Transport: &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 15 * time.Second,
	}}
	defer cdn.CloseIdleConnections()
	manifest, err := componentupdate.Refresh(ctx, dir, componentupdate.Options{
		Key: ed25519.PublicKey(key), Assembly: assembly, Targets: targets,
		DiscoveryURL:    "https://" + upstreamServer + componentupdate.DiscoveryPath,
		DiscoveryClient: direct, DownloadClient: cdn, Progress: progress,
		BeforeInstall: func() error { return checkGameClosed(gamePath) },
		Bundled: func(id string) []byte {
			name, ok := strings.CutPrefix(id, "patch/")
			if !ok {
				return nil
			}
			b, _ := storePatchAssets.ReadFile(name)
			return b
		},
	})
	if err != nil {
		if errors.Is(err, componentupdate.ErrRecovery) || ctx.Err() != nil {
			return nil, nil, err
		}
		progress("本次组件更新未完成，继续使用本地组件：" + err.Error())
	}
	scripts := make(map[string][]byte)
	equipment := make(map[string]bool)
	for _, c := range manifest.Components {
		name, isScript := strings.CutPrefix(c.ID, "patch/")
		if !isScript {
			equipment[c.ID] = true
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, targets[c.ID]))
		if err != nil {
			return nil, nil, err
		}
		sum := sha256.Sum256(data)
		if int64(len(data)) != c.Size || hex.EncodeToString(sum[:]) != c.SHA256 || (strings.HasSuffix(name, ".json") && !json.Valid(data)) {
			return nil, nil, fmt.Errorf("在线脚本 %s 校验失败", name)
		}
		scripts[name] = data
	}
	return scripts, equipment, nil
}

func componentTargets() (map[string]string, error) {
	targets := make(map[string]string)
	var equipment []equipmentFile
	if err := json.Unmarshal(equipmentPackManifest, &equipment); err != nil {
		return nil, err
	}
	for _, item := range equipment {
		targets[item.Path] = filepath.FromSlash(item.Path)
	}
	for _, name := range amethystPaths {
		targets[name] = filepath.FromSlash(name)
	}
	entries, err := storePatchAssets.ReadDir(".")
	if err != nil {
		return nil, err
	}
	for _, item := range entries {
		name := item.Name()
		if !item.IsDir() && (strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".json")) {
			targets["patch/"+name] = filepath.Join(componentupdate.StateDir, "patch", name)
		}
	}
	return targets, nil
}
