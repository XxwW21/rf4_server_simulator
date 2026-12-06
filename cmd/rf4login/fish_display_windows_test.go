//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lxn/win"
)

func TestFishDisplayPermissionAndRowLabels(t *testing.T) {
	var allow atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != fishDisplaySnapshotPath || r.Header.Get("X-RF4-Store-Session") != "fixture" {
			t.Errorf("unexpected launcher request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !allow.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"rods":[{"slot":2,"name":"海钓竿","fish":[{"state":"hooked","name":"绿青鳕","weightG":12345,"stamina":62},{"state":"landed","name":"北极鳕","weightG":432}]},{"name":"备用竿","held":true,"state":"waiting","fish":[]},{"name":"未绑定的竿名","state":"waiting","fish":[]}]}`))
	}))
	defer server.Close()
	bridge := &storeBridge{client: server.Client(), upstream: strings.TrimPrefix(server.URL, "https://"), secret: "fixture"}
	if reply := fetchFishDisplay(t.Context(), bridge); reply.status != http.StatusForbidden || len(reply.lines) != 0 {
		t.Fatalf("nonmembers received a panel: %+v", reply)
	}
	allow.Store(true)
	want := []fishDisplayLine{
		{rod: "2 号竿", detail: "中鱼 · 绿青鳕", weight: "12.345 kg", stamina: "耐力 62%", accent: true},
		{detail: "已钓获 · 北极鳕", weight: "432 g", accent: true},
		{rod: "手持竿", detail: "等口"},
		{rod: "未绑定竿 1", detail: "等口"},
	}
	if reply := fetchFishDisplay(t.Context(), bridge); reply.status != http.StatusOK || !slices.Equal(reply.lines, want) {
		t.Fatalf("got %+v, want %+v", reply, want)
	}
}

func TestFishDisplayF7AndGameRelativePlacement(t *testing.T) {
	var key fishDisplayToggle
	if key.update(true, false) || key.update(true, true) || key.want {
		t.Fatal("pressing F7 outside the game should not toggle after focusing")
	}
	key.update(false, true)
	if !key.update(true, true) || key.update(true, true) || !key.want {
		t.Fatal("holding F7 should turn the panel on once")
	}
	key.update(false, true)
	if !key.update(true, true) || key.want {
		t.Fatal("the next F7 press should hide the panel")
	}
	bounds, columns := fishDisplayBounds(win.RECT{Right: 1368, Bottom: 824}, win.POINT{X: -1368, Y: 20}, 96, 3)
	if columns != 1 || bounds != (win.RECT{Left: -1154, Top: 32, Right: -792, Bottom: 160}) {
		t.Fatalf("panel did not follow the game's client rectangle: %+v, columns=%d", bounds, columns)
	}
	small, _ := fishDisplayBounds(win.RECT{Right: 640, Bottom: 480}, win.POINT{X: 20, Y: 80}, 144, 3)
	if small.Left < 20 || small.Right > 660 || small.Top < 80 || small.Bottom > 560 {
		t.Fatalf("high DPI panel overflow: %+v", small)
	}
}
