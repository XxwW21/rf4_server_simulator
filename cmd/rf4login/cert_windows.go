//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ensureCAInstalled 把指定证书装进「受信任的根证书颁发机构」（游戏客户端
// 与浏览器用系统信任区；登陆器自身用 LoadCAPool，不依赖这里）。
// 已安装（按 SHA1 thumbprint 判定）则跳过；写入需要管理员权限。
func ensureCAInstalled(ctx context.Context, caPath string) error {
	pemBytes, err := os.ReadFile(caPath)
	if err != nil {
		return fmt.Errorf("读取 CA 证书: %w", err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return fmt.Errorf("CA 证书 %s 不是有效的 PEM", caPath)
	}
	thumb := strings.ToUpper(hex.EncodeToString(sha1Sum(block.Bytes)))

	out, _ := exec.CommandContext(ctx, "certutil", "-store", "Root", thumb).Output()
	if bytes.Contains(bytes.ToUpper(out), []byte(thumb)) {
		return nil
	}
	if cmdOut, err := exec.CommandContext(ctx, "certutil", "-addstore", "-f", "Root", caPath).CombinedOutput(); err != nil {
		return fmt.Errorf("安装 CA 证书失败（需要管理员权限）: %w: %s", err, strings.TrimSpace(string(cmdOut)))
	}
	return nil
}

func sha1Sum(b []byte) []byte {
	s := sha1.Sum(b)
	return s[:]
}
