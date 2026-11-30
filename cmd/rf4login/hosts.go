package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// hosts 受管块：登陆器只认这一对标记之间的内容，他人条目一律不碰。
// 写 hosts 可能被安全软件短暂独占，参照 cmd/launcher/hosts.go 的思路短重试。
const (
	hostsBegin = "# rf4login begin"
	hostsEnd   = "# rf4login end"
)

// renderHostsBlock 生成受管块文本。
func renderHostsBlock(ip string, domains []string) string {
	var b strings.Builder
	b.WriteString(hostsBegin + "\n")
	for _, d := range domains {
		fmt.Fprintf(&b, "%s %s\n", ip, d)
	}
	b.WriteString(hostsEnd + "\n")
	return b.String()
}

// upsertHostsBlock 把受管块写进既有 hosts 文本：有旧块整体替换，没有则追加。
func upsertHostsBlock(existing, block string) string {
	start := strings.Index(existing, hostsBegin)
	end := strings.Index(existing, hostsEnd)
	if start >= 0 && end > start {
		end += len(hostsEnd)
		// 吃掉块尾换行，避免逐次累积空行
		if end < len(existing) && existing[end] == '\n' {
			end++
		}
		return existing[:start] + block + existing[end:]
	}
	if !strings.HasSuffix(existing, "\n") && existing != "" {
		existing += "\n"
	}
	return existing + block
}

// applyHostsBlock 读-改-写 hosts 文件，短重试容忍杀软/索引的短暂占用。
func applyHostsBlock(path, block string) error {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*200) * time.Millisecond)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			lastErr = err
			continue
		}
		updated := upsertHostsBlock(string(data), block)
		if updated == string(data) {
			return nil
		}
		if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return fmt.Errorf("写入 hosts 失败（需要管理员权限）: %w", lastErr)
}
