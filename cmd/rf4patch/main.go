// rf4patch signs a directory of launcher components for an independent HTTPS host.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"rf4server/internal/componentupdate"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	usage := errors.New("用法：rf4patch keygen -key <私钥路径> 或 rf4patch publish -key <私钥路径> -next <组件目录> [-previous <上一版组件目录>] -out <发布目录> -assembly <SHA-256> -revision <整数>")
	if len(args) == 0 {
		return usage
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	key := flags.String("key", "", "Ed25519 签名密钥文件")
	switch args[0] {
	case "keygen":
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *key == "" || flags.NArg() != 0 {
			return usage
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := writeKey(*key, priv.Seed(), 0o600); err != nil {
			return err
		}
		return writeKey(*key+".pub", pub, 0o644)
	case "publish":
		next := flags.String("next", "", "新版组件目录")
		previous := flags.String("previous", "", "上一版组件目录")
		out := flags.String("out", "", "下载服务器目录")
		assembly := flags.String("assembly", "", "支持的 GameAssembly.dll SHA-256")
		revision := flags.Uint64("revision", 0, "单调递增的组件发布号")
		expires := flags.Duration("expires-in", 30*24*time.Hour, "在线清单有效期")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *key == "" || *next == "" || *out == "" || *revision == 0 || *expires <= 0 || flags.NArg() != 0 {
			return usage
		}
		raw, err := os.ReadFile(*key)
		if err != nil {
			return err
		}
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(seed) != ed25519.SeedSize {
			return errors.New("签名密钥格式无效")
		}
		return componentupdate.Publish(*out, *previous, *next, componentupdate.Manifest{
			Schema: 1, Revision: *revision, Assembly: strings.ToLower(*assembly), Expires: time.Now().UTC().Add(*expires),
		}, ed25519.NewKeyFromSeed(seed))
	default:
		return usage
	}
}

func writeKey(path string, key []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(key))
	return errors.Join(err, f.Close())
}
