package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Config 登陆器本地配置，与 exe 同目录的 config.json。
type Config struct {
	Server           string `json:"server"` // 保留字段仅为兼容旧配置文件；运行时被硬编码值覆盖
	Username         string `json:"username"`
	PasswordCipher   string `json:"password_cipher"` // DPAPI 密文的 base64，绝不落明文
	RememberPassword bool   `json:"remember_password,omitempty"`
	GamePath         string `json:"game_path"`
}

// SecretProtector 本机密钥保护抽象；Windows 上是 DPAPI，测试用假实现。
type SecretProtector interface {
	Protect(plain []byte) ([]byte, error)
	Unprotect(cipher []byte) ([]byte, error)
}

// LoadConfig 读配置；文件不存在返回零值配置（首次运行）。
func LoadConfig(path string, p SecretProtector) (*Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取配置: %w", err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("配置格式损坏: %w", err)
	}
	return &c, nil
}

// Save 写配置（0600，只有当前用户可读）。
func (c *Config) Save(path string, p SecretProtector) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("写入配置: %w", err)
	}
	return nil
}

// SetPassword 加密后保存密码密文。
func (c *Config) SetPassword(p SecretProtector, plain string) error {
	cipher, err := p.Protect([]byte(plain))
	if err != nil {
		return fmt.Errorf("密码加密失败: %w", err)
	}
	c.PasswordCipher = base64.StdEncoding.EncodeToString(cipher)
	return nil
}

// Password 解密密码；未设置时返回空串。
func (c *Config) Password(p SecretProtector) (string, error) {
	if c.PasswordCipher == "" {
		return "", nil
	}
	cipher, err := base64.StdEncoding.DecodeString(c.PasswordCipher)
	if err != nil {
		return "", fmt.Errorf("密码密文损坏: %w", err)
	}
	plain, err := p.Unprotect(cipher)
	if err != nil {
		return "", fmt.Errorf("密码解密失败: %w", err)
	}
	return string(plain), nil
}
