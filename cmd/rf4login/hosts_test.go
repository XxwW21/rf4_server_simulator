package main

import (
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
