package componentupdate

import (
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Publish builds immutable blobs and writes the signed index last. The input
// trees use the same relative component IDs as the launcher.
func Publish(out, previous, next string, m Manifest, key ed25519.PrivateKey) error {
	if len(key) != ed25519.PrivateKeySize {
		return errors.New("签名私钥无效")
	}
	if err := os.MkdirAll(filepath.Join(out, "blobs"), 0o755); err != nil {
		return err
	}
	if err := fs.WalkDir(os.DirFS(next), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("组件必须是普通文件：%s", name)
		}
		c, err := publishComponent(out, previous, next, name)
		if err != nil {
			return fmt.Errorf("打包 %s：%w", name, err)
		}
		m.Components = append(m.Components, c)
		return nil
	}); err != nil {
		return err
	}
	signed, err := Sign(m, key)
	if err != nil {
		return err
	}
	index, err := os.OpenFile(filepath.Join(out, "manifest.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = index.Write(signed)
	return errors.Join(err, index.Close())
}

func publishComponent(out, previous, next, name string) (Component, error) {
	c := Component{ID: name}
	target, err := os.Open(filepath.Join(next, filepath.FromSlash(name)))
	if err != nil {
		return c, err
	}
	defer target.Close()
	c.SHA256, c.Size, err = hashSource(target)
	if err != nil {
		return c, err
	}
	c.Full, err = saveBlob(out, func(w io.Writer) error {
		_, err := io.Copy(w, target)
		return err
	})
	if err != nil || previous == "" {
		return c, err
	}
	base, err := os.Open(filepath.Join(previous, filepath.FromSlash(name)))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer base.Close()
	from, _, err := hashSource(base)
	if err != nil || from == c.SHA256 {
		return c, err
	}
	if _, err := target.Seek(0, io.SeekStart); err != nil {
		return c, err
	}
	patch, err := saveBlob(out, func(w io.Writer) error {
		return WriteDelta(w, base, target)
	})
	if err == nil && patch.Size < c.Full.Size {
		c.Delta = &Delta{From: from, Artifact: patch}
	}
	return c, err
}

func hashSource(file *os.File) (string, int64, error) {
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxAsset {
		return "", 0, errors.New("组件输入大小或文件类型无效")
	}
	h := sha256.New()
	n, err := io.Copy(h, file)
	if err != nil {
		return "", 0, err
	}
	_, err = file.Seek(0, io.SeekStart)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func saveBlob(out string, write func(io.Writer) error) (Artifact, error) {
	dir := filepath.Join(out, "blobs")
	f, err := os.CreateTemp(dir, ".blob-*")
	if err != nil {
		return Artifact{}, err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	zipper := gzip.NewWriter(io.MultiWriter(f, h))
	err = errors.Join(write(zipper), zipper.Close())
	n, seekErr := f.Seek(0, io.SeekCurrent)
	if err := errors.Join(err, seekErr, f.Chmod(0o644), f.Close()); err != nil {
		return Artifact{}, err
	}
	a := Artifact{SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}
	return a, os.Rename(f.Name(), filepath.Join(dir, a.SHA256+".gz"))
}
