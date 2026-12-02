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
	// 服务器地址硬编码，忽略配置文件中的历史值。
	cfg.Server = upstreamServer

	mw, err := walk.NewMainWindow()
	if err != nil {
		// 最常见原因：rf4login.exe.manifest 没和 exe 放在一起（comctl32 v6 缺失）
		fatal("创建窗口失败（检查 rf4login.exe.manifest 是否与 exe 同目录）", err)
	}
	mw.SetTitle("RF4 登陆器")
	mw.SetSize(walk.Size{Width: 560, Height: 460})
	mw.SetLayout(walk.NewVBoxLayout())

	mkRow := func(label string) *walk.LineEdit {
		row, err := walk.NewComposite(mw)
		if err != nil {
			fatal("创建界面失败", err)
		}
		row.SetLayout(walk.NewHBoxLayout())
		lb, err := walk.NewLabel(row)
		if err != nil {
			fatal("创建界面元素失败", err)
		}
		lb.SetText(label)
		lb.SetMinMaxSize(walk.Size{Width: 80}, walk.Size{Width: 80})
		ed, err := walk.NewLineEdit(row)
		if err != nil {
			fatal("创建输入框失败", err)
		}
		return ed
	}
	serverEd := mkRow("服务器")
	serverEd.SetEnabled(false)
	serverEd.SetText(upstreamServer)
	userEd := mkRow("账号")
	passEd := mkRow("密码")
	passEd.SetPasswordMode(true)
	gameEd := mkRow("游戏路径")
	userEd.SetText(cfg.Username)
	gameEd.SetText(cfg.GamePath)

	logView, err := walk.NewTextEdit(mw)
	if err != nil {
		fatal("创建日志框失败", err)
	}
	logView.SetReadOnly(true)
	lifetime, cancelLauncher := context.WithCancel(context.Background())
	// 界面日志同时写文件，便于事后排查。
	logf := func(format string, args ...any) {
		logFilef(format, args...)
		if lifetime.Err() != nil {
			return
		}
		mw.Synchronize(func() {
			logView.AppendText(fmt.Sprintf(format+"\r\n", args...))
		})
	}

	btnRow, _ := walk.NewComposite(mw)
	btnRow.SetLayout(walk.NewHBoxLayout())
	saveBtn, _ := walk.NewPushButton(btnRow)
	saveBtn.SetText("保存配置")
	startBtn, _ := walk.NewPushButton(btnRow)
	startBtn.SetText("启动游戏")

	saveCfg := func() error {
		cfg.Server = strings.TrimSpace(serverEd.Text())
		cfg.Username = strings.TrimSpace(userEd.Text())
		cfg.GamePath = strings.TrimSpace(gameEd.Text())
		if pw := passEd.Text(); pw != "" {
			if err := cfg.SetPassword(protector, pw); err != nil {
				return err
			}
		}
		return cfg.Save(cfgPath, protector)
	}

	var gameSessionDone chan struct{}
	runGame := func(cfg Config) {
		password, err := cfg.Password(protector)
		if err != nil || password == "" {
			logf("请先填写并保存密码")
			return
		}
		if cfg.Server == "" || cfg.Username == "" {
			logf("请填写服务器与账号")
			return
		}
		base := filepath.Base(cfg.GamePath)
		if !filepath.IsAbs(cfg.GamePath) || !strings.EqualFold(base, "rf4_x64.exe") {
			logf("游戏路径必须是 rf4_x64.exe 的绝对路径")
			return
		}

		logf("连接 %s ...", cfg.Server)
		pool, err := LoadCAPool(caPath)
		if err != nil {
			logf("%v（ca.crt 应与登陆器放在同一目录）", err)
			return
		}
		ctx, cancel := context.WithTimeout(lifetime, 30*time.Second)
		_, uid, err := PostAccountSession(ctx, cfg.Server, cfg.Username, password, pool)
		cancel()
		if err != nil {
			logf("登录失败: %v", err)
			return
		}
		logf("认证成功（uid=%d）", uid)

		proxyCert, err := ensureProxyCert(proxyCertPath, proxyKeyPath)
		if err != nil {
			logf("准备本地反代证书失败: %v", err)
			return
		}
		// 装进系统信任区的是本地反代证书而非服务器 CA：游戏客户端只和本地
		// 反代说话；服务器 CA 私钥不出服务器。
		certCtx, cancelCert := context.WithTimeout(lifetime, 15*time.Second)
		err = ensureCAInstalled(certCtx, proxyCertPath)
		cancelCert()
		if err != nil {
			logf("%v", err)
			return
		}
		logf("本地反代证书就绪")

		if lifetime.Err() != nil {
			return
		}
		proxyCtx, stopProxy := context.WithCancel(context.Background())
		defer stopProxy()
		listener, err := startProxy(proxyCtx, proxyListenAddr, upstreamServer+":443", proxyCert, pool, logf)
		if err != nil {
			logf("%v", err)
			return
		}
		defer listener.Close()
		defer func() {
			if err := applyHostsBlock(hostsPath, ""); err != nil {
				logf("清理游戏域名映射失败: %v", err)
			}
		}()
		if err := applyHostsBlock(hostsPath, renderHostsBlock(proxyLoopbackIP, loginDomains)); err != nil {
			logf("%v", err)
			return
		}
		logf("hosts 已临时映射游戏登录域名到 %s", proxyLoopbackIP)
		if lifetime.Err() != nil {
			return
		}

		cmd := exec.Command(cfg.GamePath, "-region", "CN")
		cmd.Dir = filepath.Dir(cfg.GamePath)
		if err := cmd.Start(); err != nil {
			logf("启动游戏失败: %v", err)
			return
		}
		logf("游戏已启动")
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case err := <-exited:
			if err != nil {
				logf("游戏已退出: %v", err)
			} else {
				logf("游戏已退出")
			}
		case <-lifetime.Done():
		}
	}

	startGame := func() {
		if gameSessionDone != nil {
			select {
			case <-gameSessionDone:
			default:
				return
			}
		}
		if err := saveCfg(); err != nil {
			logf("保存配置失败: %v", err)
			return
		}
		done := make(chan struct{})
		gameSessionDone = done
		go func(snapshot Config) {
			defer close(done)
			runGame(snapshot)
		}(*cfg)
	}

	saveBtn.Clicked().Attach(func() {
		if err := saveCfg(); err != nil {
			logf("保存配置失败: %v", err)
			return
		}
		logf("配置已保存")
	})
	startBtn.Clicked().Attach(startGame)

	// 自动启动必须挂在 Starting 事件上：消息循环跑起来之后 Synchronize 才不会阻塞，
	// 否则窗口还没显示就死锁，表现为"双击没反应"。
	autoStart := cfg.Server != "" && cfg.Username != "" && cfg.PasswordCipher != "" && cfg.GamePath != ""
	mw.Starting().Attach(func() {
		logFilef("窗口已显示，消息循环启动")
		if autoStart {
			startGame()
		} else {
			go logf("首次使用：填写账号、密码和游戏路径，点「保存配置」")
		}
	})
	// 命令式 NewMainWindow 创建风格不含 WS_VISIBLE，必须显式 Show；
	// 否则窗口以隐藏状态进消息循环，表现为"双击没反应"。
	mw.Show()
	mw.Run()
	cancelLauncher()
	if gameSessionDone != nil {
		<-gameSessionDone
	}
}
