//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lxn/walk"
	ui "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"
)

// exe 旁的文件
var (
	exeDir        string
	cfgPath       string
	caPath        string
	proxyCertPath string
	proxyKeyPath  string
	logPath       string
	hostsPath     = `C:\Windows\System32\drivers\etc\hosts`
)

// logFile 始终落盘：GUI 程序没有控制台，静默退出只能靠日志诊断。
func logFilef(format string, args ...any) {
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...))
}

func fatal(msg string, err error) {
	logFilef("致命错误: %s: %v", msg, err)
	walk.MsgBox(nil, "RF4 登陆器启动失败", fmt.Sprintf("%s: %v\n\n详见同目录 rf4login.log", msg, err),
		walk.MsgBoxIconError)
	os.Exit(1)
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		exe = os.Args[0]
	}
	exeDir = filepath.Dir(exe)
	cfgPath = filepath.Join(exeDir, "config.json")
	caPath = filepath.Join(exeDir, "ca.crt")
	proxyCertPath = filepath.Join(exeDir, "proxy.crt")
	proxyKeyPath = filepath.Join(exeDir, "proxy.key")
	logPath = filepath.Join(exeDir, "rf4login.log")
	logFilef("启动，exe=%s", exe)

	// hosts 是整台机器共享的，避免多个登录器同时覆盖或清理同一个块。
	mutexName, err := windows.UTF16PtrFromString(`Global\RF4LoginHostsSession`)
	if err != nil {
		fatal("创建登录器会话锁失败", err)
	}
	instance, err := windows.CreateMutex(nil, false, mutexName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(instance)
		fatal("登录器已在运行", err)
	}
	if err != nil {
		fatal("创建登录器会话锁失败", err)
	}
	defer windows.CloseHandle(instance)
	if err := applyHostsBlock(hostsPath, ""); err != nil {
		fatal("清理上次的游戏域名映射失败", err)
	}

	protector := dpapiProtector{}
	cfg, err := LoadConfig(cfgPath, protector)
	if err != nil {
		logFilef("配置读取失败（按空配置继续）: %v", err)
		cfg = &Config{}
	}
	var rememberedUser, rememberedPassword string
	if cfg.RememberPassword {
		rememberedUser = cfg.Username
		rememberedPassword, err = cfg.Password(protector)
		if err != nil {
			logFilef("读取已保存密码失败: %v", err)
		}
	}

	var mw *walk.MainWindow
	var userEd, passEd *walk.LineEdit
	var remember *walk.CheckBox
	var loginBtn, passwordView *walk.PushButton
	var status *walk.TextLabel
	navy := walk.RGB(22, 42, 64)
	muted := walk.RGB(75, 92, 110)
	if err := (ui.MainWindow{
		AssignTo:   &mw,
		Title:      "RF4 登录器",
		Size:       ui.Size{Width: 420, Height: 370},
		MinSize:    ui.Size{Width: 380, Height: 350},
		Background: ui.SolidColorBrush{Color: walk.RGB(247, 250, 253)},
		Font:       ui.Font{Family: "Microsoft YaHei UI", PointSize: 10},
		Layout:     ui.VBox{Margins: ui.Margins{Left: 28, Top: 22, Right: 28, Bottom: 20}, Spacing: 9},
		Children: []ui.Widget{
			ui.TextLabel{Text: "Russian Fishing 4", TextColor: navy, Font: ui.Font{Family: "Segoe UI", PointSize: 23, Bold: true}},
			ui.Composite{Layout: ui.VBox{MarginsZero: true, Spacing: 4}, Children: []ui.Widget{
				ui.TextLabel{Text: "账号", TextColor: navy},
				ui.LineEdit{AssignTo: &userEd, Text: rememberedUser, MinSize: ui.Size{Height: 30}},
			}},
			ui.Composite{Layout: ui.VBox{MarginsZero: true, Spacing: 4}, Children: []ui.Widget{
				ui.TextLabel{Text: "密码", TextColor: navy},
				ui.Composite{Layout: ui.HBox{MarginsZero: true, Spacing: 6}, Children: []ui.Widget{
					ui.LineEdit{AssignTo: &passEd, Text: rememberedPassword, PasswordMode: true, MinSize: ui.Size{Height: 30}},
					ui.PushButton{
						AssignTo: &passwordView, Text: "👁", ToolTipText: "显示密码",
						Accessibility: ui.Accessibility{Name: "显示或隐藏密码"},
						Font:          ui.Font{Family: "Segoe UI Symbol", PointSize: 13},
						MinSize:       ui.Size{Width: 38, Height: 30},
						MaxSize:       ui.Size{Width: 38},
					},
				}},
			}},
			ui.CheckBox{AssignTo: &remember, Text: "记住密码", Checked: cfg.RememberPassword},
			ui.PushButton{AssignTo: &loginBtn, Text: "登录", MinSize: ui.Size{Height: 36}},
			ui.TextLabel{AssignTo: &status, TextColor: muted, NoPrefix: true, MinSize: ui.Size{Width: 1, Height: 32}},
			ui.VSpacer{},
		},
	}).Create(); err != nil {
		fatal("创建登录窗口失败（检查 exe.manifest 是否与 exe 同目录）", err)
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
	report := func(message string, failed bool) {
		logFilef("%s", message)
		if lifetime.Err() == nil {
			mw.Synchronize(func() { setStatus(message, failed) })
		}
	}

	var gameSessionDone chan struct{}
	runGame := func(snapshot Config, gamePath, username, password string, keepPassword bool) {
		pool, err := LoadCAPool(caPath)
		if err != nil {
			logFilef("%v", err)
			report("无法读取服务器证书，请检查登录器同目录的 ca.crt。", true)
			return
		}
		ctx, cancel := context.WithTimeout(lifetime, 30*time.Second)
		_, uid, err := PostAccountSession(ctx, upstreamServer, username, password, pool)
		cancel()
		if err != nil {
			report(fmt.Sprintf("登录失败：%v", err), true)
			return
		}
		logFilef("认证成功（uid=%d）", uid)
		report("登录成功，正在准备游戏…", false)

		snapshot.GamePath = ""
		snapshot.Server = upstreamServer
		snapshot.Username, snapshot.PasswordCipher, snapshot.RememberPassword = "", "", false
		var preferenceWarning string
		if keepPassword {
			if err := snapshot.SetPassword(protector, password); err != nil {
				logFilef("记住密码失败: %v", err)
				preferenceWarning = "无法记住密码。"
			} else {
				snapshot.Username, snapshot.RememberPassword = username, true
			}
		}
		if err := snapshot.Save(cfgPath, protector); err != nil {
			logFilef("保存登录偏好失败: %v", err)
			preferenceWarning = "无法保存登录偏好。"
		} else if lifetime.Err() == nil {
			mw.Synchronize(func() { *cfg = snapshot })
		}

		proxyCert, err := ensureProxyCert(proxyCertPath, proxyKeyPath)
		if err != nil {
			report(fmt.Sprintf("准备本地代理证书失败：%v", err), true)
			return
		}
		// 装进系统信任区的是本地反代证书而非服务器 CA：游戏客户端只和本地
		// 反代说话；服务器 CA 私钥不出服务器。
		certCtx, cancelCert := context.WithTimeout(lifetime, 15*time.Second)
		err = ensureCAInstalled(certCtx, proxyCertPath)
		cancelCert()
		if err != nil {
			report(err.Error(), true)
			return
		}
		logFilef("本地反代证书就绪")

		if lifetime.Err() != nil {
			return
		}
		proxyCtx, stopProxy := context.WithCancel(context.Background())
		defer stopProxy()
		listener, err := startProxy(proxyCtx, proxyListenAddr, upstreamServer+":443", proxyCert, pool, logFilef)
		if err != nil {
			report(err.Error(), true)
			return
		}
		defer listener.Close()
		defer func() {
			if err := applyHostsBlock(hostsPath, ""); err != nil {
				report(fmt.Sprintf("清理游戏域名映射失败：%v", err), true)
			}
		}()
		if err := applyHostsBlock(hostsPath, renderHostsBlock(proxyLoopbackIP, loginDomains)); err != nil {
			report(err.Error(), true)
			return
		}
		logFilef("hosts 已临时映射游戏登录域名到 %s", proxyLoopbackIP)
		if lifetime.Err() != nil {
			return
		}

		cmd := exec.Command(gamePath, "-region", "CN")
		cmd.Dir = filepath.Dir(gamePath)
		if err := cmd.Start(); err != nil {
			report(fmt.Sprintf("启动游戏失败：%v", err), true)
			return
		}
		report("游戏运行中，请保持登录器开启。"+preferenceWarning, preferenceWarning != "")
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case err := <-exited:
			if err != nil {
				report(fmt.Sprintf("游戏已退出：%v", err), true)
			} else {
				report("游戏已退出。", false)
			}
		case <-lifetime.Done():
		}
	}

	setBusy := func(busy bool) {
		userEd.SetEnabled(!busy)
		passEd.SetEnabled(!busy)
		passwordView.SetEnabled(!busy)
		remember.SetEnabled(!busy)
		loginBtn.SetEnabled(!busy)
	}
	remember.CheckedChanged().Attach(func() {
		if !remember.Checked() && cfg.PasswordCipher != "" {
			forgotten := *cfg
			forgotten.Username, forgotten.PasswordCipher, forgotten.RememberPassword = "", "", false
			if err := forgotten.Save(cfgPath, protector); err != nil {
				report(fmt.Sprintf("清除已保存密码失败：%v", err), true)
			} else {
				*cfg = forgotten
			}
		}
	})
	login := func() {
		if gameSessionDone != nil {
			return
		}
		gamePath := findGameExecutable(exeDir)
		if gamePath == "" {
			setStatus(gameDirectoryHint, true)
			return
		}
		username, password := strings.TrimSpace(userEd.Text()), passEd.Text()
		if username == "" || password == "" {
			setStatus("请输入账号和密码。", true)
			return
		}
		done := make(chan struct{})
		gameSessionDone = done
		showPassword(false)
		setBusy(true)
		setStatus("正在验证账号密码…", false)
		go func(snapshot Config, keepPassword bool) {
			runGame(snapshot, gamePath, username, password, keepPassword)
			close(done)
			if lifetime.Err() == nil {
				mw.Synchronize(func() {
					gameSessionDone = nil
					setBusy(false)
					if !remember.Checked() {
						passEd.SetText("")
					}
				})
			}
		}(*cfg, remember.Checked())
	}
	loginBtn.Clicked().Attach(login)
	for _, input := range []*walk.LineEdit{userEd, passEd} {
		input.KeyDown().Attach(func(key walk.Key) {
			if key == walk.KeyReturn {
				login()
			}
		})
	}
	if findGameExecutable(exeDir) == "" {
		setStatus(gameDirectoryHint, true)
	}
	mw.Show()
	mw.Run()
	cancelLauncher()
	if gameSessionDone != nil {
		<-gameSessionDone
	}
}

const gameDirectoryHint = "请将登录器放在 rf4_x64.exe 同级目录下运行。"

func findGameExecutable(dir string) string {
	path := filepath.Join(dir, "rf4_x64.exe")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}
