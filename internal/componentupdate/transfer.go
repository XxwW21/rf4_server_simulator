package componentupdate

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
)

func request(ctx context.Context, client *http.Client, u *url.URL, out io.Writer, limit int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	// URLs from discovery must name the downloading origin directly.
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := direct.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return 0, fmt.Errorf("更新请求未返回有效文件（HTTP %d）", resp.StatusCode)
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, limit+1))
	if n > limit {
		return n, errors.New("更新文件超过清单大小")
	}
	return n, err
}

func digest(root *os.Root, path string) (string, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxAsset {
		return "", fmt.Errorf("组件必须为普通文件且大小有效：%s", path)
	}
	f, err := root.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func stage(ctx context.Context, root *os.Root, client *http.Client, feed *url.URL, c Component, base, target string, delta bool) error {
	artifact := c.Full
	if delta {
		artifact = c.Delta.Artifact
	}
	blobName := filepath.Join(filepath.Dir(target), "blob")
	blob, err := root.OpenFile(blobName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(blobName)
	defer blob.Close()
	h := sha256.New()
	blobURL := feed.ResolveReference(&url.URL{Path: "blobs/" + artifact.SHA256 + ".gz"})
	n, err := request(ctx, client, blobURL, io.MultiWriter(blob, h), artifact.Size)
	if err != nil {
		return err
	}
	if n != artifact.Size || hex.EncodeToString(h.Sum(nil)) != artifact.SHA256 {
		return errors.New("下载内容校验失败")
	}
	if _, err := blob.Seek(0, io.SeekStart); err != nil {
		return err
	}
	payload, err := gzip.NewReader(blob)
	if err != nil {
		return err
	}
	defer payload.Close()
	f, err := root.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	targetHash := sha256.New()
	out := io.MultiWriter(f, targetHash)
	err = writeTarget(root, payload, out, base, c.Size, delta)
	if err == nil && hex.EncodeToString(targetHash.Sum(nil)) != c.SHA256 {
		err = errors.New("重建后的组件校验失败")
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		_ = root.Remove(target)
	}
	return err
}

func writeTarget(root *os.Root, payload io.Reader, out io.Writer, base string, size int64, delta bool) error {
	if delta {
		f, err := root.Open(base)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		return applyDelta(out, payload, f, size, info.Size())
	}
	n, err := io.Copy(out, io.LimitReader(payload, size+1))
	if err != nil {
		return err
	}
	if n != size {
		return errors.New("组件解压大小不匹配")
	}
	return nil
}
