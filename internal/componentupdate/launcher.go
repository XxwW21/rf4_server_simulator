package componentupdate

import (
	"crypto/ed25519"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxLauncherSize = 64 << 20

type Launcher struct {
	Version string   `json:"version"`
	SHA256  string   `json:"sha256"`
	Size    int64    `json:"size"`
	Full    Artifact `json:"full"`
}

// LauncherUpgrade provides a verified release and its bounded download.
// The caller supplies a private staging directory and chooses the local filename.
type LauncherUpgrade struct {
	Launcher
	Envelope []byte
	Download func(*os.Root, string) error
}

var ErrLauncherRestart = errors.New("已准备启动器更新")

func (l Launcher) valid() bool {
	_, versionOK := launcherVersion(l.Version)
	return versionOK && digestOK(l.SHA256) && l.Size > 0 && l.Size <= maxLauncherSize &&
		l.Full.valid() && l.Full.Size <= maxLauncherSize
}

func launcherVersion(text string) ([3]uint32, bool) {
	var version [3]uint32
	raw, ok := strings.CutPrefix(text, "v")
	if !ok || len(text) > 24 {
		return version, false
	}
	parts := strings.Split(raw, ".")
	if len(parts) < 2 || len(parts) > len(version) {
		return version, false
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return version, false
		}
		version[i] = uint32(n)
	}
	return version, true
}

func newerLauncher(next, current string) bool {
	want, ok := launcherVersion(next)
	have, validCurrent := launcherVersion(current)
	if !ok || !validCurrent {
		return false
	}
	for i := range want {
		if want[i] != have[i] {
			return want[i] > have[i]
		}
	}
	return false
}

// VerifyLauncherRelease returns the active browser download from a signed manifest.
func VerifyLauncherRelease(raw []byte, key ed25519.PublicKey, now time.Time) (Launcher, error) {
	m, err := verifyEnvelope(raw, key)
	if err != nil {
		return Launcher{}, err
	}
	if m.Launcher == nil || !now.Before(m.Expires) {
		return Launcher{}, errors.New("启动器发布清单缺少有效的启动器版本或已过期")
	}
	return *m.Launcher, nil
}

// VerifyLauncherUpgrade rechecks the signed offer in the installer process.
func VerifyLauncherUpgrade(raw []byte, key ed25519.PublicKey, assembly, current string) (Launcher, error) {
	m, err := verifyEnvelope(raw, key)
	if err != nil {
		return Launcher{}, err
	}
	if m.Assembly != assembly || !time.Now().Before(m.Expires) || m.Launcher == nil ||
		!newerLauncher(m.Launcher.Version, current) {
		return Launcher{}, errors.New("启动器更新版本无效、已安装或已过期")
	}
	return *m.Launcher, nil
}
