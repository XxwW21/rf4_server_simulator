//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed equipment_pack.json
var equipmentPackManifest []byte

const supportedEquipmentAssembly = "8a6d9e6c1375d03cbd215881bb2f1e92be3b4a8a34a990eb7c9f4a7379344971"

type equipmentFile struct {
	Path           string `json:"path"`
	SHA256         string `json:"sha256"`
	AmethystSHA256 string `json:"amethyst_sha256,omitempty"`
}

type equipmentUpdate struct {
	entry       equipmentFile
	destination string
	staged      string
	backup      string
	installed   bool
}

func updateEquipmentPack(ctx context.Context, gameDir, launcher string, update func(string), online ...map[string]bool) error {
	dir, err := filepath.EvalSymlinks(gameDir)
	if err != nil {
		return err
	}
	assembly, err := fileSHA256(filepath.Join(dir, "GameAssembly.dll"))
	if err != nil || assembly != supportedEquipmentAssembly {
		return errors.New("限定装备启动器需要完整的 4.0.25034 客户端")
	}

	var entries []equipmentFile
	if err := json.Unmarshal(equipmentPackManifest, &entries); err != nil || len(entries) == 0 {
		return errors.New("启动器内的限定装备资源清单损坏")
	}
	want := make(map[string]struct{}, len(entries))
	var changes []equipmentUpdate
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := want[entry.Path]; ok {
			return fmt.Errorf("限定装备资源清单含重复路径 %s", entry.Path)
		}
		want[entry.Path] = struct{}{}
		if len(online) > 0 && online[0][entry.Path] {
			continue
		}
		destination, err := equipmentDestination(dir, entry.Path)
		if err != nil {
			return err
		}
		hash, err := fileSHA256(destination)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取资源 %s: %w", entry.Path, err)
		}
		if hash == entry.SHA256 || (entry.AmethystSHA256 != "" && hash == entry.AmethystSHA256) {
			continue
		}
		changes = append(changes, equipmentUpdate{entry: entry, destination: destination})
	}
	if len(changes) == 0 {
		return nil
	}

	if err := checkGameClosed(filepath.Join(dir, "rf4_x64.exe")); err != nil {
		return err
	}
	archive, err := zip.OpenReader(launcher)
	if err != nil {
		return fmt.Errorf("启动器内的限定装备资源包无法读取，请重新下载 EXE: %w", err)
	}
	defer archive.Close()
	contents := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		if _, ok := want[file.Name]; !ok || contents[file.Name] != nil || !file.Mode().IsRegular() {
			return fmt.Errorf("限定装备资源包含无效条目 %s", file.Name)
		}
		contents[file.Name] = file
	}
	if len(contents) != len(entries) {
		return errors.New("限定装备资源包缺少文件")
	}

	work, err := os.MkdirTemp(dir, ".rf4-pikachu-")
	if err != nil {
		return fmt.Errorf("创建资源更新目录: %w", err)
	}
	keepBackups := false
	defer func() {
		if !keepBackups {
			_ = os.RemoveAll(work)
		}
	}()
	for i := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := &changes[i]
		update(fmt.Sprintf("正在安装限定装备资源（%d/%d）", i+1, len(changes)))
		item.staged = filepath.Join(work, fmt.Sprintf("new-%d", i))
		if err := stageEquipmentFile(ctx, contents[item.entry.Path], item.staged, item.entry.SHA256); err != nil {
			return fmt.Errorf("安装资源 %s: %w", item.entry.Path, err)
		}
	}
	if err := checkGameClosed(filepath.Join(dir, "rf4_x64.exe")); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	for i := range changes {
		item := &changes[i]
		if err := applyEquipmentFile(item, filepath.Join(work, fmt.Sprintf("old-%d", i))); err != nil {
			if restoreErr := restoreEquipmentFiles(changes[:i+1]); restoreErr != nil {
				keepBackups = true
				return fmt.Errorf("替换 %s 失败，原资源保留在 %s: %w", item.entry.Path, work, errors.Join(err, restoreErr))
			}
			return fmt.Errorf("替换资源 %s: %w", item.entry.Path, err)
		}
	}
	return nil
}

func equipmentDestination(dir, name string) (string, error) {
	if path.Clean(name) != name || !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:") || name == "." {
		return "", fmt.Errorf("无效的限定装备资源路径 %q", name)
	}
	dest := filepath.Join(dir, filepath.FromSlash(name))
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return "", fmt.Errorf("游戏资源目录不完整: %w", err)
	}
	relative, err := filepath.Rel(dir, parent)
	if err != nil || !filepath.IsLocal(relative) {
		return "", fmt.Errorf("限定装备资源路径越过游戏目录: %s", name)
	}
	info, err := os.Lstat(dest)
	if err == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("目标资源不是普通文件: %s", name)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return dest, nil
}

type equipmentCopyReader struct {
	context.Context
	io.Reader
}

func (r equipmentCopyReader) Read(dst []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(dst)
}

func stageEquipmentFile(ctx context.Context, asset *zip.File, name, want string) error {
	source, err := asset.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.Create(name)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(target, hash), equipmentCopyReader{ctx, source})
	if err := errors.Join(copyErr, target.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		return errors.New("资源校验失败")
	}
	return nil
}

func applyEquipmentFile(item *equipmentUpdate, backup string) error {
	if err := os.Rename(item.destination, backup); err == nil {
		item.backup = backup
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(item.staged, item.destination); err != nil {
		return err
	}
	item.installed = true
	return nil
}

func restoreEquipmentFiles(items []equipmentUpdate) error {
	var result error
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.backup != "" {
			result = errors.Join(result, os.Rename(item.backup, item.destination))
		} else if item.installed {
			result = errors.Join(result, os.Remove(item.destination))
		}
	}
	return result
}

func checkGameClosed(gamePath string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return fmt.Errorf("检查游戏进程: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	var process windows.ProcessEntry32
	process.Size = uint32(unsafe.Sizeof(process))
	for err = windows.Process32First(snapshot, &process); err == nil; err = windows.Process32Next(snapshot, &process) {
		if !strings.EqualFold(windows.UTF16ToString(process.ExeFile[:]), filepath.Base(gamePath)) {
			continue
		}
		handle, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, process.ProcessID)
		if errors.Is(openErr, windows.ERROR_INVALID_PARAMETER) {
			continue
		}
		if openErr != nil {
			return fmt.Errorf("检查正在运行的 RF4 游戏: %w", openErr)
		}
		name := make([]uint16, 32768)
		size := uint32(len(name))
		queryErr := windows.QueryFullProcessImageName(handle, 0, &name[0], &size)
		_ = windows.CloseHandle(handle)
		if queryErr != nil {
			return fmt.Errorf("查询正在运行的 RF4 游戏位置: %w", queryErr)
		}
		running, resolveErr := filepath.EvalSymlinks(windows.UTF16ToString(name[:size]))
		if resolveErr == nil && strings.EqualFold(running, gamePath) {
			return errors.New("请先退出当前 RF4 游戏，再运行限定装备启动器")
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return fmt.Errorf("读取游戏进程列表: %w", err)
	}
	return nil
}
