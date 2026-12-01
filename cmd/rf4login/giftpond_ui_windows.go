//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

var errGiftPondUIUnavailable = errors.New("游戏内福袋机票界面不可用")

type giftPondNativeUI struct {
	command    *exec.Cmd
	commandLog *os.File
	controlDir string
	done       chan struct{}
}

type giftPondUICommand struct {
	Show      bool   `json:"show"`
	RequestID string `json:"requestID"`
	Silver    int64  `json:"silver"`
	Gold      int64  `json:"gold"`
}

type giftPondUIChoice struct {
	RequestID string `json:"requestID"`
	Currency  string `json:"currency"`
}

type giftPondUINotify struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type giftPondUIReady struct {
	Ready bool `json:"ready"`
}

// startGiftPondNativeUI attaches frida-inject to the already-started game.
// The injected agent only renders the native RUIMessageBox; all purchase and
// ticket state remains in the server-side Portal API.
func startGiftPondNativeUI(gamePID int, gameDir, exeDir string) (*giftPondNativeUI, error) {
	injector := filepath.Join(exeDir, "gift-pond", "frida-inject.exe")
	agent := filepath.Join(exeDir, "gift-pond", "rf4_giftpond_ui_agent.js")
	if _, err := os.Stat(injector); err != nil {
		return nil, fmt.Errorf("frida-inject 缺失: %w", err)
	}
	if _, err := os.Stat(agent); err != nil {
		return nil, fmt.Errorf("福袋游戏内 UI 脚本缺失: %w", err)
	}

	controlDir := filepath.Join(gameDir, "rf4_giftpond_ui")
	if err := os.MkdirAll(controlDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建福袋 UI 控制目录失败: %w", err)
	}
	for _, name := range []string{"control.json", "choice.json", "notify.json", "ready.json"} {
		_ = os.Remove(filepath.Join(controlDir, name))
	}

	cmd := exec.Command(
		injector,
		"-p", strconv.Itoa(gamePID),
		"-s", agent,
		"-R", "v8",
	)
	cmd.Dir = gameDir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	logFile, err := os.OpenFile(
		filepath.Join(controlDir, "frida-inject.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0o600,
	)
	if err != nil {
		return nil, fmt.Errorf("创建 frida-inject 日志失败: %w", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return nil, fmt.Errorf("启动 frida-inject 失败: %w", err)
	}

	ui := &giftPondNativeUI{
		command:    cmd,
		commandLog: logFile,
		controlDir: controlDir,
		done:       make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		logFile.Close()
		close(ui.done)
	}()
	return ui, nil
}

func (u *giftPondNativeUI) Close() {
	if u == nil {
		return
	}
	select {
	case <-u.done:
	default:
		if u.command != nil && u.command.Process != nil {
			_ = u.command.Process.Kill()
		}
	}
	_ = os.Remove(filepath.Join(u.controlDir, "control.json"))
	_ = os.Remove(filepath.Join(u.controlDir, "choice.json"))
	_ = os.Remove(filepath.Join(u.controlDir, "notify.json"))
	_ = os.Remove(filepath.Join(u.controlDir, "ready.json"))
}

func (u *giftPondNativeUI) notify(text string) error {
	if u == nil {
		return errGiftPondUIUnavailable
	}
	if text == "" {
		return nil
	}
	select {
	case <-u.done:
		return errGiftPondUIUnavailable
	default:
	}
	return writeGiftPondUIJSON(filepath.Join(u.controlDir, "notify.json"), giftPondUINotify{
		ID:   strconv.FormatInt(time.Now().UnixNano(), 10),
		Text: text,
	})
}

func (u *giftPondNativeUI) prompt(
	ctx context.Context,
	requestID string,
	silver, gold int64,
) (string, error) {
	if u == nil {
		return "", errGiftPondUIUnavailable
	}
	readyCtx, cancelReady := context.WithTimeout(ctx, 5*time.Second)
	defer cancelReady()
	for {
		if fileReady(filepath.Join(u.controlDir, "ready.json")) {
			break
		}
		select {
		case <-readyCtx.Done():
			return "", errGiftPondUIUnavailable
		case <-u.done:
			return "", errGiftPondUIUnavailable
		case <-time.After(100 * time.Millisecond):
		}
	}

	choicePath := filepath.Join(u.controlDir, "choice.json")
	controlPath := filepath.Join(u.controlDir, "control.json")
	_ = os.Remove(choicePath)
	if err := writeGiftPondUIJSON(controlPath, giftPondUICommand{
		Show:      true,
		RequestID: requestID,
		Silver:    silver,
		Gold:      gold,
	}); err != nil {
		return "", err
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if raw, err := os.ReadFile(choicePath); err == nil {
			var choice giftPondUIChoice
			if json.Unmarshal(raw, &choice) == nil &&
				choice.RequestID == requestID &&
				(choice.Currency == "silver" || choice.Currency == "gold" || choice.Currency == "cancel") {
				_ = os.Remove(choicePath)
				_ = os.Remove(controlPath)
				return choice.Currency, nil
			}
		}
		select {
		case <-ctx.Done():
			_ = os.Remove(controlPath)
			return "", ctx.Err()
		case <-u.done:
			return "", errGiftPondUIUnavailable
		case <-ticker.C:
		}
	}
}

func writeGiftPondUIJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tmp, path)
}

func fileReady(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var ready giftPondUIReady
	return json.Unmarshal(raw, &ready) == nil && ready.Ready
}
