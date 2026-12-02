package main

import (
	"os"
	"path/filepath"
)

const gameDirectoryHint = "请将登录器放在 rf4_x64.exe 同级目录下运行。"

func findGameExecutable(dir string) string {
	path := filepath.Join(dir, "rf4_x64.exe")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return path
}
