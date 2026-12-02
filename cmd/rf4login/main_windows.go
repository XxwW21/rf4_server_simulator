//go:build windows && !rf4logindiag && rf4loginenroll

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lxn/walk"
	ui "github.com/lxn/walk/declarative"
)

func main() {
	if err := runEnrollment(); err != nil {
		walk.MsgBox(nil, "RF4 账号启用失败", err.Error(), walk.MsgBoxIconError)
	}
}

func runEnrollment() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	pool, err := LoadCAPool(filepath.Join(filepath.Dir(exe), "ca.crt"))
	if err != nil {
		return err
	}
	var mw *walk.MainWindow
	var userEd, passEd *walk.LineEdit
	var loginBtn, passwordView *walk.PushButton
	var status *walk.TextLabel
	navy := walk.RGB(22, 42, 64)
	muted := walk.RGB(75, 92, 110)
	if err := (ui.MainWindow{
		AssignTo:   &mw,
		Title:      "RF4 旧账号启用",
		Size:       ui.Size{Width: 420, Height: 370},
		MinSize:    ui.Size{Width: 380, Height: 350},
		Background: ui.SolidColorBrush{Color: walk.RGB(247, 250, 253)},
		Font:       ui.Font{Family: "Microsoft YaHei UI", PointSize: 10},
		Layout:     ui.VBox{Margins: ui.Margins{Left: 28, Top: 22, Right: 28, Bottom: 20}, Spacing: 9},
		Children: []ui.Widget{
			ui.TextLabel{Text: "Russian Fishing 4", TextColor: navy, Font: ui.Font{Family: "Segoe UI", PointSize: 23, Bold: true}},
			ui.Composite{Layout: ui.VBox{MarginsZero: true, Spacing: 4}, Children: []ui.Widget{
				ui.TextLabel{Text: "账号", TextColor: navy},
				ui.LineEdit{AssignTo: &userEd, MinSize: ui.Size{Height: 30}},
			}},
			ui.Composite{Layout: ui.VBox{MarginsZero: true, Spacing: 4}, Children: []ui.Widget{
				ui.TextLabel{Text: "密码", TextColor: navy},
				ui.Composite{Layout: ui.HBox{MarginsZero: true, Spacing: 6}, Children: []ui.Widget{
					ui.LineEdit{AssignTo: &passEd, PasswordMode: true, MinSize: ui.Size{Height: 30}},
					ui.PushButton{
						AssignTo: &passwordView, Text: "👁", ToolTipText: "显示密码",
						Accessibility: ui.Accessibility{Name: "显示或隐藏密码"},
						Font:          ui.Font{Family: "Segoe UI Symbol", PointSize: 13},
						MinSize:       ui.Size{Width: 38, Height: 30},
						MaxSize:       ui.Size{Width: 38},
					},
				}},
			}},
			ui.PushButton{AssignTo: &loginBtn, Text: "验证并启用", MinSize: ui.Size{Height: 36}},
			ui.TextLabel{AssignTo: &status, TextColor: muted, NoPrefix: true, MinSize: ui.Size{Width: 1, Height: 32}},
			ui.VSpacer{},
		},
	}).Create(); err != nil {
		return err
	}
	lifetime, cancelLauncher := context.WithCancel(context.Background())
	setStatus := func(message string, failed bool) {
		color := muted
		if failed {
			color = walk.RGB(157, 42, 39)
		}
		status.SetTextColor(color)
		status.SetText(message)
	}
	passwordVisible := false
	showPassword := func(visible bool) {
		passwordVisible = visible
		passEd.SetPasswordMode(!visible)
		hint := "显示密码"
		if visible {
			hint = "隐藏密码"
		}
		_ = passwordView.SetToolTipText(hint)
	}
	passwordView.Clicked().Attach(func() { showPassword(!passwordVisible) })
	defer cancelLauncher()

	running := false
	enroll := func() {
		if running {
			return
		}
		username, password := strings.TrimSpace(userEd.Text()), passEd.Text()
		if username == "" || password == "" {
			setStatus("请输入账号和密码。", true)
			return
		}
		running = true
		showPassword(false)
		userEd.SetEnabled(false)
		passEd.SetEnabled(false)
		passwordView.SetEnabled(false)
		loginBtn.SetEnabled(false)
		setStatus("正在验证账号密码…", false)
		go func() {
			ctx, cancel := context.WithTimeout(lifetime, 30*time.Second)
			defer cancel()
			_, _, err := PostAccountSession(ctx, upstreamServer, username, password, pool)
			if lifetime.Err() != nil {
				return
			}
			mw.Synchronize(func() {
				running = false
				userEd.SetEnabled(true)
				passEd.SetEnabled(true)
				passwordView.SetEnabled(true)
				loginBtn.SetEnabled(true)
				passEd.SetText("")
				if err != nil {
					setStatus(fmt.Sprintf("验证失败：%v", err), true)
					return
				}
				setStatus("账号已启用。请关闭此窗口，运行正式启动器。", false)
			})
		}()
	}
	loginBtn.Clicked().Attach(enroll)
	for _, input := range []*walk.LineEdit{userEd, passEd} {
		input.KeyDown().Attach(func(key walk.Key) {
			if key == walk.KeyReturn {
				enroll()
			}
		})
	}
	mw.Show()
	mw.Run()
	return nil
}
