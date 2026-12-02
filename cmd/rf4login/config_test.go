package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeProtector 测试用 SecretProtector：翻转字节充当"加解密"。
type fakeProtector struct{}

func (fakeProtector) Protect(p []byte) ([]byte, error) {
	out := make([]byte, len(p))
	for i, b := range p {
		out[len(p)-1-i] = b
	}
	return out, nil
}

func (fakeProtector) Unprotect(c []byte) ([]byte, error) {
	out := make([]byte, len(c))
	for i, b := range c {
		out[len(c)-1-i] = b
	}
	return out, nil
}

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	p := fakeProtector{}
	c := &Config{Server: "rf4.example.com", Username: "alice", GamePath: `D:\Games\RF4EN\Game\rf4_x64.exe`, RememberPassword: true}
	if err := c.SetPassword(p, "secret123"); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(path, p); err != nil {
		t.Fatal(err)
	}
	// 落盘的密码必须是密文
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("secret123")) {
		t.Fatal("配置文件中不得出现明文密码")
	}

	loaded, err := LoadConfig(path, p)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Server != c.Server || loaded.Username != c.Username || loaded.GamePath != c.GamePath || !loaded.RememberPassword {
		t.Fatalf("字段不一致: %+v", loaded)
	}
	pw, err := loaded.Password(p)
	if err != nil || pw != "secret123" {
		t.Fatalf("密码回读: %q %v", pw, err)
	}
}

func TestLoadConfigMissing(t *testing.T) {
	c, err := LoadConfig(filepath.Join(t.TempDir(), "nope.json"), fakeProtector{})
	if err != nil {
		t.Fatalf("缺配置文件应返回空配置而非错误: %v", err)
	}
	if c.Server != "" || c.Username != "" {
		t.Fatalf("缺文件应零值: %+v", c)
	}
}

func TestLegacyConfigKeepsGamePathWithoutOptIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	legacy := `{"username":"alice","password_cipher":"dGVzdA==","game_path":"previous/rf4_x64.exe"}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path, fakeProtector{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RememberPassword || cfg.GamePath != "previous/rf4_x64.exe" {
		t.Fatal("legacy configuration must preserve the game path without opting in to remember password")
	}
}

type failProtector struct{}

func (failProtector) Protect([]byte) ([]byte, error)   { return nil, errors.New("dpapi 不可用") }
func (failProtector) Unprotect([]byte) ([]byte, error) { return nil, errors.New("dpapi 不可用") }

func TestSetPasswordProtectorError(t *testing.T) {
	c := &Config{}
	if err := c.SetPassword(failProtector{}, "x"); err == nil {
		t.Fatal("加密失败必须上报，不得静默存空密码")
	}
}
