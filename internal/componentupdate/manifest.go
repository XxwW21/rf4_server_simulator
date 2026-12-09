package componentupdate

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	DiscoveryPath     = "/portal/api/launcher-update/source"
	DownloadChallenge = `Basic realm="RF4 Downloads", charset="UTF-8"`
	StateDir          = ".rf4-component-update"
	MaxManifest       = 256 << 10
	MaxAsset          = int64(4) << 30
)

type Source struct {
	ManifestURL string `json:"manifest_url"`
}

type Manifest struct {
	Schema             int         `json:"schema"`
	Revision           uint64      `json:"revision"`
	Assembly           string      `json:"assembly"`
	Expires            time.Time   `json:"expires"`
	Components         []Component `json:"components"`
	OptionalComponents []Component `json:"optional_components,omitempty"`
	Launcher           *Launcher   `json:"launcher,omitempty"`
}

type Component struct {
	ID     string   `json:"id"`
	SHA256 string   `json:"sha256"`
	Size   int64    `json:"size"`
	Full   Artifact `json:"full"`
	Delta  *Delta   `json:"delta,omitempty"`
}

type Artifact struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Delta struct {
	From string `json:"from"`
	Artifact
}

type Envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func HTTPSURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return nil, errors.New("更新地址必须为不带凭据、查询参数或片段的 HTTPS 地址")
	}
	return u, nil
}

func Sign(manifest Manifest, key ed25519.PrivateKey) ([]byte, error) {
	if err := manifest.validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{Payload: raw, Signature: ed25519.Sign(key, raw)})
}

func verify(raw []byte, key ed25519.PublicKey, assembly string, targets map[string]string) (Manifest, error) {
	manifest, err := verifyAssembly(raw, key, assembly)
	if err != nil {
		return manifest, err
	}
	return selectComponents(manifest, targets)
}

func verifyAssembly(raw []byte, key ed25519.PublicKey, assembly string) (Manifest, error) {
	manifest, err := verifyEnvelope(raw, key)
	if err != nil {
		return manifest, err
	}
	if manifest.Assembly != assembly {
		return manifest, errors.New("组件清单与当前游戏版本不匹配")
	}
	return manifest, nil
}

func selectComponents(manifest Manifest, targets map[string]string) (Manifest, error) {
	for _, component := range manifest.OptionalComponents {
		if targets[component.ID] != "" {
			manifest.Components = append(manifest.Components, component)
		}
	}
	manifest.OptionalComponents = nil
	for _, component := range manifest.Components {
		if targets[component.ID] == "" || (strings.HasPrefix(component.ID, "patch/") && component.Size > 4<<20) {
			return manifest, fmt.Errorf("未知组件 %q", component.ID)
		}
	}
	return manifest, nil
}

func verifyEnvelope(raw []byte, key ed25519.PublicKey) (Manifest, error) {
	var envelope Envelope
	var manifest Manifest
	if len(key) != ed25519.PublicKeySize || json.Unmarshal(raw, &envelope) != nil || !ed25519.Verify(key, envelope.Payload, envelope.Signature) {
		return manifest, errors.New("组件清单签名无效")
	}
	if err := json.Unmarshal(envelope.Payload, &manifest); err != nil {
		return manifest, err
	}
	if err := manifest.validate(); err != nil {
		return manifest, err
	}
	return manifest, nil
}

func (m Manifest) validate() error {
	if m.Schema != 1 || m.Revision == 0 || m.Expires.IsZero() || !digestOK(m.Assembly) || len(m.Components) == 0 || len(m.Components)+len(m.OptionalComponents) > 128 {
		return errors.New("组件清单格式无效")
	}
	if m.Launcher != nil && !m.Launcher.valid() {
		return errors.New("启动器自更新清单格式无效")
	}
	seen := make(map[string]bool)
	for _, c := range slices.Concat(m.Components, m.OptionalComponents) {
		if c.ID == "" || seen[c.ID] || c.Size <= 0 || c.Size > MaxAsset || !digestOK(c.SHA256) || !c.Full.valid() {
			return fmt.Errorf("组件 %q 元数据无效", c.ID)
		}
		if c.Delta != nil && (!digestOK(c.Delta.From) || c.Delta.From == c.SHA256 || !c.Delta.Artifact.valid() || c.Delta.Size >= c.Full.Size) {
			return fmt.Errorf("组件 %q 差分元数据无效", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

func (a Artifact) valid() bool {
	return a.Size > 0 && a.Size <= MaxAsset && digestOK(a.SHA256)
}

func digestOK(s string) bool {
	if len(s) != 64 {
		return false
	}
	buf, err := hex.DecodeString(s)
	return err == nil && hex.EncodeToString(buf) == s
}
