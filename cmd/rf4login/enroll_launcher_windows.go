//go:build windows && !rf4logindiag && rf4loginenroll

package main

import "github.com/lxn/walk"

func main() {
	if err := runEnrollment(); err != nil {
		walk.MsgBox(nil, "RF4 账号启用失败", err.Error(), walk.MsgBoxIconError)
	}
}
