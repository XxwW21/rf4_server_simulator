package componentupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLauncherUpgradeBeforeComponents(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	dir, cdnDir, input := t.TempDir(), t.TempDir(), t.TempDir()
	must(t, os.MkdirAll(filepath.Join(cdnDir, "blobs"), 0o755))
	payload := []byte("launcher v1.3.20")
	sha := sha256.Sum256(payload)
	full, err := saveBlob(cdnDir, func(out io.Writer) error { _, err := out.Write(payload); return err })
	must(t, err)
	release := Launcher{"v1.3.20", hex.EncodeToString(sha[:]), int64(len(payload)), full}
	assembly := strings.Repeat("a", 64)
	spec := Manifest{Schema: 1, Revision: 3, Assembly: assembly, Expires: time.Now().Add(time.Hour), Launcher: &release}
	must(t, os.WriteFile(filepath.Join(input, "gear"), []byte("gear version"), 0o600))
	must(t, os.WriteFile(filepath.Join(input, "new-runtime"), []byte("understood by the next launcher"), 0o600))
	must(t, Publish(cdnDir, "", input, spec, priv))

	var downloads atomic.Int32
	var damage atomic.Bool
	blobURL := "/blobs/" + full.SHA256 + ".gz"
	files := http.FileServer(http.Dir(cdnDir))
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == blobURL {
			downloads.Add(1)
			if damage.Load() {
				_, _ = w.Write([]byte("bad launcher"))
				return
			}
		}
		files.ServeHTTP(w, r)
	}))
	defer cdn.Close()
	gate := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Source{ManifestURL: cdn.URL + "/manifest.json"})
	}))
	defer gate.Close()
	direct := gate.Client()
	direct.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, gate.Listener.Addr().String())
	}
	staging, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer staging.Close()
	options := Options{
		Key: pub, Assembly: assembly, Targets: map[string]string{"gear": "gear"}, Progress: func(string) {},
		DiscoveryURL:    strings.Replace(gate.URL, "127.0.0.1", "example.com", 1) + DiscoveryPath,
		DiscoveryClient: direct, DownloadClient: cdn.Client(),
		LauncherVersion: "v1.3.19",
		UpgradeLauncher: func(ctx context.Context, update LauncherUpgrade) error {
			got, err := VerifyLauncherUpgrade(update.Envelope, pub, assembly, "v1.3.19")
			if err != nil || got != release {
				t.Fatalf("unverified launcher: %#v, %v", got, err)
			}
			return update.Download(staging, "next.exe")
		},
	}
	if _, err := Refresh(t.Context(), dir, options); !errors.Is(err, ErrLauncherRestart) {
		t.Fatalf("expected restart for newer launcher, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gear")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("game components installed before launcher restart: %v", err)
	}
	data, err := staging.ReadFile("next.exe")
	must(t, err)
	if !bytes.Equal(data, payload) || downloads.Load() != 1 {
		t.Fatalf("unexpected staged executable and downloads: %q / %d", data, downloads.Load())
	}
	options.LauncherVersion = "v1.3.20"
	options.Targets["new-runtime"] = "new-runtime"
	m, err := Refresh(t.Context(), dir, options)
	must(t, err)
	if m.Revision != 3 || downloads.Load() != 1 {
		t.Fatalf("same launcher version downloaded again")
	}
	options.LauncherVersion = "v1.4.0"
	_, err = Refresh(t.Context(), dir, options)
	must(t, err)
	if downloads.Load() != 1 {
		t.Fatalf("older launcher was offered for download")
	}

	damage.Store(true)
	options.LauncherVersion = "v1.3.19"
	must(t, staging.Remove("next.exe"))
	m, err = Refresh(t.Context(), dir, options)
	must(t, err)
	if m.Revision != 3 {
		t.Fatalf("damaged executable interrupted component startup")
	}
	if _, err := staging.Stat("next.exe"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid executable was staged: %v", err)
	}
}

func TestVerifyLauncherOfferRejectsWrongKeyAndVersions(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	other, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	sha := strings.Repeat("f", 64)
	part := Artifact{sha, 16}
	m := Manifest{Schema: 1, Revision: 1, Assembly: sha, Expires: time.Now().Add(time.Hour),
		Components: []Component{{ID: "gear", SHA256: sha, Size: 8, Full: part}},
		Launcher:   &Launcher{"v1.3.20", sha, 9, part}}
	raw, err := Sign(m, key)
	must(t, err)
	if _, err := VerifyLauncherUpgrade(raw, other, sha, "v1.3.19"); err == nil {
		t.Fatal("accepted an untrusted signing key")
	}
	for _, current := range []string{"v1.3.20", "v1.4.0", "v1.3.019"} {
		if _, err := VerifyLauncherUpgrade(raw, pub, sha, current); err == nil {
			t.Fatalf("accepted offer for %s", current)
		}
	}
	m.Expires = time.Now().Add(-time.Minute)
	raw, err = Sign(m, key)
	must(t, err)
	if _, err := VerifyLauncherUpgrade(raw, pub, sha, "v1.3.19"); err == nil {
		t.Fatal("accepted expired offer")
	}
}
