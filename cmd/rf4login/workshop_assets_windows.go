//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

//go:embed workshop_enhancement.js workshoprelease
var workshopAssets embed.FS

var errWorkshopBaseChanged = errors.New("工坊资源不匹配当前客户端版本")

var workshopResourcePaths = map[string]bool{
	"rf4_x64_Data/Data/props":           true,
	"rf4_x64_Data/Data/reels_reef":      true,
	"rf4_x64_Data/Data/rods_wta":        true,
	"rf4_x64_Data/Data/reels_beluga":    true,
	"rf4_x64_Data/Data/rods_kingfisher": true,
	"rf4_x64_Data/resources.assets":     true,
	"rf4_x64_Data/globalgamemanagers":   true,
	"package.conf":                      true,
}

func restoreWorkshopOverlay(ctx context.Context, gamePath string) error {
	if _, err := os.Stat(filepath.Join(filepath.Dir(gamePath), ".rf4-workshop-production-originals")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	payload, err := workshopAssets.ReadFile("workshoprelease/equipment_enhancement.zip")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return updateWorkshopAssets(ctx, gamePath, payload, true)
}

func installWorkshopOverlay(ctx context.Context, gamePath string) (map[string]string, error) {
	payload, err := workshopAssets.ReadFile("workshoprelease/equipment_enhancement.zip")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	catalog, err := workshopAssets.ReadFile("workshoprelease/name_to_sku.json")
	if err != nil {
		return nil, err
	}
	var items map[string]string
	if err := json.Unmarshal(catalog, &items); err != nil || len(items) < 36 {
		return nil, errors.New("工坊装备名称目录无效")
	}
	if err := updateWorkshopAssets(ctx, gamePath, payload, false); err != nil {
		return nil, err
	}
	return items, nil
}

type workshopAssetEntry struct {
	Path   string     `json:"path"`
	Before string     `json:"before"`
	After  string     `json:"after"`
	Pieces [][3]int64 `json:"pieces"`
}

type workshopAssetReader struct {
	context.Context
	io.Reader
}

func (r workshopAssetReader) Read(b []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func workshopAssetDigest(ctx context.Context, path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !strings.EqualFold(path, resolved) {
		return "", fmt.Errorf("资源路径不是目标目录内的普通文件 %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, workshopAssetReader{ctx, f})
	return hex.EncodeToString(h.Sum(nil)), err
}

func workshopAssetBackup(ctx context.Context, source, target, expected string) error {
	if digest, err := workshopAssetDigest(ctx, target); err == nil {
		if digest != expected {
			return fmt.Errorf("已有备份的校验值不符 %s", target)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Stage beside the backup so a crash during the copy cannot leave a partial
	// permanent backup. The live client asset is subsequently replaced by rename.
	f, err := os.CreateTemp(filepath.Dir(target), ".original-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	src, err := os.Open(source)
	if err != nil {
		_ = f.Close()
		return err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, hash), workshopAssetReader{ctx, src})
	if err := errors.Join(copyErr, src.Close(), f.Sync(), f.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("备份时文件内容已改变 %s", source)
	}
	return os.Rename(f.Name(), target)
}

func stageWorkshopDelta(ctx context.Context, archive *zip.Reader, entry workshopAssetEntry, source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	literal, err := fs.ReadFile(archive, entry.Path+".data")
	if err != nil {
		return err
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer output.Close()
	digest := sha256.New()
	w := io.MultiWriter(output, digest)
	buf := make([]byte, 1<<20)
	for _, slice := range entry.Pieces {
		kind, offset, size := slice[0], slice[1], slice[2]
		var src io.ReaderAt = input
		bound := info.Size()
		if kind == 1 {
			src = bytes.NewReader(literal)
			bound = int64(len(literal))
		}
		if (kind != 0 && kind != 1) || offset < 0 || size <= 0 || offset > bound || size > bound-offset {
			return errors.New("资源数据段不合法")
		}
		n, err := io.CopyBuffer(w, workshopAssetReader{ctx, io.NewSectionReader(src, offset, size)}, buf)
		if err != nil {
			return err
		}
		if n != size {
			return io.ErrUnexpectedEOF
		}
	}
	if hex.EncodeToString(digest.Sum(nil)) != entry.After {
		return fmt.Errorf("重建后的资源校验失败 %s", entry.Path)
	}
	return output.Sync()
}

func updateWorkshopAssets(ctx context.Context, gameExe string, payload []byte, restore bool) error {
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	body, err := fs.ReadFile(archive, "manifest.json")
	if err != nil {
		return err
	}
	fileNames := workshopResourcePaths
	var entries []workshopAssetEntry
	if err := json.Unmarshal(body, &entries); err != nil || len(entries) != len(fileNames) {
		return errors.New("工坊补丁清单不完整")
	}
	exe, err := filepath.Abs(gameExe)
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	if info, err := os.Stat(exe); err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Base(exe), "rf4_x64.exe") {
		return errors.New("工坊客户端路径必须指向 rf4_x64.exe")
	}
	dir := filepath.Dir(exe)
	mutexName, err := windows.UTF16PtrFromString(fmt.Sprintf("Local\\RF4WorkshopAssets-%x", sha256.Sum256([]byte(strings.ToLower(dir)))))
	if err != nil {
		return err
	}
	lock, err := windows.CreateMutex(nil, false, mutexName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(lock)
		return errors.New("另一实例正在检查或更新该游戏客户端")
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)
	backups := filepath.Join(dir, ".rf4-workshop-production-originals")
	type change struct {
		entry                                workshopAssetEntry
		path, backup, temp, rollback, digest string
	}
	var pending []change
	seenPaths := make(map[string]bool)
	for _, entry := range entries {
		if !fileNames[entry.Path] || seenPaths[entry.Path] {
			return fmt.Errorf("资源清单路径不符 %s", entry.Path)
		}
		seenPaths[entry.Path] = true
		path := filepath.Join(dir, filepath.FromSlash(entry.Path))
		digest, err := workshopAssetDigest(ctx, path)
		if err != nil {
			return err
		}
		original := digest == entry.Before
		if !original && digest != entry.After {
			if restore {
				continue // Unknown files may have been replaced by an independent updater.
			}
			return fmt.Errorf("%w: %s", errWorkshopBaseChanged, path)
		}
		backup := filepath.Join(backups, filepath.Base(path))
		if !original {
			if saved, err := workshopAssetDigest(ctx, backup); err != nil || saved != entry.Before {
				return fmt.Errorf("找不到校验通过的原文件备份 %s", backup)
			}
		}
		if (restore && !original) || (!restore && digest != entry.After) {
			pending = append(pending, change{entry: entry, path: path, backup: backup, digest: digest})
		}
	}
	if len(pending) == 0 {
		return nil
	}
	if err := checkGameClosed(exe); err != nil {
		return err
	}
	if err := os.MkdirAll(backups, 0700); err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(backups); err != nil || !strings.EqualFold(resolved, backups) {
		return errors.New("工坊备份目录必须位于选定客户端中")
	}
	work, err := os.MkdirTemp(dir, ".rf4-workshop-stage-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(work)
		}
	}()
	for i := range pending {
		c := &pending[i]
		c.temp = filepath.Join(work, fmt.Sprintf("new-%d", i))
		c.rollback = filepath.Join(work, fmt.Sprintf("previous-%d", i))
		if restore {
			if err := workshopAssetBackup(ctx, c.backup, c.temp, c.entry.Before); err != nil {
				return err
			}
		} else {
			if c.digest == c.entry.Before {
				if err := workshopAssetBackup(ctx, c.path, c.backup, c.entry.Before); err != nil {
					return err
				}
			}
			if err := stageWorkshopDelta(ctx, archive, c.entry, c.backup, c.temp); err != nil {
				return err
			}
		}
		if err := os.Link(c.path, c.rollback); err != nil {
			if err := workshopAssetBackup(ctx, c.path, c.rollback, c.digest); err != nil {
				return err
			}
		}
	}
	if err := checkGameClosed(exe); err != nil {
		return err
	}
	for i, c := range pending {
		digest, err := workshopAssetDigest(ctx, c.path)
		if err == nil && digest != c.digest {
			err = fmt.Errorf("安装期间文件内容已改变 %s", c.path)
		}
		if err == nil {
			err = os.Rename(c.temp, c.path)
		}
		if err != nil {
			var rollbackErr error
			for j := i - 1; j >= 0; j-- {
				rollbackErr = errors.Join(rollbackErr, os.Rename(pending[j].rollback, pending[j].path))
			}
			if rollbackErr != nil {
				keep = true
				return fmt.Errorf("恢复未完成，上次文件保存在 %s: %w", work, errors.Join(err, rollbackErr))
			}
			return err
		}
	}
	return nil
}
