package main

import (
	"fmt"
	"net/netip"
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

// upsertHostsBlock 替换或移除完整的受管块。空 block 表示移除。
func upsertHostsBlock(existing, block string) string {
	newline := "\n"
	if strings.Contains(existing, "\r\n") {
		newline = "\r\n"
		block = strings.ReplaceAll(block, "\n", newline)
	}
	start, offset := -1, 0
	for line := range strings.SplitAfterSeq(existing, "\n") {
		switch strings.TrimRight(line, "\r\n") {
		case hostsBegin:
			start = offset
		case hostsEnd:
			if start >= 0 {
				return existing[:start] + block + existing[offset+len(line):]
			}
		}
		offset += len(line)
	}
	if block == "" {
		return existing
	}
	if !strings.HasSuffix(existing, "\n") && existing != "" {
		existing += newline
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
		if block != "" {
			unmanaged := upsertHostsBlock(string(data), "")
			if err := checkGameHostsConflicts(unmanaged); err != nil {
				return err
			}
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

func checkGameHostsConflicts(hosts string) error {
	for line := range strings.SplitSeq(hosts, "\n") {
		entry, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		if len(fields) < 2 {
			continue
		}
		ip, err := netip.ParseAddr(fields[0])
		if err != nil || ip.Unmap().String() == proxyLoopbackIP {
			continue
		}
		for _, name := range fields[1:] {
			for _, domain := range loginDomains {
				if strings.EqualFold(strings.TrimSuffix(name, "."), domain) {
					return fmt.Errorf("hosts 中已有其他程序的游戏域名映射：%s → %s，请先停用其域名映射", domain, ip)
				}
			}
		}
	}
	return nil
}
