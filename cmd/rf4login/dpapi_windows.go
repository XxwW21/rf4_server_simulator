//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiProtector 用 Windows DPAPI 保护本地保存的密码：
// 密文只能由本机当前用户解开，配置文件被拷走也读不出密码。
type dpapiProtector struct{}

func (dpapiProtector) Protect(plain []byte) ([]byte, error) {
	var in, out windows.DataBlob
	in.Size = uint32(len(plain))
	if len(plain) > 0 {
		in.Data = &plain[0]
	}
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, 0, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func (dpapiProtector) Unprotect(cipher []byte) ([]byte, error) {
	var in, out windows.DataBlob
	in.Size = uint32(len(cipher))
	if len(cipher) > 0 {
		in.Data = &cipher[0]
	}
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, 0, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
