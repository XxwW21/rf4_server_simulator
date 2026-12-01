package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type pondFile struct {
	path, original, patched string
}

// Walk queues the callback on the UI thread. Wait for the player's decision.
func awaitPondConsent(queue func(func()), prompt func() bool) bool {
	return awaitPondChoice(queue, func() int {
		if prompt() {
			return 1
		}
		return 0
	}) == 1
}

func awaitPondChoice(queue func(func()), prompt func() int) int {
	answer := make(chan int, 1)
	queue(func() { answer <- prompt() })
	return <-answer
}

var pondFiles = []pondFile{
	{"GameAssembly.dll", "8a6d9e6c1375d03cbd215881bb2f1e92be3b4a8a34a990eb7c9f4a7379344971", "c7bbfeca81e5a206ec829ba89bf8d8e86d568c568ceacd95ef5f4c00679b2751"},
	{"rf4_x64_Data/level3", "66a895f2ff237166a9e49a8e92da880d579433abd6d72abf9994ccebdd958ad8", "5f42b3ed00647df34c38f3ed2800ab28e803152ee7f50f8cddeacd0e502c2c34"},
	{"rf4_x64_Data/resources.assets", "ea1ad1937f0b849e8839a84e32611075aa3a2403a6d32a7253e666a5e01b2885", "0300d4f9a7545fa99b69c8c379832a2287ba25dff1b67d0a7b73d56e2efbb7a3"},
}

// 已发布过、允许原地升级的旧补丁。live 文件只有同时匹配原版备份时才会迁移，
// 不会把旧补丁误当成原版覆盖保存。
var pondPreviousPatched = map[string][]string{
	"rf4_x64_Data/resources.assets": {
		"89e8aa8a09b06c4b7d92bc093f937180d2e866c06363a99bc11d74b3c3285204",
	},
}

func pondStatus(ctx context.Context, host string, roots *x509.CertPool) (bool, error) {
	client := &http.Client{Timeout: 5 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/api/launcher/gift-pond", nil)
	if err != nil {
		return false, err
	}
	res, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false, fmt.Errorf("活动状态返回 HTTP %d", res.StatusCode)
	}
	var status struct{ Enabled *bool }
	if err := json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&status); err != nil || status.Enabled == nil {
		return false, fmt.Errorf("活动状态格式无效")
	}
	return *status.Enabled, nil
}

func pondHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func copyPondFile(src, dst, digest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".rf4-pond-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(out, h), in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != digest {
		return fmt.Errorf("文件校验失败：%s", src)
	}
	return os.Rename(out.Name(), dst)
}

func syncPondFiles(game, bundle string, files []pondFile, enabled bool) error {
	type change struct{ live, backup, patch, original, patched, current string }
	var changes []change
	for _, f := range files {
		live := filepath.Join(game, f.path)
		backup := live + ".rf4login-original"
		if _, err := os.Stat(backup); !enabled && os.IsNotExist(err) {
			continue
		}
		current, err := pondHash(live)
		if err != nil {
			return err
		}
		original, err := pondHash(backup)
		if os.IsNotExist(err) && enabled && current != f.patched {
			if pondIsPreviousPatched(f.path, current) {
				return fmt.Errorf("缺少福袋补丁安装前的原版备份：%s", live)
			}
			original = current
		} else if err != nil {
			return err
		}
		if original == f.patched || (f.original != "" && original != f.original) ||
			(current != original && current != f.patched && !pondIsPreviousPatched(f.path, current)) {
			return fmt.Errorf("文件版本与福袋补丁不匹配：%s", live)
		}
		patch := filepath.Join(bundle, f.path)
		if enabled {
			if got, err := pondHash(patch); err != nil || got != f.patched {
				return fmt.Errorf("补丁缺失或校验失败：%s", patch)
			}
		}
		changes = append(changes, change{live, backup, patch, original, f.patched, current})
	}
	if enabled {
		for _, c := range changes {
			if _, err := os.Stat(c.backup); os.IsNotExist(err) {
				if err := copyPondFile(c.live, c.backup, c.original); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
	}
	for i, c := range changes {
		src, want := c.backup, c.original
		if enabled {
			src, want = c.patch, c.patched
		}
		if c.current != want {
			if err := copyPondFile(src, c.live, want); err != nil {
				if enabled {
					for _, done := range changes[:i] {
						if restoreErr := copyPondFile(done.backup, done.live, done.original); restoreErr != nil {
							return fmt.Errorf("安装失败：%v，恢复失败：%w", err, restoreErr)
						}
					}
				}
				return err
			}
		}
	}
	if !enabled {
		for _, c := range changes {
			if err := os.Remove(c.backup); err != nil {
				return err
			}
		}
	}
	return nil
}

func pondIsPreviousPatched(path, digest string) bool {
	for _, candidate := range pondPreviousPatched[filepath.ToSlash(path)] {
		if digest == candidate {
			return true
		}
	}
	return false
}
