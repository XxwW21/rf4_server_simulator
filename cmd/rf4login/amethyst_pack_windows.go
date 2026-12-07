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

type amethystAsset struct {
	Path   string     `json:"path"`
	Before string     `json:"before"`
	After  string     `json:"after"`
	Pieces [][3]int64 `json:"pieces"` // Source selector, offset, length.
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
	if len(assets) != len(amethystPaths) {
		return errors.New("紫水晶装备资源清单不完整")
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
		if asset.Path != amethystPaths[i] {
			return fmt.Errorf("紫水晶装备资源清单含未知路径 %q", asset.Path)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(online) > 0 && online[0][asset.Path] {
			continue
		}
		destination := filepath.Join(dir, filepath.FromSlash(asset.Path))
		resolved, err := filepath.EvalSymlinks(destination)
		if err != nil || !strings.EqualFold(resolved, destination) {
			return fmt.Errorf("紫水晶装备资源必须是游戏目录内的普通文件 %s", asset.Path)
		}
		info, err := os.Lstat(destination)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("读取紫水晶装备基础资源失败 %s", asset.Path)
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
			return fmt.Errorf("紫水晶装备补丁与本机资源版本不匹配 %s", asset.Path)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	if err := checkGameClosed(gamePath); err != nil {
		return err
	}
	work, err := os.MkdirTemp(dir, ".rf4-amethyst-")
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
		status(fmt.Sprintf("正在安装紫水晶装备资源（%d/%d）", i+1, len(changes)))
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
			return errors.New("紫水晶装备补丁数据范围无效")
		}
		reader := equipmentCopyReader{ctx, io.NewSectionReader(input, offset, size)}
		if _, err := io.CopyBuffer(out, reader, buf); err != nil {
			return err
		}
	}
	if digest := hex.EncodeToString(hash.Sum(nil)); digest != asset.After {
		return errors.New("紫水晶装备资源校验失败")
	}
	return target.Close()
}
