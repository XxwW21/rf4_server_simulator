//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type vengaAsset struct {
	Path   string     `json:"path"`
	Before string     `json:"before"`
	After  string     `json:"after"`
	Pieces [][3]int64 `json:"pieces"` // Source selector, offset, length.
}

func installVengaAmethyst(ctx context.Context, gamePath string, status func(string)) error {
	payload, err := storePatchAssets.ReadFile("patchpayload/venga_amethyst.zip")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return applyVengaAmethyst(ctx, gamePath, payload, status)
}

func applyVengaAmethyst(ctx context.Context, gamePath string, payload []byte, status func(string)) error {
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	manifest, err := archive.Open("manifest.json")
	if err != nil {
		return err
	}
	var assets []vengaAsset
	err = json.NewDecoder(manifest).Decode(&assets)
	_ = manifest.Close()
	if err != nil {
		return err
	}
	expected := []string{"rf4_x64_Data/Data/reels_beluga", "rf4_x64_Data/resources.assets", "rf4_x64_Data/globalgamemanagers", "package.conf"}
	if len(assets) != len(expected) {
		return errors.New("Venga 资源清单不完整")
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(gamePath))
	if err != nil {
		return err
	}
	gamePath = filepath.Join(dir, filepath.Base(gamePath))
	type update struct {
		asset                       vengaAsset
		destination, staged, backup string
	}
	var changes []update
	for i, asset := range assets {
		if asset.Path != expected[i] {
			return fmt.Errorf("Venga 资源清单含未知路径 %q", asset.Path)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		destination := filepath.Join(dir, filepath.FromSlash(asset.Path))
		resolved, err := filepath.EvalSymlinks(destination)
		if err != nil || !strings.EqualFold(resolved, destination) {
			return fmt.Errorf("Venga 资源必须是游戏目录内的普通文件 %s", asset.Path)
		}
		info, err := os.Lstat(destination)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("读取 Venga 基础资源失败 %s", asset.Path)
		}
		digest, err := fileSHA256(destination)
		if err != nil {
			return err
		}
		switch digest {
		case asset.After:
		case asset.Before:
			changes = append(changes, update{asset: asset, destination: destination})
		default:
			return fmt.Errorf("Venga 补丁与本机资源版本不匹配 %s", asset.Path)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	if err := vengaGameClosed(gamePath); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".rf4-venga-")
	if err != nil {
		return err
	}
	keepBackup := false
	defer func() {
		if !keepBackup {
			_ = os.RemoveAll(work)
		}
	}()
	for i := range changes {
		change := &changes[i]
		status(fmt.Sprintf("正在安装 Venga Amethyst 资源（%d/%d）", i+1, len(changes)))
		change.staged = filepath.Join(work, fmt.Sprintf("new-%d", i))
		change.backup = filepath.Join(work, fmt.Sprintf("old-%d", i))
		if err := stageVengaAsset(ctx, archive, change.asset, change.destination, change.staged); err != nil {
			return fmt.Errorf("生成 %s: %w", change.asset.Path, err)
		}
		if err := backupVengaAsset(ctx, change.destination, change.backup); err != nil {
			return fmt.Errorf("备份 %s: %w", change.asset.Path, err)
		}
	}
	if err := vengaGameClosed(gamePath); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, change := range changes {
		if err := os.Rename(change.staged, change.destination); err != nil {
			var rollbackErr error
			for j := i - 1; j >= 0; j-- {
				rollbackErr = errors.Join(rollbackErr, os.Rename(changes[j].backup, changes[j].destination))
			}
			if rollbackErr != nil {
				keepBackup = true
				return fmt.Errorf("恢复资源失败，原文件位于 %s: %w", work, errors.Join(err, rollbackErr))
			}
			return err
		}
	}
	return nil
}

func backupVengaAsset(ctx context.Context, source, destination string) error {
	if err := os.Link(source, destination); err == nil {
		return nil
	}
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	backup, err := os.Create(destination)
	if err != nil {
		return err
	}
	_, err = io.Copy(backup, vengaPatchReader{ctx, file})
	return errors.Join(err, backup.Close())
}

func stageVengaAsset(ctx context.Context, archive *zip.Reader, asset vengaAsset, source, destination string) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	literals, err := fs.ReadFile(archive, asset.Path+".data")
	if err != nil {
		return err
	}
	target, err := os.Create(destination)
	if err != nil {
		return err
	}
	defer target.Close()
	hash := sha256.New()
	out := io.MultiWriter(target, hash)
	buf := make([]byte, 1<<20)
	for _, piece := range asset.Pieces {
		selector, offset, size := piece[0], piece[1], piece[2]
		var input io.ReaderAt = file
		bound := info.Size()
		if selector == 1 {
			input, bound = bytes.NewReader(literals), int64(len(literals))
		}
		if selector < 0 || selector > 1 || offset < 0 || size <= 0 || offset > bound || size > bound-offset {
			return errors.New("Venga 补丁数据范围无效")
		}
		reader := vengaPatchReader{ctx, io.NewSectionReader(input, offset, size)}
		if _, err := io.CopyBuffer(out, reader, buf); err != nil {
			return err
		}
	}
	if digest := hex.EncodeToString(hash.Sum(nil)); digest != asset.After {
		return errors.New("Venga 资源校验失败")
	}
	return target.Close()
}

type vengaPatchReader struct {
	context.Context
	io.Reader
}

func (r vengaPatchReader) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func vengaGameClosed(gamePath string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(gamePath)) {
			continue
		}
		handle, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if errors.Is(openErr, windows.ERROR_INVALID_PARAMETER) {
			continue
		}
		if openErr != nil {
			return openErr
		}
		var name [32768]uint16
		size := uint32(len(name))
		queryErr := windows.QueryFullProcessImageName(handle, 0, &name[0], &size)
		_ = windows.CloseHandle(handle)
		if queryErr != nil {
			return queryErr
		}
		if strings.EqualFold(windows.UTF16ToString(name[:size]), gamePath) {
			return errors.New("请先退出 RF4 再安装 Venga Amethyst 资源")
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	return nil
}
