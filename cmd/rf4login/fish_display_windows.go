//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	fishDisplaySnapshotPath = "/fish-display/snapshot"
	fishDisplayHotkeyID     = 0x5246
	fishDisplayNoRepeat     = 0x4000
	fishDisplayLayerAlpha   = 0x2
)

type fishDisplaySnapshot struct {
	Rods []struct {
		Slot  int    `json:"slot"`
		Held  bool   `json:"held"`
		State string `json:"state"`
		Fish  []struct {
			Name    string `json:"name"`
			WeightG uint32 `json:"weightG"`
			State   string `json:"state"`
			Stamina *uint8 `json:"stamina"`
		} `json:"fish"`
	} `json:"rods"`
}

type fishDisplayLine struct {
	rod, detail, weight, stamina string
	accent                       bool
}

func (snapshot fishDisplaySnapshot) lines() []fishDisplayLine {
	var lines []fishDisplayLine
	unbound := 0
	for _, rod := range snapshot.Rods {
		var label string
		switch {
		case rod.Slot > 0:
			label = fmt.Sprintf("%d 号竿", rod.Slot)
		case rod.Held:
			label = "手持竿"
		default:
			unbound++
			label = fmt.Sprintf("未绑定竿 %d", unbound)
		}
		if len(rod.Fish) == 0 {
			state := "待抛投"
			if rod.State == "waiting" {
				state = "等口"
			}
			lines = append(lines, fishDisplayLine{rod: label, detail: state})
			continue
		}
		for _, fish := range rod.Fish {
			detail := "咬口"
			var weight, stamina string
			if fish.State == "hooked" || fish.State == "landed" {
				detail = "中鱼"
				if fish.State == "landed" {
					detail = "已钓获"
				}
				detail += " · " + fish.Name
				if fish.WeightG >= 1000 {
					weight = fmt.Sprintf("%.3f kg", float64(fish.WeightG)/1000)
				} else if fish.WeightG > 0 {
					weight = fmt.Sprintf("%d g", fish.WeightG)
				}
			}
			if fish.State == "hooked" && fish.Stamina != nil && *fish.Stamina <= 100 {
				stamina = fmt.Sprintf("耐力 %d%%", *fish.Stamina)
			}
			lines = append(lines, fishDisplayLine{rod: label, detail: detail, weight: weight, stamina: stamina, accent: true})
			label = ""
		}
	}
	if len(lines) == 0 {
		lines = append(lines, fishDisplayLine{rod: "暂无使用中的鱼竿"})
	}
	return lines
}

type fishDisplayReply struct {
	lines  []fishDisplayLine
	status int
	issue  string
}

func fetchFishDisplay(ctx context.Context, bridge *storeBridge) fishDisplayReply {
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+bridge.upstream+fishDisplaySnapshotPath, nil)
	if err != nil {
		return fishDisplayReply{issue: "无法创建鱼显请求"}
	}
	req.Header.Set("X-RF4-Store-Session", bridge.secret)
	res, err := bridge.client.Do(req)
	if err != nil {
		return fishDisplayReply{issue: "鱼显连接失败，正在重试"}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fishDisplayReply{status: res.StatusCode}
	}
	var snapshot fishDisplaySnapshot
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&snapshot) != nil || snapshot.Rods == nil {
		return fishDisplayReply{issue: "网关鱼显数据无效，正在重试"}
	}
	return fishDisplayReply{lines: snapshot.lines(), status: http.StatusOK}
}

func (reply fishDisplayReply) message() string {
	switch reply.status {
	case http.StatusOK:
		return ""
	case http.StatusForbidden:
		return "鱼显仅对有效会员开放"
	case http.StatusUnauthorized:
		return "游戏会话待验证，正在重试"
	case http.StatusNotFound:
		return "当前网关的鱼显接口不可用"
	}
	if reply.issue != "" {
		return reply.issue
	}
	return fmt.Sprintf("鱼显暂不可用（HTTP %d），正在重试", reply.status)
}

type fishDisplayToggle struct{ down, want bool }

func (key *fishDisplayToggle) hotkey(msg win.MSG, focused bool) bool {
	if !focused || msg.Message != win.WM_HOTKEY || msg.WParam != fishDisplayHotkeyID {
		return false
	}
	key.want = !key.want
	return true
}

func (key *fishDisplayToggle) update(down, focused bool) bool {
	pressed := down && !key.down && focused
	if pressed {
		key.want = !key.want
	}
	key.down = down
	return pressed
}

type fishDisplayWindow struct {
	hwnd  win.HWND
	scale int32
	col   int32
	lines []fishDisplayLine
}

var (
	fishDisplayUser32         = windows.NewLazySystemDLL("user32.dll")
	fishDisplayAsyncKey       = fishDisplayUser32.NewProc("GetAsyncKeyState")
	fishDisplayRegisterKey    = fishDisplayUser32.NewProc("RegisterHotKey")
	fishDisplayUnregisterKey  = fishDisplayUser32.NewProc("UnregisterHotKey")
	fishDisplayDPI            = fishDisplayUser32.NewProc("GetDpiForWindow")
	fishDisplayThreadDPI      = fishDisplayUser32.NewProc("SetThreadDpiAwarenessContext")
	fishDisplayUpdateLayer    = fishDisplayUser32.NewProc("UpdateLayeredWindow")
	fishDisplayFillRect       = fishDisplayUser32.NewProc("FillRect")
	fishDisplayClass          = windows.StringToUTF16Ptr("RF4FishDisplay")
	fishDisplayClassOnce      sync.Once
	fishDisplayClassAvailable bool
)

func runFishDisplay(ctx context.Context, pid uint32, bridge *storeBridge, logf func(string, ...any)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if fishDisplayThreadDPI.Find() == nil {
		old, _, _ := fishDisplayThreadDPI.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
		if old != 0 {
			defer fishDisplayThreadDPI.Call(old)
		}
	}
	panel := &fishDisplayWindow{}
	defer func() {
		if panel.hwnd != 0 {
			win.DestroyWindow(panel.hwnd)
		}
	}()
	tick := time.NewTicker(32 * time.Millisecond)
	defer tick.Stop()
	var key fishDisplayToggle
	var msg win.MSG
	win.PeekMessage(&msg, 0, 0, 0, win.PM_NOREMOVE) // Create the queue for a thread hotkey.
	focusedBefore, registered, fallbackLogged := false, false, false
	defer func() {
		if registered {
			fishDisplayUnregisterKey.Call(0, fishDisplayHotkeyID)
		}
	}()
	var pending <-chan fishDisplayReply
	var cancelFetch context.CancelFunc
	defer func() {
		if cancelFetch != nil {
			cancelFetch()
		}
	}()
	var lines []fishDisplayLine
	var status string
	denied, hasReply := false, false
	var nextFetch time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			game := win.GetForegroundWindow()
			var owner uint32
			win.GetWindowThreadProcessId(game, &owner)
			focused := owner == pid && !win.IsIconic(game)
			if focused != focusedBefore {
				focusedBefore = focused
				if focused {
					ok, _, err := fishDisplayRegisterKey.Call(0, fishDisplayHotkeyID, fishDisplayNoRepeat, win.VK_F7)
					registered = ok != 0
					if !registered && !fallbackLogged {
						logf("鱼显 F7 热键注册失败，启用按键轮询: %v", err)
						fallbackLogged = true
					}
				} else if registered {
					fishDisplayUnregisterKey.Call(0, fishDisplayHotkeyID)
					registered = false
				}
			}
			toggled := false
			for win.PeekMessage(&msg, 0, 0, 0, win.PM_REMOVE) {
				if msg.Message == win.WM_HOTKEY {
					toggled = key.hotkey(msg, focused && registered) || toggled
					continue
				}
				win.TranslateMessage(&msg)
				win.DispatchMessage(&msg)
			}
			if !registered {
				state, _, _ := fishDisplayAsyncKey.Call(win.VK_F7)
				toggled = key.update(state&0x8001 != 0, focused) || toggled
			}
			if toggled {
				nextFetch = time.Time{}
				if key.want {
					logf("鱼显 F7：请求显示")
				} else {
					logf("鱼显 F7：隐藏")
				}
			}
			if !key.want || !focused {
				if cancelFetch != nil {
					cancelFetch()
					cancelFetch, pending = nil, nil
				}
				lines = nil
				status, denied, hasReply = "", false, false
				nextFetch = time.Time{}
				panel.hide()
				continue
			}
			now := time.Now()
			select {
			case reply := <-pending:
				cancelFetch()
				cancelFetch, pending = nil, nil
				lines = reply.lines
				message := reply.message()
				if !hasReply || message != status {
					if message == "" {
						logf("鱼显：已收到鱼情")
					} else {
						logf("鱼显：%s（HTTP %d）", message, reply.status)
					}
				}
				status, denied, hasReply = message, reply.status == http.StatusForbidden, true
				nextFetch = now.Add(700 * time.Millisecond)
				if reply.status != http.StatusOK {
					nextFetch = now.Add(2 * time.Second)
				}
			default:
			}
			if !denied && pending == nil && !now.Before(nextFetch) {
				reply := make(chan fishDisplayReply, 1)
				request, cancel := context.WithCancel(ctx)
				cancelFetch, pending = cancel, reply
				go func() { reply <- fetchFishDisplay(request, bridge) }()
			}
			if len(lines) == 0 {
				message := status
				if message == "" {
					message = "正在读取鱼情…"
				}
				lines = []fishDisplayLine{{rod: message}}
			}
			if !panel.show(game, lines) {
				logf("鱼显窗口创建或显示失败")
				return
			}
		}
	}
}

func (p *fishDisplayWindow) hide() {
	if p.hwnd != 0 && win.IsWindowVisible(p.hwnd) {
		win.ShowWindow(p.hwnd, win.SW_HIDE)
	}
}

func fishDisplayBounds(view win.RECT, origin win.POINT, dpi int32, lines int) (win.RECT, int32) {
	pixel := func(n int32) int32 { return n * dpi / 96 }
	width, height := view.Right-view.Left, view.Bottom-view.Top
	left, top := pixel(214), pixel(12)
	if width < pixel(790) {
		left = pixel(16)
	}
	column := min(pixel(362), max(1, width-left-pixel(12)))
	rowHeight := pixel(28)
	room := max(1, (height-top-pixel(52))/rowHeight)
	columns := (int32(lines) + room - 1) / room
	columns = max(1, min(columns, max(1, (width-left-pixel(12))/column)))
	rows := min(room, (int32(lines)+columns-1)/columns)
	return win.RECT{Left: origin.X + left, Top: origin.Y + top,
		Right: origin.X + left + column*columns, Bottom: origin.Y + top + pixel(44) + rows*rowHeight}, columns
}

func (p *fishDisplayWindow) show(game win.HWND, lines []fishDisplayLine) bool {
	var view win.RECT
	var origin win.POINT
	if !win.GetClientRect(game, &view) || !win.ClientToScreen(game, &origin) || view.Right < 320 || view.Bottom < 130 {
		p.hide()
		return true
	}
	dpi := int32(96)
	if fishDisplayDPI.Find() == nil {
		value, _, _ := fishDisplayDPI.Call(uintptr(game))
		if value != 0 {
			dpi = int32(value)
		}
	}
	bounds, columns := fishDisplayBounds(view, origin, dpi, len(lines))
	if p.hwnd == 0 && !p.create() {
		return false
	}
	var current win.RECT
	win.GetWindowRect(p.hwnd, &current)
	visible := win.IsWindowVisible(p.hwnd)
	if !visible || current != bounds || p.scale != dpi || p.col != columns || !slices.Equal(p.lines, lines) {
		p.scale, p.col, p.lines = dpi, columns, lines
		if !p.present(bounds) {
			return false
		}
	}
	if !visible {
		// Showing the panel should preserve the topmost band assigned at creation.
		return win.SetWindowPos(p.hwnd, 0, 0, 0, 0, 0,
			win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW|win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOZORDER)
	}
	return true
}

func (p *fishDisplayWindow) create() bool {
	instance := win.GetModuleHandle(nil)
	fishDisplayClassOnce.Do(func() {
		class := win.WNDCLASSEX{HInstance: instance, LpszClassName: fishDisplayClass,
			LpfnWndProc: syscall.NewCallback(fishDisplayWndProc)}
		class.CbSize = uint32(unsafe.Sizeof(class))
		fishDisplayClassAvailable = win.RegisterClassEx(&class) != 0
	})
	if !fishDisplayClassAvailable {
		return false
	}
	// The game owns foreground input, so promoting an ordinary window later can
	// leave it behind the game even when SetWindowPos reports success.
	p.hwnd = win.CreateWindowEx(win.WS_EX_TOPMOST|win.WS_EX_NOACTIVATE|win.WS_EX_TOOLWINDOW|win.WS_EX_TRANSPARENT|win.WS_EX_LAYERED,
		fishDisplayClass, windows.StringToUTF16Ptr("RF4 鱼显"), win.WS_POPUP, 0, 0, 0, 0, 0, 0, instance, nil)
	return p.hwnd != 0
}

func fishDisplayWndProc(hwnd win.HWND, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case win.WM_NCHITTEST:
		return ^uintptr(0) // HTTRANSPARENT
	case win.WM_ERASEBKGND:
		return 1
	}
	return win.DefWindowProc(hwnd, message, wParam, lParam)
}

// The layered window gets its pixels from a 32-bit DIB, independent of WM_PAINT.
func (p *fishDisplayWindow) present(bounds win.RECT) bool {
	dc := win.GetDC(0)
	if dc == 0 {
		return false
	}
	defer win.ReleaseDC(0, dc)
	buf := win.CreateCompatibleDC(dc)
	if buf == 0 {
		return false
	}
	defer win.DeleteDC(buf)
	size := win.SIZE{CX: bounds.Right - bounds.Left, CY: bounds.Bottom - bounds.Top}
	if size.CX <= 0 || size.CY <= 0 {
		return false
	}
	header := win.BITMAPINFOHEADER{BiSize: uint32(unsafe.Sizeof(win.BITMAPINFOHEADER{})),
		BiWidth: size.CX, BiHeight: -size.CY, BiPlanes: 1, BiBitCount: 32}
	var pixels unsafe.Pointer
	image := win.CreateDIBSection(dc, &header, win.DIB_RGB_COLORS, &pixels, 0, 0)
	if image == 0 {
		return false
	}
	defer win.DeleteObject(win.HGDIOBJ(image))
	oldImage := win.SelectObject(buf, win.HGDIOBJ(image))
	if oldImage == 0 {
		return false
	}
	defer win.SelectObject(buf, oldImage)
	p.paint(buf, win.RECT{Right: size.CX, Bottom: size.CY})
	dst, src := win.POINT{X: bounds.Left, Y: bounds.Top}, win.POINT{}
	blend := win.BLENDFUNCTION{SourceConstantAlpha: 245}
	ok, _, _ := fishDisplayUpdateLayer.Call(uintptr(p.hwnd), uintptr(dc),
		uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)), uintptr(buf),
		uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), fishDisplayLayerAlpha)
	return ok != 0
}

func (p *fishDisplayWindow) paint(buf win.HDC, rect win.RECT) {
	px := func(n int32) int32 { return n * p.scale / 96 }
	fill := func(box win.RECT, color win.COLORREF) {
		brush := win.CreateBrushIndirect(&win.LOGBRUSH{LbColor: color})
		fishDisplayFillRect.Call(uintptr(buf), uintptr(unsafe.Pointer(&box)), uintptr(brush))
		win.DeleteObject(win.HGDIOBJ(brush))
	}
	font := func(size, weight int32) win.HFONT {
		style := win.LOGFONT{LfHeight: -px(size), LfWeight: weight}
		copy(style.LfFaceName[:], windows.StringToUTF16("Microsoft YaHei UI"))
		return win.CreateFontIndirect(&style)
	}
	title := font(16, 600)
	body := font(13, 400)
	defer win.DeleteObject(win.HGDIOBJ(title))
	defer win.DeleteObject(win.HGDIOBJ(body))
	oldFont := win.SelectObject(buf, win.HGDIOBJ(title))
	defer win.SelectObject(buf, oldFont)
	win.SetBkMode(buf, win.TRANSPARENT)
	draw := func(text string, box win.RECT, color win.COLORREF, align uint32) {
		value := windows.StringToUTF16Ptr(strings.ReplaceAll(text, "\x00", ""))
		win.SetTextColor(buf, color)
		win.DrawTextEx(buf, value, -1, &box, align|win.DT_SINGLELINE|win.DT_VCENTER|win.DT_END_ELLIPSIS|win.DT_NOPREFIX, nil)
	}
	width := func(text string) int32 {
		value := windows.StringToUTF16(strings.ReplaceAll(text, "\x00", ""))
		var size win.SIZE
		win.GetTextExtentPoint32(buf, &value[0], int32(len(value)-1), &size)
		return size.CX
	}
	white, muted, accent := win.RGB(242, 247, 244), win.RGB(183, 204, 197), win.RGB(255, 218, 143)
	staminaColor := win.RGB(164, 228, 202)
	fill(rect, win.RGB(19, 32, 34))
	fill(win.RECT{Right: px(3), Bottom: rect.Bottom}, win.RGB(112, 190, 168))
	draw("鱼显", win.RECT{Left: px(16), Right: rect.Right, Bottom: px(40)}, white, 0)
	win.SelectObject(buf, win.HGDIOBJ(body))
	draw("F7 隐藏", win.RECT{Left: rect.Right - px(74), Right: rect.Right - px(12), Bottom: px(40)}, muted, win.DT_RIGHT)
	fill(win.RECT{Left: px(12), Top: px(39), Right: rect.Right - px(10), Bottom: px(40)}, win.RGB(54, 78, 78))
	rows := max(1, (rect.Bottom-px(44))/px(28))
	columnWidth := rect.Right / p.col
	for index, line := range p.lines {
		column, row := int32(index)/rows, int32(index)%rows
		if column >= p.col {
			break
		}
		left, y := column*columnWidth+px(16), px(40)+row*px(28)
		right := (column+1)*columnWidth - px(12)
		if line.stamina != "" {
			start := right - width(line.stamina) - px(3)
			draw(line.stamina, win.RECT{Left: start, Top: y, Right: right, Bottom: y + px(28)}, staminaColor, win.DT_RIGHT)
			right = start - px(12)
		}
		if line.weight != "" {
			start := right - width(line.weight) - px(3)
			draw(line.weight, win.RECT{Left: start, Top: y, Right: right, Bottom: y + px(28)}, accent, win.DT_RIGHT)
			right = start - px(6)
		}
		split := right
		if line.detail != "" {
			rodWidth := min(width(line.rod), (right-left)*41/100)
			split = max(left+rodWidth, right-width(line.detail)-px(8))
		}
		draw(line.rod, win.RECT{Left: left, Top: y, Right: split, Bottom: y + px(28)}, white, 0)
		color := muted
		if line.accent {
			color = accent
		}
		draw(line.detail, win.RECT{Left: split + px(6), Top: y, Right: right, Bottom: y + px(28)}, color, win.DT_RIGHT)
	}
}
