//go:build windows

package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lxn/walk"
)

// 客户端固定请求的登录域名（hosts 指向服务器 IP）。
var loginDomains = []string{"api.rf4game.ru", "api.rf4game.com"}

func main() {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	cfgPath := filepath.Join(dir, "config.json")
	caPath := filepath.Join(dir, "ca.crt")
	hostsPath := `C:\Windows\System32\drivers\etc\hosts`
	protector := dpapiProtector{}

	cfg, err := LoadConfig(cfgPath, protector)
	if err != nil {
		cfg = &Config{}
	}

	mw, err := walk.NewMainWindow()
	if err != nil {
		return
	}
	mw.SetTitle("RF4 登陆器")
	mw.SetSize(walk.Size{Width: 560, Height: 460})
	mw.SetLayout(walk.NewVBoxLayout())

	mkRow := func(label string) (*walk.LineEdit, error) {
		row, err := walk.NewComposite(mw)
		if err != nil {
			return nil, err
		}
		row.SetLayout(walk.NewHBoxLayout())
		lb, err := walk.NewLabel(row)
		if err != nil {
			return nil, err
		}
		lb.SetText(label)
		lb.SetMinMaxSize(walk.Size{Width: 80}, walk.Size{Width: 80})
		ed, err := walk.NewLineEdit(row)
		if err != nil {
			return nil, err
		}
		return ed, nil
	}
	serverEd, _ := mkRow("服务器")
	userEd, _ := mkRow("账号")
	passEd, _ := mkRow("密码")
	passEd.SetPasswordMode(true)
	gameEd, _ := mkRow("游戏路径")
	serverEd.SetText(cfg.Server)
	userEd.SetText(cfg.Username)
	gameEd.SetText(cfg.GamePath)

	logView, _ := walk.NewTextEdit(mw)
	logView.SetReadOnly(true)
	logf := func(format string, args ...any) {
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

	startGame := func() {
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
		_, uid, err := PostAccountSession(ctx, cfg.Server, cfg.Username, password, pool)
		if err != nil {
			logf("登录失败: %v", err)
			return
		}
		logf("认证成功（uid=%d）", uid)

		serverHost, _, _ := net.SplitHostPort(cfg.Server)
		if serverHost == "" {
			serverHost = cfg.Server
		}
		ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", serverHost)
		if err != nil || len(ips) == 0 {
			logf("解析服务器地址失败: %v", err)
			return
		}
		if err := applyHostsBlock(hostsPath, renderHostsBlock(ips[0].String(), loginDomains)); err != nil {
			logf("%v", err)
			return
		}
		logf("hosts 已指向 %s", ips[0])

		if err := ensureCAInstalled(caPath); err != nil {
			logf("%v", err)
			return
		}
		logf("证书就绪")

		cmd := exec.Command(cfg.GamePath, "-region", "CN")
		cmd.Dir = filepath.Dir(cfg.GamePath)
		if err := cmd.Start(); err != nil {
			logf("启动游戏失败: %v", err)
			return
		}
		logf("游戏已启动")
	}

	saveBtn.Clicked().Attach(func() {
		if err := saveCfg(); err != nil {
			logf("保存配置失败: %v", err)
			return
		}
		logf("配置已保存")
	})
	startBtn.Clicked().Attach(func() { go startGame() })

	// 配置齐全时双击即玩：自动执行一次启动流程。
	if cfg.Server != "" && cfg.Username != "" && cfg.PasswordCipher != "" && cfg.GamePath != "" {
		go startGame()
	} else {
		logf("首次使用：填写服务器、账号、密码和游戏路径，点「保存配置」")
	}
	mw.Run()
}
