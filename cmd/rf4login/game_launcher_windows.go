//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/lxn/walk"
	ui "github.com/lxn/walk/declarative"
	"golang.org/x/sys/windows"

	"rf4server/internal/componentupdate"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == installLauncherArg {
		if err := installLauncherUpgrade(os.Args[2:]); err != nil {
			walk.MsgBox(nil, "RF4 启动器更新", err.Error(), walk.MsgBoxIconError)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--enroll" {
		if err := runEnrollment(); err != nil {
			walk.MsgBox(nil, "RF4 账号启用失败", err.Error(), walk.MsgBoxIconError)
		}
		return
	}
	if err := runGameLauncher(os.Args[1:]); err != nil {
		walk.MsgBox(nil, "RF4 启动失败", err.Error(), walk.MsgBoxIconError)
	}
}

func runGameLauncher(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	gamePath := findGameExecutable(dir)
	if gamePath == "" {
		return errors.New(gameDirectoryHint)
	}
	lockName, err := windows.UTF16PtrFromString(`Global\RF4LoginHostsSession`)
	if err != nil {
		return err
	}
	lock, err := windows.CreateMutex(nil, false, lockName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(lock)
		return errors.New("请先关闭正在运行的 RF4 启动器")
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)

	var upgrade func(context.Context, componentupdate.LauncherUpgrade) error
	if onlineOnly && (len(args) == 0 || args[0] != skipLauncherUpdateArg) {
		upgrade = func(ctx context.Context, release componentupdate.LauncherUpgrade) error {
			return prepareLauncherUpgrade(ctx, exe, lock, release)
		}
	}
	if len(args) == 2 && (args[0] == resumeLauncherArg || args[0] == skipLauncherUpdateArg) {
		defer cleanupLauncherStage(dir, args[1])
	}

	hostsPath := filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	if err := applyHostsBlock(hostsPath, ""); err != nil {
		return err
	}
	localAppData, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	stateDir := filepath.Join(localAppData, "RF4Login")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(stateDir, "rf4login.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	report := log.New(logFile, "", log.Ltime|log.Lmicroseconds)

	var mw *walk.MainWindow
	var status *walk.TextLabel
	initialStatus := "正在准备游戏连接…"
	if len(args) > 0 && args[0] == skipLauncherUpdateArg {
		initialStatus = "本次启动器更新未完成，正在使用当前版本…"
	}
	if err := (ui.MainWindow{
		AssignTo: &mw, Title: "RF4 启动器 " + currentLauncherVersion(), Size: ui.Size{Width: 395, Height: 175},
		Font:   ui.Font{Family: "Microsoft YaHei UI", PointSize: 10},
		Layout: ui.VBox{Margins: ui.Margins{Left: 24, Top: 18, Right: 24, Bottom: 16}, Spacing: 8},
		Children: []ui.Widget{
			ui.TextLabel{Text: "Russian Fishing 4", Font: ui.Font{Family: "Segoe UI", PointSize: 18, Bold: true}},
			ui.TextLabel{AssignTo: &status, Text: initialStatus, MinSize: ui.Size{Width: 1, Height: 38}, NoPrefix: true},
			ui.VSpacer{},
		},
	}).Create(); err != nil {
		return err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	defer cancel()
	var done chan struct{}
	mw.Starting().Attach(func() {
		finished := make(chan struct{})
		done = finished
		go func() {
			defer close(finished)
			update := func(message string) {
				report.Print(message)
				if lifetime.Err() == nil {
					mw.Synchronize(func() { _ = status.SetText(message) })
				}
			}
			err := startNativeGame(lifetime, dir, stateDir, hostsPath, gamePath, mw, report.Printf, update, upgrade)
			if lifetime.Err() != nil {
				return
			}
			if err != nil {
				update("启动失败：" + err.Error())
			} else {
				mw.Synchronize(func() { _ = mw.Close() })
			}
		}()
	})
	mw.Show()
	mw.Run()
	cancel()
	if done != nil {
		<-done
	}
	return nil
}

func startNativeGame(ctx context.Context, dir, stateDir, hostsPath, gamePath string, owner *walk.MainWindow, logf func(string, ...any), update func(string), upgrade func(context.Context, componentupdate.LauncherUpgrade) error) error {
	pool, err := loadReleaseCAPool(dir)
	if err != nil {
		return fmt.Errorf("加载服务器证书: %w", err)
	}
	if err := restoreWorkshopOverlay(ctx, gamePath); err != nil {
		return fmt.Errorf("恢复上次工坊资源: %w", err)
	}
	update("正在检查游戏商店补丁…")
	scripts, equipment, scenePatch, err := checkComponentUpdates(ctx, dir, stateDir, gamePath, pool, owner, update, upgrade)
	if errors.Is(err, componentupdate.ErrLauncherRestart) {
		update("正在重启到已验证的新版启动器…")
		return nil
	}
	if err != nil {
		return err
	}
	patch, err := prepareStorePatch(gamePath, scripts, equipment)
	if err != nil {
		return fmt.Errorf("准备商店补丁: %w", err)
	}
	var bridge *storeBridge
	var storeSession string
	if patch != nil {
		bridge, err = newStoreBridge(pool, upstreamServer, logf)
		if err != nil {
			return fmt.Errorf("启动本地商店连接: %w", err)
		}
		defer bridge.close()
		storeSession = bridge.secret
	}
	update("正在验证限定装备资源…")
	launcher, err := os.Executable()
	if err != nil {
		return err
	}
	if err := updateEquipmentPack(ctx, dir, launcher, update, equipment); err != nil {
		return err
	}
	if err := installAmethystPack(ctx, gamePath, update, equipment); err != nil {
		return fmt.Errorf("安装紫水晶装备资源: %w", err)
	}
	if err := installLuckyJunction(ctx, gamePath, scenePatch, update); err != nil {
		if !errors.Is(err, errResourceBaseMismatch) {
			return fmt.Errorf("安装挪威海老虎机: %w", err)
		}
		logf("保留现有挪威海场景：%v", err)
	}
	if patch != nil {
		var items map[string]string
		if patch.supportedAssembly {
			update("正在安装工坊强化资源…")
			items, err = installWorkshopOverlay(ctx, gamePath)
			if errors.Is(err, errWorkshopBaseChanged) {
				logf("当前资源版本暂不启用工坊强化：%v", err)
			} else if err != nil {
				return fmt.Errorf("安装工坊强化资源: %w", err)
			}
		}
		if err := patch.installScript(items); err != nil {
			return fmt.Errorf("安装商店补丁脚本: %w", err)
		}
	}
	certPath := filepath.Join(stateDir, "proxy.crt")
	cert, err := ensureProxyCert(certPath, filepath.Join(stateDir, "proxy.key"))
	if err != nil {
		return err
	}
	certCtx, cancelCert := context.WithTimeout(ctx, 15*time.Second)
	err = ensureCAInstalled(certCtx, certPath)
	cancelCert()
	if err != nil {
		return err
	}
	proxyCtx, stopProxy := context.WithCancel(ctx)
	defer stopProxy()
	listener, err := startProxy(proxyCtx, proxyListenAddr, upstreamServer+":443", cert, pool, logf, proxyOptions{storeSession: storeSession, equipmentPack: true, bloodyHookPack: true})
	if err != nil {
		return err
	}
	defer listener.Close()
	defer func() {
		if err := applyHostsBlock(hostsPath, ""); err != nil {
			logf("清理游戏域名映射失败: %v", err)
		}
	}()
	if err := applyHostsBlock(hostsPath, renderHostsBlock(proxyLoopbackIP, loginDomains)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(gamePath, "-region", "CN")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	if patch != nil {
		bridge.serve(ctx, cmd.Process.Pid)
		if err := patch.attach(ctx, cmd.Process.Pid, bridge, logf); err != nil {
			_ = cmd.Process.Kill()
			<-exited
			return fmt.Errorf("加载商店补丁: %w", err)
		}
	}
	update("请在游戏界面登录。游玩期间请保持此窗口开启。")
	select {
	case err := <-exited:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
