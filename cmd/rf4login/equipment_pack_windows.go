//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
)

//go:embed equipment_pack.json
var equipmentPackManifest []byte

func verifyEquipmentPack(dir string) error {
	var entries []struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	}
	if err := json.Unmarshal(equipmentPackManifest, &entries); err != nil || len(entries) == 0 {
		return fmt.Errorf("限定装备资源清单损坏，请重新获取正式服更新包")
	}
	for _, entry := range entries {
		hash, err := fileSHA256(filepath.Join(dir, filepath.FromSlash(entry.Path)))
		if err != nil || hash != entry.SHA256 {
			return fmt.Errorf("限定装备资源 %s 缺失或版本不符，请将更新包完整解压到游戏目录", entry.Path)
		}
	}
	return nil
}
