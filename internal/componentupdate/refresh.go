package componentupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Options struct {
	Key             ed25519.PublicKey
	Assembly        string
	Targets         map[string]string // The launcher supplies fixed paths relative to the game directory.
	Required        []string          // Components that must be present before installation.
	DiscoveryURL    string
	DiscoveryClient *http.Client
	DownloadClient  *http.Client
	BeforeInstall   func() error
	Bundled         func(string) []byte
	Progress        func(string)
	LauncherVersion string
	UpgradeLauncher func(context.Context, LauncherUpgrade) error
}

// Refresh runs under the launcher's existing process lock. Its return value
// lists the installed online targets that the embedded installer should skip.
// A transient error can still return a usable previous release.
func Refresh(ctx context.Context, dir string, options Options) (Manifest, error) {
	var empty Manifest
	if len(options.Key) != ed25519.PublicKeySize {
		return empty, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	if err := root.Mkdir(StateDir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return empty, err
	}
	if err := validatePaths(root, active); err != nil {
		return empty, errors.Join(ErrRecovery, err)
	}
	if err := root.Mkdir(StateDir+"/patch", 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return empty, err
	}
	if err := recoverTransaction(root, options); err != nil {
		return empty, errors.Join(ErrRecovery, err)
	}
	current, err := readState(root, active, MaxManifest)
	if err != nil {
		return empty, err
	}
	var installed Manifest
	if current != nil {
		installed, err = verify(current, options.Key, options.Assembly, options.Targets)
		if err != nil {
			return empty, err
		}
	}

	feed, raw, next, err := fetchManifest(ctx, options)
	if err == nil {
		err = checkRevision(next, installed, raw, current)
	}
	if err == nil {
		// A new launcher may be needed before newly introduced component IDs are understood.
		if err := offerLauncherUpgrade(ctx, options, feed, raw, next.Launcher); err != nil {
			return empty, err
		}
		next, err = selectComponents(next, options.Targets)
	}
	if err == nil {
		err = requireComponents(next, options.Required)
	}
	if err == nil {
		err = retainComponents(next, installed)
	}
	if err == nil {
		err = install(ctx, root, options, feed, raw, current, next)
	}
	if err == nil {
		return next, nil
	}
	if errors.Is(err, ErrRecovery) || ctx.Err() != nil {
		return empty, err
	}
	if missing := requireComponents(installed, options.Required); missing != nil {
		return empty, errors.Join(err, missing)
	}
	for _, c := range installed.Components {
		path := options.Targets[c.ID]
		if pathErr := validatePaths(root, path); pathErr != nil {
			return empty, errors.Join(err, pathErr)
		}
		sum, readErr := digest(root, path)
		if readErr != nil || sum != c.SHA256 {
			return empty, errors.Join(err, readErr, errors.New("已安装的在线组件不完整"))
		}
	}
	return installed, err
}

func fetchManifest(ctx context.Context, options Options) (*url.URL, []byte, Manifest, error) {
	var response bytes.Buffer
	var empty Manifest
	gateway, err := HTTPSURL(options.DiscoveryURL)
	if err != nil {
		return nil, nil, empty, err
	}
	if _, err := request(ctx, options.DiscoveryClient, gateway, &response, 4096); err != nil {
		return nil, nil, empty, fmt.Errorf("读取更新地址：%w", err)
	}
	var source Source
	if err := json.Unmarshal(response.Bytes(), &source); err != nil {
		return nil, nil, empty, err
	}
	feed, err := HTTPSURL(source.ManifestURL)
	if err != nil {
		return nil, nil, empty, err
	}
	if strings.EqualFold(strings.TrimSuffix(feed.Hostname(), "."), strings.TrimSuffix(gateway.Hostname(), ".")) {
		return nil, nil, empty, errors.New("组件文件必须使用独立下载站")
	}
	response.Reset()
	if _, err := request(ctx, options.DownloadClient, feed, &response, MaxManifest); err != nil {
		return nil, nil, empty, err
	}
	raw := response.Bytes()
	manifest, err := verifyAssembly(raw, options.Key, options.Assembly)
	return feed, raw, manifest, err
}

func offerLauncherUpgrade(ctx context.Context, o Options, feed *url.URL, envelope []byte, offered *Launcher) error {
	if o.UpgradeLauncher == nil || offered == nil || !newerLauncher(offered.Version, o.LauncherVersion) {
		return nil
	}
	release := *offered
	download := func(dir *os.Root, target string) error {
		if o.Progress != nil {
			o.Progress("正在下载启动器 " + release.Version + "…")
		}
		return stage(ctx, dir, o.DownloadClient, feed,
			Component{SHA256: release.SHA256, Size: release.Size, Full: release.Full}, "", target, false)
	}
	err := o.UpgradeLauncher(ctx, LauncherUpgrade{release, envelope, download})
	if err == nil {
		return ErrLauncherRestart
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if o.Progress != nil {
		o.Progress("本次启动器更新未完成，继续使用当前版本：" + err.Error())
	}
	return nil
}

func requireComponents(m Manifest, required []string) error {
	if len(required) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(m.Components))
	for _, c := range m.Components {
		seen[c.ID] = true
	}
	for _, id := range required {
		if !seen[id] {
			return fmt.Errorf("更新清单缺少必需组件 %s", id)
		}
	}
	return nil
}

func checkRevision(next, current Manifest, raw, previous []byte) error {
	if next.Expires.Before(time.Now()) {
		return errors.New("在线组件清单已过期")
	}
	if next.Revision < current.Revision || (next.Revision == current.Revision && !bytes.Equal(raw, previous)) {
		return errors.New("在线组件版本已回退或复用了发布号")
	}
	return nil
}

func retainComponents(next, current Manifest) error {
	upcoming := make(map[string]bool)
	for _, c := range next.Components {
		upcoming[c.ID] = true
	}
	for _, c := range current.Components {
		if !upcoming[c.ID] {
			return fmt.Errorf("在线清单遗漏了已管理组件 %q", c.ID)
		}
	}
	return nil
}

func install(ctx context.Context, root *os.Root, options Options, feed *url.URL, raw, previous []byte, next Manifest) error {
	if err := root.RemoveAll(draft); err != nil {
		return err
	}
	if err := root.Mkdir(draft, 0o700); err != nil {
		return err
	}
	defer root.RemoveAll(draft)

	tx := journal{Envelope: raw}
	for _, c := range next.Components {
		dest := options.Targets[c.ID]
		if err := validatePaths(root, dest); err != nil {
			return err
		}
		sum, err := digest(root, dest)
		if err != nil {
			return err
		}
		if sum == c.SHA256 {
			continue
		}
		tmp := entryPath(draft, "new", len(tx.Changes))
		var stageErr error
		if bundled := bundledMatch(options.Bundled, c); bundled != nil {
			stageErr = writeState(root, tmp, bundled)
		} else {
			stageErr = downloadComponent(ctx, root, options, feed, c, dest, tmp, sum)
		}
		if err := stageErr; err != nil {
			return fmt.Errorf("下载组件 %s：%w", c.ID, err)
		}
		tx.Changes = append(tx.Changes, change{ID: c.ID, Existed: sum != ""})
	}
	if len(tx.Changes) == 0 && bytes.Equal(raw, previous) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.BeforeInstall != nil {
		if err := options.BeforeInstall(); err != nil {
			return err
		}
	}
	return commit(root, options, tx)
}

func downloadComponent(ctx context.Context, root *os.Root, o Options, feed *url.URL, c Component, dest, tmp, sum string) error {
	if c.Delta != nil && sum == c.Delta.From {
		o.Progress(fmt.Sprintf("正在下载增量组件 %s", filepath.Base(c.ID)))
		if err := stage(ctx, root, o.DownloadClient, feed, c, dest, tmp, true); err == nil {
			return nil
		}
	}
	o.Progress(fmt.Sprintf("正在下载完整组件 %s", filepath.Base(c.ID)))
	return stage(ctx, root, o.DownloadClient, feed, c, dest, tmp, false)
}

func bundledMatch(read func(string) []byte, c Component) []byte {
	if read == nil || !strings.HasPrefix(c.ID, "patch/") {
		return nil
	}
	data := read(c.ID)
	hash := sha256.Sum256(data)
	if int64(len(data)) == c.Size && hex.EncodeToString(hash[:]) == c.SHA256 {
		return data
	}
	return nil
}
