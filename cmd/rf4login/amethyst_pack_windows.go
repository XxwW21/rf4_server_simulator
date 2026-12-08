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
)

type resourcePatchBaseline struct {
	Before string     `json:"before"`
	Pieces [][3]int64 `json:"pieces"`
}

type amethystAsset struct {
	Path         string                  `json:"path"`
	Before       string                  `json:"before"`
	After        string                  `json:"after"`
	Pieces       [][3]int64              `json:"pieces"` // Source selector, offset, length.
	Alternatives []resourcePatchBaseline `json:"alternatives,omitempty"`
}

var amethystPaths = []string{
	"rf4_x64_Data/Data/reels_beluga", "rf4_x64_Data/Data/rods_kingfisher", "rf4_x64_Data/Data/rod_rings",
	"rf4_x64_Data/Data/hooks", "rf4_x64_Data/resources.assets", "rf4_x64_Data/globalgamemanagers", "package.conf",
}

func installAmethystPack(ctx context.Context, gamePath string, status func(string), online ...map[string]bool) error {
	if len(online) > 0 {
		allInstalled := true
		for _, name := range amethystPaths {
			allInstalled = allInstalled && online[0][name]
		}
		if allInstalled {
			return nil
		}
	}
	payload, err := storePatchAssets.ReadFile("patchpayload/amethyst.zip")
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("启动器缺少装备资源")
	}
	if err != nil {
		return err
	}
	return applyAmethystPack(ctx, gamePath, payload, status, online...)
}

func applyAmethystPack(ctx context.Context, gamePath string, payload []byte, status func(string), online ...map[string]bool) error {
	var installed map[string]bool
	if len(online) > 0 {
		installed = online[0]
	}
	return applyGameResourcePatch(ctx, gamePath, payload, status, amethystPaths, "紫水晶装备", installed)
}

var errResourceBaseMismatch = errors.New("补丁与本机资源版本不匹配")

func applyGameResourcePatch(ctx context.Context, gamePath string, payload []byte, status func(string), paths []string, name string, installed map[string]bool) error {
	archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	manifest, err := archive.Open("manifest.json")
	if err != nil {
		return err
	}
	var assets []amethystAsset
	err = json.NewDecoder(manifest).Decode(&assets)
	_ = manifest.Close()
	if err != nil {
		return err
	}
	if len(assets) != len(paths) {
		return fmt.Errorf("%s资源清单不完整", name)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(gamePath))
	if err != nil {
		return err
	}
	gamePath = filepath.Join(dir, filepath.Base(gamePath))
	type update struct {
		asset                       amethystAsset
		destination, staged, backup string
	}
	var changes []update
	for i, asset := range assets {
		if asset.Path != paths[i] {
			return fmt.Errorf("%s资源清单含未知路径 %q", name, asset.Path)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if installed[asset.Path] {
			continue
		}
		destination := filepath.Join(dir, filepath.FromSlash(asset.Path))
		resolved, err := filepath.EvalSymlinks(destination)
		if err != nil || !strings.EqualFold(resolved, destination) {
			return fmt.Errorf("%s资源必须是游戏目录内的普通文件 %s", name, asset.Path)
		}
		info, err := os.Lstat(destination)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("读取%s基础资源失败 %s", name, asset.Path)
		}
		digest, err := fileSHA256(destination)
		if err != nil {
			return err
		}
		if digest == asset.After {
			continue
		}
		if digest != asset.Before {
			for _, alternate := range asset.Alternatives {
				if digest == alternate.Before {
					asset.Before = alternate.Before
					asset.Pieces = alternate.Pieces
					break
				}
			}
			if digest != asset.Before {
				return fmt.Errorf("%s%w %s", name, errResourceBaseMismatch, asset.Path)
			}
		}
		changes = append(changes, update{asset: asset, destination: destination})
	}
	if len(changes) == 0 {
		return nil
	}
	if err := checkGameClosed(gamePath); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".rf4-resource-")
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
		status(fmt.Sprintf("正在安装%s资源（%d/%d）", name, i+1, len(changes)))
		change.staged = filepath.Join(work, fmt.Sprintf("new-%d", i))
		change.backup = filepath.Join(work, fmt.Sprintf("old-%d", i))
		if err := stageAmethystAsset(ctx, archive, change.asset, change.destination, change.staged); err != nil {
			return fmt.Errorf("生成 %s: %w", change.asset.Path, err)
		}
		if err := backupAmethystAsset(ctx, change.destination, change.backup); err != nil {
			return fmt.Errorf("备份 %s: %w", change.asset.Path, err)
		}
	}
	if err := checkGameClosed(gamePath); err != nil {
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

func backupAmethystAsset(ctx context.Context, source, destination string) error {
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
	_, err = io.Copy(backup, equipmentCopyReader{ctx, file})
	return errors.Join(err, backup.Close())
}

func stageAmethystAsset(ctx context.Context, archive *zip.Reader, asset amethystAsset, source, destination string) error {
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
			return errors.New("资源补丁数据范围无效")
		}
		reader := equipmentCopyReader{ctx, io.NewSectionReader(input, offset, size)}
		if _, err := io.CopyBuffer(out, reader, buf); err != nil {
			return err
		}
	}
	if digest := hex.EncodeToString(hash.Sum(nil)); digest != asset.After {
		return errors.New("资源补丁校验失败")
	}
	return target.Close()
}
