//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"debug/pe"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"rf4server/internal/componentupdate"
)

const (
	installLauncherArg    = "--rf4-install-launcher"
	resumeLauncherArg     = "--rf4-resume-launcher"
	skipLauncherUpdateArg = "--rf4-skip-launcher-update"
	launcherStagePrefix   = ".rf4-launcher-update-"
	updaterEXE            = "worker.exe"
	nextLauncherEXE       = "next.exe"
	rollbackLauncherEXE   = "previous.exe"
	updateEnvelope        = "manifest.json"
)

//go:embed launcher_version.txt
var launcherVersionText string

func currentLauncherVersion() string { return strings.TrimSpace(launcherVersionText) }

func prepareLauncherUpgrade(ctx context.Context, target string, lock windows.Handle, release componentupdate.LauncherUpgrade) error {
	if sum, err := fileSHA256(target); err != nil || sum == release.SHA256 {
		if err != nil {
			return err
		}
		return errors.New("当前启动器文件已与发布版本相同")
	}
	dir := filepath.Dir(target)
	stage, pin, err := createLauncherStage(dir)
	if err != nil {
		return err
	}
	prepared := false
	defer func() {
		windows.CloseHandle(pin)
		if !prepared {
			cleanupLauncherStage(dir, filepath.Base(stage))
		}
	}()
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := release.Download(root, nextLauncherEXE); err != nil {
		return err
	}
	if err := root.WriteFile(updateEnvelope, release.Envelope, 0o600); err != nil {
		return err
	}
	if err := copyLauncherFile(root, target, updaterEXE); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := startLauncherInstaller(ctx, stage, lock, pin); err != nil {
		return err
	}
	prepared = true
	return nil
}

func createLauncherStage(dir string) (string, windows.Handle, error) {
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", 0, err
	}
	stage := filepath.Join(dir, launcherStagePrefix+hex.EncodeToString(nonce[:]))
	path, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return "", 0, err
	}
	// The updater is elevated in the packaged launcher. Prevent a medium-integrity
	// process for the same user from modifying staged files before they are executed.
	label := "ME"
	if windows.GetCurrentProcessToken().IsElevated() {
		label = "HI"
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;OW)S:(ML;OICI;NW;;;" + label + ")")
	if err != nil {
		return "", 0, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	if err := windows.CreateDirectory(path, &sa); err != nil {
		return "", 0, err
	}
	pin, err := windows.CreateFile(path, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", 0, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(pin, &info); err != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(pin)
		return "", 0, errors.New("启动器更新目录无效")
	}
	return stage, pin, nil
}

func startLauncherInstaller(ctx context.Context, stage string, lock, pin windows.Handle) error {
	process := windows.CurrentProcess()
	source := []windows.Handle{process, lock, pin}
	access := []uint32{windows.SYNCHRONIZE | windows.PROCESS_QUERY_LIMITED_INFORMATION, windows.SYNCHRONIZE, windows.FILE_READ_ATTRIBUTES}
	handles := make([]syscall.Handle, len(source))
	args := []string{installLauncherArg}
	for i, original := range source {
		var inherited windows.Handle
		if err := windows.DuplicateHandle(process, original, process, &inherited, access[i], true, 0); err != nil {
			return err
		}
		defer windows.CloseHandle(inherited)
		handles[i] = syscall.Handle(inherited)
		args = append(args, strconv.FormatUint(uint64(inherited), 10))
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer writer.Close()
	cmd := exec.Command(filepath.Join(stage, updaterEXE), args...)
	cmd.Dir = filepath.Dir(stage)
	cmd.Stdout = writer
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, AdditionalInheritedHandles: handles}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = writer.Close()
	ready := make(chan bool, 1)
	go func() {
		var response [1]byte
		_, err := io.ReadFull(reader, response[:])
		ready <- err == nil && response[0] == '1'
	}()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case ok := <-ready:
		if ok {
			_ = cmd.Process.Release()
			return nil
		}
	case <-ctx.Done():
	case <-timer.C:
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return errors.New("启动器更新安装进程未就绪")
}

func installLauncherUpgrade(args []string) error {
	if len(args) != 3 {
		return errors.New("启动器更新参数无效")
	}
	var handles [3]windows.Handle
	for i, raw := range args {
		value, err := strconv.ParseUint(raw, 10, strconv.IntSize)
		if err != nil || value == 0 {
			return errors.New("启动器更新句柄无效")
		}
		handles[i] = windows.Handle(value)
	}
	parent, lock, pin := handles[0], handles[1], handles[2]
	defer windows.CloseHandle(parent)
	defer windows.CloseHandle(pin)
	heldLock := true
	defer func() {
		if heldLock {
			windows.CloseHandle(lock)
		}
	}()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	stage := filepath.Dir(self)
	if filepath.Base(self) != updaterEXE || !validLauncherStage(filepath.Base(stage)) {
		return errors.New("启动器更新目录无效")
	}
	var pinnedDir [32768]uint16
	length, err := windows.GetFinalPathNameByHandle(pin, &pinnedDir[0], uint32(len(pinnedDir)), 0)
	if err != nil || length == 0 || length >= uint32(len(pinnedDir)) ||
		!strings.EqualFold(strings.TrimPrefix(windows.UTF16ToString(pinnedDir[:length]), `\\?\`), stage) {
		return errors.New("安装进程的更新目录不一致")
	}
	var parentImage [32768]uint16
	size := uint32(len(parentImage))
	if err := windows.QueryFullProcessImageName(parent, 0, &parentImage[0], &size); err != nil {
		return err
	}
	target := windows.UTF16ToString(parentImage[:size])
	if !strings.EqualFold(filepath.Dir(target), filepath.Dir(stage)) || !strings.EqualFold(filepath.Ext(target), ".exe") {
		return errors.New("启动器更新目标不是原启动器")
	}
	original, err := fileSHA256(target)
	if err != nil {
		return err
	}
	worker, err := fileSHA256(self)
	if err != nil || original != worker {
		return errors.New("启动器安装进程与原程序不一致")
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	proof, err := root.Open(updateEnvelope)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(proof, componentupdate.MaxManifest+1))
	closeErr := proof.Close()
	if err != nil || closeErr != nil || len(raw) > componentupdate.MaxManifest {
		return errors.New("启动器更新清单读取失败")
	}
	publicKey, err := base64.StdEncoding.DecodeString(embeddedComponentPublicKey)
	if err != nil {
		return err
	}
	release, err := componentupdate.VerifyLauncherUpgrade(raw, ed25519.PublicKey(publicKey), supportedEquipmentAssembly, currentLauncherVersion())
	if err != nil {
		return err
	}
	next := filepath.Join(stage, nextLauncherEXE)
	if err := verifyLauncherEXE(next, release); err != nil {
		return err
	}
	if err := copyLauncherFile(root, self, rollbackLauncherEXE); err != nil {
		return err
	}
	previous := filepath.Join(stage, rollbackLauncherEXE)
	restoreLabel, err := copyLauncherAccess(target, next, previous)
	if err != nil {
		return fmt.Errorf("保留原启动器文件权限: %w", err)
	}
	if _, err := os.Stdout.Write([]byte{'1'}); err != nil {
		return err
	}
	_ = os.Stdout.Close()
	result, err := windows.WaitForSingleObject(parent, 30000)
	if err != nil || result != windows.WAIT_OBJECT_0 {
		return errors.New("原启动器尚未退出，更新已延期")
	}
	current, err := fileSHA256(target)
	if err != nil || current != original {
		return errors.New("原启动器在更新期间已变动")
	}

	err = replaceLauncherEXE(next, target)
	windows.CloseHandle(lock)
	heldLock = false
	if err == nil {
		err = relaunchLauncher(target, resumeLauncherArg, filepath.Base(stage))
		if err == nil {
			restoreLabel()
			return nil
		}
		if restoreErr := replaceLauncherEXE(previous, target); restoreErr != nil {
			return fmt.Errorf("新版无法启动，恢复旧版失败：%w", restoreErr)
		}
	}
	if fallbackErr := relaunchLauncher(target, skipLauncherUpdateArg, filepath.Base(stage)); fallbackErr != nil {
		return fmt.Errorf("启动器更新失败，请重新打开原启动器：%w", errors.Join(err, fallbackErr))
	}
	restoreLabel()
	return nil
}

func validLauncherStage(name string) bool {
	value, ok := strings.CutPrefix(name, launcherStagePrefix)
	if !ok || len(value) != 24 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func cleanupLauncherStage(dir, name string) {
	if !validLauncherStage(name) {
		return
	}
	stage := filepath.Join(dir, name)
	info, err := os.Lstat(stage)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	path, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return
	}
	attrs, err := windows.GetFileAttributes(path)
	if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return
	}
	for _, name := range []string{updaterEXE, nextLauncherEXE, rollbackLauncherEXE, updateEnvelope, "blob"} {
		_ = root.Remove(name)
	}
	root.Close()
	_ = os.Remove(stage)
}

func copyLauncherFile(root *os.Root, source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Sync(), out.Close())
}

func verifyLauncherEXE(path string, release componentupdate.Launcher) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != release.Size {
		return errors.New("新版启动器文件大小无效")
	}
	sum, err := fileSHA256(path)
	if err != nil || sum != release.SHA256 {
		return errors.New("新版启动器文件校验失败")
	}
	image, err := pe.Open(path)
	if err != nil {
		return errors.New("新版启动器不是有效的 Windows 程序")
	}
	defer image.Close()
	if _, ok := image.OptionalHeader.(*pe.OptionalHeader64); !ok ||
		image.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || image.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return errors.New("新版启动器不支持当前 Windows 架构")
	}
	return nil
}

func copyLauncherAccess(target string, files ...string) (func(), error) {
	const access = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION |
		windows.DACL_SECURITY_INFORMATION
	security, err := windows.GetNamedSecurityInfo(target, windows.SE_FILE_OBJECT, access|windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	owner, _, err := security.Owner()
	if err != nil {
		return nil, err
	}
	group, _, err := security.Group()
	if err != nil {
		return nil, err
	}
	dacl, _, err := security.DACL()
	if err != nil {
		return nil, err
	}
	label, _, err := security.SACL()
	if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return nil, err
	}
	for _, file := range files {
		if err := windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT,
			access|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, group, dacl, nil); err != nil {
			return nil, err
		}
	}
	// Keep the staging integrity label until the installed image has been opened
	// as a process. The original permissions alone may allow a medium-integrity write.
	return func() {
		_ = windows.SetNamedSecurityInfo(target, windows.SE_FILE_OBJECT,
			windows.LABEL_SECURITY_INFORMATION, nil, nil, nil, label)
	}, nil
}

func replaceLauncherEXE(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func relaunchLauncher(path, flag, stage string) error {
	cmd := exec.Command(path, flag, stage)
	cmd.Dir = filepath.Dir(path)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
