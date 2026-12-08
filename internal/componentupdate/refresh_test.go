package componentupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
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

func TestRefreshIndependentOrigin(t *testing.T) {
	ctx := t.Context()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	rootDir, previous, next, published := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	makeFile := func(root, name string, data []byte) {
		t.Helper()
		p := filepath.Join(root, name)
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(t, os.WriteFile(p, data, 0o644))
	}
	old := make([]byte, 4*blockSize)
	_, err = rand.Read(old)
	must(t, err)
	newContent := append([]byte(nil), old...)
	copy(newContent[blockSize:], []byte("new version in second block"))
	ids := []string{"game-a", "game-b", "game-c"}
	for _, id := range ids {
		makeFile(previous, id, old)
		makeFile(next, id, newContent)
	}
	makeFile(rootDir, ids[0], old)
	makeFile(rootDir, ids[1], []byte("unrecognized baseline"))
	makeFile(rootDir, ids[2], newContent)
	assembly := strings.Repeat("f", 64)
	m := Manifest{Schema: 1, Revision: 1, Assembly: assembly, Expires: time.Now().Add(time.Hour)}
	must(t, Publish(published, previous, next, m, priv))
	blobRequests := make(chan string, 10)
	var badBlobs atomic.Bool
	files := http.FileServer(http.Dir(published))
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/blobs/") {
			blobRequests <- r.URL.Path
			if badBlobs.Load() {
				_, _ = w.Write([]byte("corrupted CDN data"))
				return
			}
		}
		files.ServeHTTP(w, r)
	}))
	defer cdn.Close()
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != DiscoveryPath {
			t.Error("Gateway received a non-discovery request", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(Source{ManifestURL: cdn.URL + "/manifest.json"})
	}))
	defer gateway.Close()
	direct := gateway.Client()
	direct.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, gateway.Listener.Addr().String())
	}
	targets := map[string]string{ids[0]: ids[0], ids[1]: ids[1], ids[2]: ids[2]}
	options := Options{
		Key: pub, Assembly: assembly, Targets: targets,
		DiscoveryURL:    strings.Replace(gateway.URL, "127.0.0.1", "example.com", 1) + DiscoveryPath,
		DiscoveryClient: direct, DownloadClient: cdn.Client(), Progress: func(string) {},
	}
	incomplete := options
	incomplete.Required = []string{"missing-runtime"}
	if _, err := Refresh(ctx, rootDir, incomplete); err == nil {
		t.Fatal("incomplete bootstrap manifest was installed")
	}
	select {
	case blob := <-blobRequests:
		t.Fatalf("incomplete manifest fetched %s before validation", blob)
	default:
	}
	current, err := Refresh(ctx, rootDir, options)
	must(t, err)
	if current.Revision != 1 || len(current.Components) != 3 {
		t.Fatalf("release mismatch: %+v", current)
	}
	if len(blobRequests) != 2 || current.Components[0].Delta == nil {
		t.Fatalf("expected matching delta, one full blob, one skip; got %d", len(blobRequests))
	}
	for _, want := range []string{current.Components[0].Delta.SHA256, current.Components[1].Full.SHA256} {
		if got := <-blobRequests; got != "/blobs/"+want+".gz" {
			t.Fatalf("downloaded %s, expected %s", got, want)
		}
	}
	check := func(want []byte) {
		t.Helper()
		for _, id := range ids {
			got, err := os.ReadFile(filepath.Join(rootDir, id))
			must(t, err)
			if !bytes.Equal(got, want) {
				t.Fatal("incorrect component", id)
			}
		}
	}
	check(newContent)
	_, err = Refresh(ctx, rootDir, options)
	must(t, err)
	if len(blobRequests) != 0 {
		t.Fatal("matching files must not download")
	}
	// Publish another revision, then serve corrupt payloads for both
	// the incremental and complete paths. The previous release still works.
	first, err := os.ReadFile(filepath.Join(published, "manifest.json"))
	must(t, err)
	must(t, os.Remove(filepath.Join(published, "manifest.json")))
	latest := append(append([]byte(nil), newContent...), []byte("last block")...)
	for _, id := range ids {
		makeFile(previous, id, newContent)
		makeFile(next, id, latest)
	}
	m.Revision = 2
	must(t, Publish(published, previous, next, m, priv))
	badBlobs.Store(true)
	unchanged, err := Refresh(ctx, rootDir, options)
	if err == nil || unchanged.Revision != 1 {
		t.Fatalf("expected usable previous release after failed download: %v", err)
	}
	check(newContent)
	badBlobs.Store(false)
	installed, err := Refresh(ctx, rootDir, options)
	must(t, err)
	if installed.Revision != 2 {
		t.Fatal("new release was not installed")
	}
	check(latest)
	makeFile(published, "manifest.json", first)
	unchanged, err = Refresh(ctx, rootDir, options)
	if err == nil || unchanged.Revision != 2 {
		t.Fatalf("accepted rollback: %v", err)
	}
}

func TestRecoverInterruptedReplacement(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	must(t, root.MkdirAll(transaction, 0o700))
	must(t, writeState(root, "gear", []byte("old")))
	hash := strings.Repeat("a", 64)
	key := Options{Key: pub, Assembly: hash, Targets: map[string]string{"gear": "gear"}}
	clock := Manifest{Schema: 1, Revision: 7, Assembly: hash, Expires: time.Now().Add(time.Hour), Components: []Component{
		{ID: "gear", SHA256: hash, Size: 3, Full: Artifact{SHA256: hash, Size: 10}},
	}}
	signed, err := Sign(clock, priv)
	must(t, err)
	raw, err := json.Marshal(journal{Envelope: signed, Changes: []change{{ID: "gear", Existed: true}}})
	must(t, err)
	must(t, writeState(root, active, signed))
	must(t, writeState(root, transaction+"/journal.json", raw))
	must(t, writeState(root, transaction+"/release.json", signed))
	must(t, writeState(root, entryPath(transaction, "new", 0), []byte("new")))
	must(t, backup(root, "gear", entryPath(transaction, "old", 0)))
	must(t, root.Rename(entryPath(transaction, "new", 0), "gear"))
	must(t, recoverTransaction(root, key))
	got, err := root.ReadFile("gear")
	must(t, err)
	if string(got) != "old" {
		t.Fatal(fmt.Sprintf("rolled back to %q", got))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRefreshSignedOptionalComponent(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	release, source := t.TempDir(), t.TempDir()
	const baseID, sceneID = "gear", "patch/lucky_junction.zip"
	base, scene := []byte("gear data"), []byte("signed scene patch")
	must(t, os.WriteFile(filepath.Join(source, baseID), base, 0o600))
	must(t, os.MkdirAll(filepath.Join(source, "patch"), 0o700))
	must(t, os.WriteFile(filepath.Join(source, sceneID), scene, 0o600))
	assembly := strings.Repeat("c", 64)
	manifest := Manifest{Schema: 1, Revision: 1, Assembly: assembly, Expires: time.Now().Add(time.Hour)}
	must(t, Publish(release, "", source, manifest, key))
	raw, err := os.ReadFile(filepath.Join(release, "manifest.json"))
	must(t, err)
	var envelope Envelope
	must(t, json.Unmarshal(raw, &envelope))
	must(t, json.Unmarshal(envelope.Payload, &manifest))
	manifest.OptionalComponents = manifest.Components[1:]
	manifest.Components = manifest.Components[:1]
	legacy := manifest
	legacy.OptionalComponents = nil
	oldRelease, err := Sign(legacy, key)
	must(t, err)
	manifest.Revision = 2
	raw, err = Sign(manifest, key)
	must(t, err)
	manifestPath := filepath.Join(release, "manifest.json")
	must(t, os.WriteFile(manifestPath, oldRelease, 0o600))

	var sceneRequests atomic.Int32
	sceneBlob := "/blobs/" + manifest.OptionalComponents[0].Full.SHA256 + ".gz"
	files := http.FileServer(http.Dir(release))
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == sceneBlob {
			sceneRequests.Add(1)
		}
		files.ServeHTTP(w, r)
	}))
	defer cdn.Close()
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Source{ManifestURL: cdn.URL + "/manifest.json"})
	}))
	defer gateway.Close()
	direct := gateway.Client()
	direct.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, gateway.Listener.Addr().String())
	}

	dir := t.TempDir()
	options := Options{
		Key: pub, Assembly: assembly, Targets: map[string]string{baseID: baseID},
		DiscoveryURL:    strings.Replace(gateway.URL, "127.0.0.1", "example.com", 1) + DiscoveryPath,
		DiscoveryClient: direct, DownloadClient: cdn.Client(), Progress: func(string) {},
	}
	installed, err := Refresh(t.Context(), dir, options)
	must(t, err)
	if len(installed.Components) != 1 || sceneRequests.Load() != 0 {
		t.Fatal("a launcher without scene support must skip the optional scene")
	}
	sceneTarget := filepath.Join(StateDir, "patch", "lucky_junction.zip")
	light := options
	light.Targets = map[string]string{baseID: baseID, sceneID: sceneTarget}
	light.Required = []string{baseID, sceneID}
	if cached, err := Refresh(t.Context(), dir, light); err == nil || len(cached.Components) != 0 {
		t.Fatal("an incomplete old cache cannot start the lightweight launcher")
	}
	must(t, os.WriteFile(manifestPath, raw, 0o600))
	legacyInstalled, err := Refresh(t.Context(), t.TempDir(), options)
	must(t, err)
	if len(legacyInstalled.Components) != 1 || sceneRequests.Load() != 0 {
		t.Fatal("a legacy launcher must ignore the optional scene in the new manifest")
	}
	options = light
	installed, err = Refresh(t.Context(), dir, options)
	must(t, err)
	got, err := os.ReadFile(filepath.Join(dir, sceneTarget))
	must(t, err)
	if len(installed.Components) != 2 || !bytes.Equal(got, scene) || sceneRequests.Load() != 1 {
		t.Fatal("a compatible launcher must install the optional scene exactly once")
	}
	_, err = Refresh(t.Context(), dir, options)
	must(t, err)
	if sceneRequests.Load() != 1 {
		t.Fatal("a matching scene must not download again")
	}

	dir = t.TempDir()
	options.Bundled = func(id string) []byte {
		if id == sceneID {
			return scene
		}
		return nil
	}
	_, err = Refresh(t.Context(), dir, options)
	must(t, err)
	got, err = os.ReadFile(filepath.Join(dir, sceneTarget))
	must(t, err)
	if !bytes.Equal(got, scene) || sceneRequests.Load() != 1 {
		t.Fatal("a matching embedded scene must be used without downloading again")
	}
}
