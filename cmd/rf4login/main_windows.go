//go:build windows

package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lxn/walk"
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
	// 界面日志同时写文件，便于事后排查。
	logf := func(format string, args ...any) {
		logFilef(format, args...)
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

	var running atomic.Bool // 启动流程重入保护
	startGame := func() {
		if !running.CompareAndSwap(false, true) {
			return
		}
		defer running.Store(false)

		if err := saveCfg(); err != nil {
			logf("保存配置失败: %v", err)
			return
		}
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
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		token, uid, err := PostAccountSession(ctx, cfg.Server, cfg.Username, password, pool)
		if err != nil {
			logf("登录失败: %v", err)
			return
		}
		logf("认证成功（uid=%d）", uid)

		// hosts 指向本地反代：游戏客户端的 SNI 只到本机为止，云端按 SNI 的
		// 备案过滤无从命中（实测京东云对未备案域名直接 RST）。
		if err := applyHostsBlock(hostsPath, renderHostsBlock("127.0.0.1", loginDomains)); err != nil {
			logf("%v", err)
			return
		}
		logf("hosts 已指向本地反代 127.0.0.1")

		proxyCert, err := ensureProxyCert(proxyCertPath, proxyKeyPath)
		if err != nil {
			logf("准备本地反代证书失败: %v", err)
			return
		}
		// 装进系统信任区的是本地反代证书而非服务器 CA：游戏客户端只和本地
		// 反代说话；服务器 CA 私钥不出服务器。
		if err := ensureCAInstalled(proxyCertPath); err != nil {
			logf("%v", err)
			return
		}
		logf("本地反代证书就绪")

		if err := startProxy(proxyListenAddr, upstreamServer+":443", proxyCert, pool, logf); err != nil {
			logf("%v", err)
			return
		}

		enabled, err := pondStatus(ctx, upstreamServer, pool)
		if err != nil {
			logf("读取福袋池塘状态失败: %v", err)
			return
		}
		if err := ensureGameStopped(); err != nil {
			logf("%v", err)
			return
		}
		if enabled && !cfg.GiftPondConsent {
			accepted := awaitPondConsent(mw.Synchronize, func() bool {
				return walk.MsgBox(mw, "福袋池塘", "为当前游戏安装福袋池塘补丁？登录器会备份原文件，活动关闭时在下次启动前还原。", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) == walk.DlgCmdYes
			})
			if !accepted {
				logf("已取消启动游戏")
				return
			}
			cfg.GiftPondConsent = true
			if err := cfg.Save(cfgPath, protector); err != nil {
				cfg.GiftPondConsent = false
				logf("保存补丁安装授权失败: %v", err)
				return
			}
		}
		if err := syncPondFiles(filepath.Dir(cfg.GamePath), filepath.Join(exeDir, "gift-pond"), pondFiles, enabled); err != nil {
			logf("处理福袋池塘补丁失败: %v", err)
			return
		}
		cmd := exec.Command(cfg.GamePath, "-region", "CN")
		cmd.Dir = filepath.Dir(cfg.GamePath)
		if err := cmd.Start(); err != nil {
			logf("启动游戏失败: %v", err)
			return
		}
		logf("游戏已启动")
		var nativeUI *giftPondNativeUI
		if enabled {
			var uiErr error
			nativeUI, uiErr = startGiftPondNativeUI(cmd.Process.Pid, filepath.Dir(cfg.GamePath), exeDir)
			if uiErr != nil {
				logf("游戏内福袋 UI 注入不可用，将回退到登录器弹窗: %v", uiErr)
			}
		}
		watchCtx, stopWatcher := context.WithCancel(context.Background())
		if enabled {
			go func() {
				err := watchGiftPondPurchases(watchCtx, mw, cfg.Server, cfg.Username, password, token, pool, nativeUI, logf)
				if err != nil && watchCtx.Err() == nil {
					logf("福袋机票确认监听失败: %v", err)
				}
			}()
		}
		go func() {
			_ = cmd.Wait()
			stopWatcher()
			nativeUI.Close()
			logf("游戏已退出")
		}()
	}

	saveBtn.Clicked().Attach(func() {
		if err := saveCfg(); err != nil {
			logf("保存配置失败: %v", err)
			return
		}
		logf("配置已保存")
	})
	startBtn.Clicked().Attach(func() { go startGame() })

	// 自动启动必须挂在 Starting 事件上：消息循环跑起来之后 Synchronize 才不会阻塞，
	// 否则窗口还没显示就死锁，表现为"双击没反应"。
	autoStart := cfg.Server != "" && cfg.Username != "" && cfg.PasswordCipher != "" && cfg.GamePath != ""
	mw.Starting().Attach(func() {
		logFilef("窗口已显示，消息循环启动")
		if autoStart {
			go startGame()
		} else {
			go logf("首次使用：填写账号、密码和游戏路径，点「保存配置」")
		}
	})
	// 命令式 NewMainWindow 创建风格不含 WS_VISIBLE，必须显式 Show；
	// 否则窗口以隐藏状态进消息循环，表现为"双击没反应"。
	mw.Show()
	mw.Run()
}

func giftPondDialogCurrency(result int) string {
	switch result {
	case walk.DlgCmdYes:
		return "silver"
	case walk.DlgCmdNo:
		return "gold"
	default:
		return "cancel"
	}
}

func watchGiftPondPurchases(
	ctx context.Context,
	owner *walk.MainWindow,
	server string,
	username string,
	password string,
	token string,
	pool *x509.CertPool,
	nativeUI *giftPondNativeUI,
	logf func(string, ...any),
) error {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	lastRequestID := ""
	lastNotificationID := ""
	refreshAt := time.Now().Add(50 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if time.Now().After(refreshAt) {
			loginCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			refreshed, _, err := PostAccountSession(loginCtx, server, username, password, pool)
			cancel()
			if err != nil {
				logf("刷新福袋机票登录会话失败: %v", err)
				refreshAt = time.Now().Add(30 * time.Second)
			} else {
				token = refreshed
				refreshAt = time.Now().Add(50 * time.Minute)
			}
		}
		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		state, err := GetGiftPondPending(requestCtx, server, token, pool)
		cancel()
		if err != nil {
			refreshAt = time.Now()
			continue
		}
		if notification := state.Notification; notification != nil &&
			notification.ID != "" &&
			notification.ID != lastNotificationID {
			lastNotificationID = notification.ID
			if nativeUI != nil {
				if err := nativeUI.notify(notification.Text); err != nil {
					logf("游戏内福袋通知发送失败: %v", err)
				}
			} else {
				logf("游戏内福袋通知不可用: %s", notification.Text)
			}
		}
		requestID := state.RequestID
		if requestID == "" || requestID == lastRequestID {
			continue
		}
		lastRequestID = requestID
		currency := "cancel"
		nativePrompted := false
		if nativeUI != nil {
			promptCtx, cancelPrompt := context.WithTimeout(ctx, 40*time.Second)
			selected, promptErr := nativeUI.prompt(promptCtx, requestID, 100_000, 5)
			cancelPrompt()
			switch {
			case promptErr == nil:
				currency = selected
				nativePrompted = true
			case errors.Is(promptErr, errGiftPondUIUnavailable):
				logf("游戏内福袋 UI 尚未就绪，回退到登录器弹窗: %v", promptErr)
			default:
				logf("游戏内福袋 UI 选择超时或失败: %v", promptErr)
				nativePrompted = true
			}
		}
		if !nativePrompted {
			choice := awaitPondChoice(owner.Synchronize, func() int {
				_ = owner.Activate()
				return walk.MsgBox(owner, "福袋池塘机票",
					"进入福袋池塘需要购买飞机票。\n\n"+
						"点击“是”：支付 100000 银币\n"+
						"点击“否”：支付 5 金币\n"+
						"点击“取消”：暂不进入\n\n"+
						"机票有效期为 30 分钟。",
					walk.MsgBoxYesNoCancel|walk.MsgBoxIconQuestion)
			})
			currency = giftPondDialogCurrency(choice)
		}
		requestCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		err = ResolveGiftPondPurchase(requestCtx, server, token, requestID, currency, pool)
		cancel()
		if err != nil {
			logf("福袋机票购买失败: %v", err)
			owner.Synchronize(func() {
				_ = walk.MsgBox(owner, "福袋机票购买失败", err.Error(), walk.MsgBoxOK|walk.MsgBoxIconError)
			})
			requestCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
			_ = ResolveGiftPondPurchase(requestCtx, server, token, requestID, "cancel", pool)
			cancel()
			continue
		}
		if currency == "cancel" {
			logf("已取消购买福袋池塘机票")
		} else {
			logf("福袋池塘机票购买成功，正在继续进入")
		}
	}
}
