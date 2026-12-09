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
	"slices"
	"strings"
	"time"

	"github.com/lxn/walk"

	"rf4server/internal/componentupdate"
)

// Only the release verification key is linked into the launcher.
var embeddedComponentPublicKey string

func checkComponentUpdates(ctx context.Context, dir, stateDir, gamePath string, pool *x509.CertPool, owner *walk.MainWindow, progress func(string), upgrade func(context.Context, componentupdate.LauncherUpgrade) error) (map[string][]byte, map[string]bool, []byte, error) {
	if embeddedComponentPublicKey == "" {
		if onlineOnly {
			return nil, nil, nil, errors.New("轻量启动器缺少组件签名公钥")
		}
		return nil, nil, nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(embeddedComponentPublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, nil, nil, errors.New("内置组件签名公钥无效")
	}
	assembly, err := fileSHA256(filepath.Join(dir, "GameAssembly.dll"))
	if err != nil || assembly != supportedEquipmentAssembly {
		if onlineOnly {
			return nil, nil, nil, errors.New("在线组件需要完整的 4.0.25034 客户端")
		}
		return nil, nil, nil, nil
	}
	targets, err := componentTargets()
	if err != nil {
		return nil, nil, nil, err
	}
	if onlineOnly {
		if err := checkGameClosed(gamePath); err != nil {
			return nil, nil, nil, err
		}
	}
	progress("正在检查启动器组件更新…")
	direct := &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: upstreamServer, MinVersion: tls.VersionTLS12},
	}}
	defer direct.CloseIdleConnections()
	transport := &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 15 * time.Second,
	}
	defer transport.CloseIdleConnections()
	cdn := &http.Client{Timeout: 15 * time.Minute, Transport: &downloadAuth{
		base: transport, path: filepath.Join(stateDir, "download-ticket.dat"), owner: owner, portal: direct, progress: progress,
	}}
	var required []string
	if onlineOnly {
		for id := range targets {
			if id == "patch/"+luckyJunctionWheelScript {
				continue
			}
			required = append(required, id)
		}
		slices.Sort(required)
	}
	manifest, err := componentupdate.Refresh(ctx, dir, componentupdate.Options{
		Key: ed25519.PublicKey(key), Assembly: assembly, Targets: targets, Required: required,
		DiscoveryURL:    "https://" + upstreamServer + componentupdate.DiscoveryPath,
		DiscoveryClient: direct, DownloadClient: cdn, Progress: progress,
		BeforeInstall:   func() error { return checkGameClosed(gamePath) },
		LauncherVersion: currentLauncherVersion(), UpgradeLauncher: upgrade,
		Bundled: func(id string) []byte {
			name, ok := strings.CutPrefix(id, "patch/")
			if !ok {
				return nil
			}
			if name == luckyJunctionArchive {
				return bundledLuckyJunction()
			}
			b, _ := storePatchAssets.ReadFile(name)
			return b
		},
	})
	if err != nil {
		if errors.Is(err, componentupdate.ErrRecovery) || errors.Is(err, componentupdate.ErrLauncherRestart) || ctx.Err() != nil {
			return nil, nil, nil, err
		}
		if onlineOnly && len(manifest.Components) == 0 {
			return nil, nil, nil, fmt.Errorf("首次运行需要下载启动组件：%w", err)
		}
		progress("本次组件更新未完成，继续使用本地组件：" + err.Error())
	}
	scripts := make(map[string][]byte)
	equipment := make(map[string]bool)
	var scenePatch []byte
	for _, c := range manifest.Components {
		name, isScript := strings.CutPrefix(c.ID, "patch/")
		if !isScript {
			equipment[c.ID] = true
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, targets[c.ID]))
		if err != nil {
			return nil, nil, nil, err
		}
		sum := sha256.Sum256(data)
		if int64(len(data)) != c.Size || hex.EncodeToString(sum[:]) != c.SHA256 || (strings.HasSuffix(name, ".json") && !json.Valid(data)) {
			return nil, nil, nil, fmt.Errorf("在线组件 %s 校验失败", name)
		}
		if name == luckyJunctionArchive {
			scenePatch = data
			continue
		}
		scripts[name] = data
	}
	return scripts, equipment, scenePatch, nil
}

func componentTargets() (map[string]string, error) {
	targets := map[string]string{
		"runtime/frida-inject.exe":      filepath.Join(componentupdate.StateDir, "frida-inject.exe"),
		"patch/" + luckyJunctionArchive: filepath.Join(componentupdate.StateDir, "patch", luckyJunctionArchive),
		"runtime/Frida-COPYING.txt":     filepath.Join(componentupdate.StateDir, "Frida-COPYING.txt"),
	}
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
	addPatchTarget := func(name string) {
		targets["patch/"+name] = filepath.Join(componentupdate.StateDir, "patch", name)
	}
	addPatchTarget(storePatchEntry)
	addPatchTarget(luckyJunctionWheelScript)
	for _, name := range storePatchScripts {
		addPatchTarget(name)
	}
	for _, catalog := range storePatchCatalogs {
		addPatchTarget(catalog.name)
	}
	return targets, nil
}
