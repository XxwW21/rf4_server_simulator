package componentupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestManifestRejectsBadSignatureAndUnknownTargets(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	hash := strings.Repeat("a", 64)
	manifest := Manifest{Schema: 1, Revision: 1, Expires: time.Now().Add(time.Hour), Assembly: hash, Components: []Component{
		{ID: "package.conf", SHA256: hash, Size: 10, Full: Artifact{SHA256: hash, Size: 20}},
	}}
	signed, err := Sign(manifest, key)
	must(t, err)
	if _, err := verify(signed, pub, hash, map[string]string{}); err == nil {
		t.Fatal("accepted an unlisted component")
	}
	var envelope Envelope
	must(t, json.Unmarshal(signed, &envelope))
	envelope.Signature[0] ^= 1
	tampered, err := json.Marshal(envelope)
	must(t, err)
	if _, err := verify(tampered, pub, hash, map[string]string{"package.conf": "package.conf"}); err == nil {
		t.Fatal("accepted tampered signature")
	}
}
