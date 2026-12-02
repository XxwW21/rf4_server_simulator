package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderHostsBlock(t *testing.T) {
	block := renderHostsBlock("203.0.113.7", []string{"api.rf4game.ru", "api.rf4game.com"})
	if !strings.Contains(block, hostsBegin) || !strings.Contains(block, hostsEnd) {
		t.Fatalf("缺受管标记: %q", block)
	}
	if !strings.Contains(block, "203.0.113.7 api.rf4game.ru") ||
		!strings.Contains(block, "203.0.113.7 api.rf4game.com") {
		t.Fatalf("缺域名行: %q", block)
	}
}

func TestUpsertHostsBlock(t *testing.T) {
	block := renderHostsBlock("203.0.113.7", []string{"api.rf4game.ru"})

	// 空文件 → 追加
	got := upsertHostsBlock("# 既有内容\n127.0.0.1 localhost\n", block)
	if !strings.Contains(got, "127.0.0.1 localhost") || !strings.Contains(got, block) {
		t.Fatalf("追加失败: %q", got)
	}

	// 已有块 → 整体替换而非重复
	newBlock := renderHostsBlock("198.51.100.2", []string{"api.rf4game.ru"})
	twice := upsertHostsBlock(got, newBlock)
	if strings.Count(twice, hostsBegin) != 1 {
		t.Fatalf("受管块重复: %q", twice)
	}
	if strings.Contains(twice, "203.0.113.7") || !strings.Contains(twice, "198.51.100.2") {
		t.Fatalf("旧块未替换: %q", twice)
	}
	if !strings.Contains(twice, "127.0.0.1 localhost") {
		t.Fatalf("他人条目被误删: %q", twice)
	}
}

func TestRemoveHostsBlock(t *testing.T) {
	before := "# 其他程序的备注含 " + hostsBegin + "\r\n127.0.0.1 localhost\r\n"
	after := "192.0.2.1 unrelated.example\r\n"
	old := strings.ReplaceAll(renderHostsBlock("127.0.0.1", loginDomains), "\n", "\r\n")
	mapped := upsertHostsBlock(before+old+after, renderHostsBlock(proxyLoopbackIP, loginDomains))
	if strings.Contains(mapped, "127.0.0.1 api.rf4game") || !strings.Contains(mapped, "127.0.0.2 api.rf4game.ru\r\n") {
		t.Fatalf("旧版映射未被替换: %q", mapped)
	}
	if got := upsertHostsBlock(mapped, ""); got != before+after {
		t.Fatalf("移除映射后内容 = %q，预期 %q", got, before+after)
	}
}

func TestApplyHostsBlockPreservesConflictingMapping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	original := "127.182.7.138 unrelated.example API.RF4GAME.COM. # another tool\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := applyHostsBlock(path, renderHostsBlock(proxyLoopbackIP, loginDomains)); err == nil {
		t.Fatal("允许了同名的外部映射")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != original {
		t.Fatalf("外部映射被修改: %q, err=%v", got, err)
	}
}
