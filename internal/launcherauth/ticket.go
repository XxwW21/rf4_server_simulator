package launcherauth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	Pair       = "pair"
	Web        = "launcher"
	Files      = "components"
	API        = "/portal/api/launcher/"
	Challenge  = `Bearer realm="RF4 Account Downloads"`
	PairLife   = 5 * time.Minute
	WebLife    = 2 * time.Minute
	FileLife   = 10 * time.Minute
	DeviceLife = 30 * 24 * time.Hour
)

var LauncherPath = regexp.MustCompile(`^/launchers/rf4start-v[0-9]+(\.[0-9]+)+\.exe$`)
var ErrInvalid = errors.New("launcher authorization is invalid or expired")
var wire = base64.RawURLEncoding.Strict()

type Claims struct {
	Kind      string `json:"k"`
	Audience  string `json:"a"`
	Until     int64  `json:"e"`
	AccountID int64  `json:"u,omitempty"`
	ID        string `json:"i,omitempty"`
	Label     string `json:"l,omitempty"`
	Path      string `json:"p,omitempty"`
}

type Grant struct {
	Origin  string `json:"origin"`
	Path    string `json:"path,omitempty"`
	Ticket  string `json:"ticket"`
	Expires int64  `json:"expires"`
}

func RandomID() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return wire.EncodeToString(b[:]), err
}

func ValidID(id string) bool {
	_, ok := decodeID(id)
	return ok
}

func decodeID(id string) ([]byte, bool) {
	if len(id) != 43 {
		return nil, false
	}
	data, err := wire.DecodeString(id)
	return data, err == nil && len(data) == 32
}

func Proof(secret string) string {
	raw, ok := decodeID(secret)
	if !ok {
		return ""
	}
	sum := sha256.Sum256(raw)
	return wire.EncodeToString(sum[:])
}

func Seal(key ed25519.PrivateKey, claims Claims) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", ErrInvalid
	}
	b, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := wire.EncodeToString(b)
	return payload + "." + wire.EncodeToString(ed25519.Sign(key, []byte(payload))), nil
}

func Open(key ed25519.PublicKey, raw, kind, audience string, now time.Time) (Claims, error) {
	var claims Claims
	if len(raw) > 2048 || len(key) != ed25519.PublicKeySize {
		return claims, ErrInvalid
	}
	payload, sig, ok := strings.Cut(raw, ".")
	if !ok {
		return claims, ErrInvalid
	}
	signature, err := wire.DecodeString(sig)
	if err != nil || !ed25519.Verify(key, []byte(payload), signature) {
		return claims, ErrInvalid
	}
	b, err := wire.DecodeString(payload)
	if err != nil || json.Unmarshal(b, &claims) != nil || claims.Kind != kind ||
		claims.Audience != audience || claims.Until <= now.Unix() {
		return Claims{}, ErrInvalid
	}
	return claims, nil
}

func ReadKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(raw) != ed25519.SeedSize {
		return nil, errors.New("launcher authorization key must be 32 base64-encoded bytes")
	}
	return raw, nil
}
