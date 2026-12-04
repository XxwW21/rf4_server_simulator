package admin

import (
	"io/fs"
	"strings"
	"testing"
)

// 主题相关回归护栏。
//
// 事故一（已由 #642 修）：主题值只写进 localStorage，`<html data-theme>` 只有
// 总览页挂载 themeMenu() 时才补上 —— 在别的路由刷新等于没设过主题。
// 事故二（本 PR）：`theme-aerial.css` 最后一次定义的 --panel-a/--panel-b 只有
// 浅色单值，没有深色配对。「跟随系统」靠摘掉 data-theme 交给 CSS 的 light-dark()
// 取色，这处漏配就让面板在系统深色下保持浅色，而 --ink 已经变浅白，白字压白面板。
func TestIndexRestoresThemeBeforeStylesheet(t *testing.T) {
	raw := string(readIndexHTML(t))
	if !strings.Contains(raw, "rf4.theme") || !strings.Contains(raw, "dataset.theme") {
		t.Fatal("index.html 缺少首帧主题恢复：刷新时会先画浅色再跳深色")
	}
	restore := strings.Index(raw, "dataset.theme")
	style := strings.Index(raw, "app/app.css")
	if restore < 0 || style < 0 {
		t.Fatalf("页面壳结构变了：dataset.theme=%d app/app.css=%d", restore, style)
	}
	if restore > style {
		t.Fatal("主题恢复脚本必须排在 app/app.css 之前，否则首帧已经用错主题画完")
	}
}

// 启动即恢复：applyThemeAttr(savedTheme()) 要在模块加载时执行，不能等某个页面渲染。
func TestModuleAppliesSavedThemeAtLoad(t *testing.T) {
	js, err := fs.ReadFile(WebFS(), "app/main.js")
	if err != nil {
		t.Fatalf("读内嵌 app/main.js 失败：%v", err)
	}
	if !strings.Contains(string(js), "applyThemeAttr(savedTheme())") {
		t.Fatal("main.js 没有在模块加载时应用已保存主题：非总览页刷新会丢主题")
	}
}

// 「跟随系统」把取色交给 CSS 的 light-dark()，面板令牌必须成对，否则系统深色下
// 面板仍是浅色、文字已经变浅白。
func TestThemePanelTokensHaveDarkPair(t *testing.T) {
	css, err := fs.ReadFile(WebFS(), "app/theme-aerial.css")
	if err != nil {
		t.Fatalf("读内嵌 app/theme-aerial.css 失败：%v", err)
	}
	s := string(css)
	if strings.Contains(s, "--panel-a:rgba(255,254,248,1)") {
		t.Fatal("--panel-a 仍是未配深色的单值：跟随系统深色时面板保持浅色，白字压白面板")
	}
	if !strings.Contains(s, "--panel-a:light-dark(") {
		t.Fatal("--panel-a 应使用 light-dark() 给出深色配对")
	}
}
