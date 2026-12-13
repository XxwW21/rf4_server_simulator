//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"rf4server/internal/componentupdate"
)

const storePatchFolder = "RF4补丁包"
const storePatchEntry = "store_patch.js"
const luckyJunctionWheelScript = "lucky_junction_wheel.js"

var storePatchScripts = []string{
	"lucky_bag_confirm.js",
	"lucky_bag_result.js",
	"gift_pond.js",
	"bounty_fish.js",
	"fish_display_hud.js",
	"profile_nickname.js",
	"player_presence_patch.js", "player_presence_motion.js", "player_presence_animation.js",
	"player_presence_visuals.js", "player_presence_rods.js", "player_presence_objects.js",
	"player_presence_nameplates.js",
	"player_presence_map_markers.js", "player_presence_minimap.js", "player_presence_paper_map.js",
	"player_presence_marine_boats.js", "player_presence_land_vehicles.js",
	"player_presence_placed_rods.js", "player_presence_ground_stakes.js",
	"player_presence_fishing.js", "player_presence_fishing_source.js",
	"player_presence_tools.js", "player_presence_held_rack.js", "player_presence_landing_tools.js",
	"player_presence_reels.js", "player_presence_bobbers.js", "player_presence_terminal.js",
}

var storePatchCatalogs = []struct{ name, variable string }{
	{"player_presence_rod_assets.json", "presenceRodAssets"},
	{"player_presence_rod_guide_assets.json", "presenceRodGuideAssets"},
	{"player_presence_fish_assets.json", "presenceFishAssets"},
	{"player_presence_reel_assets.json", "presenceReelAssets"},
	{"player_presence_terminal_assets.json", "presenceTerminalAssets"},
	{"player_presence_marine_boat_assets.json", "presenceMarineBoatAssets"},
}

type storePatch struct {
	helper, script    string
	source            []byte
	supportedAssembly bool
	gameData          string
}

func prepareStorePatch(gamePath string, online map[string][]byte, installed map[string]bool) (*storePatch, error) {
	useOnlineRuntime := installed["runtime/frida-inject.exe"] && installed["runtime/Frida-COPYING.txt"]
	var payload []byte
	if !useOnlineRuntime {
		var err error
		payload, err = storePatchAssets.ReadFile("patchpayload/runtime.zip")
		if errors.Is(err, os.ErrNotExist) {
			payload, err = workshopAssets.ReadFile("workshoprelease/runtime.zip")
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
		}
		if err != nil {
			return nil, err
		}
	}
	gameDir := filepath.Dir(gamePath)
	actual, err := fileSHA256(filepath.Join(gameDir, "UnityPlayer.dll"))
	if err != nil {
		return nil, fmt.Errorf("读取游戏 UnityPlayer.dll: %w", err)
	}
	if actual != "e0cde8d966676ce20b1aef5695b2cda5dbb3ec3e16e82beaa2b92d6dc41943fe" {
		return nil, errors.New("当前 UnityPlayer.dll 与商店补丁不兼容，需要支持的 4.0.25034 客户端")
	}
	dir := filepath.Join(gameDir, storePatchFolder)
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	abs, err := filepath.EvalSymlinks(dir)
	if err != nil || abs != dir {
		return nil, errors.New("补丁目录必须是游戏目录下的普通目录")
	}
	helper := filepath.Join(dir, "frida-inject.exe")
	if useOnlineRuntime {
		helper = filepath.Join(gameDir, componentupdate.StateDir, "frida-inject.exe")
	} else {
		archive, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
		if err != nil {
			return nil, err
		}
		for _, name := range []string{"frida-inject.exe", "Frida-COPYING.txt"} {
			file, err := archive.Open(name)
			if err != nil {
				return nil, err
			}
			content, readErr := io.ReadAll(file)
			_ = file.Close()
			if readErr != nil {
				return nil, readErr
			}
			if err := installStorePatchFile(dir, name, content); err != nil {
				return nil, err
			}
		}
	}
	readPatch := func(name string) ([]byte, error) {
		if data, ok := online[name]; ok {
			return data, nil
		}
		return storePatchAssets.ReadFile(name)
	}
	script, err := readPatch(storePatchEntry)
	if err != nil {
		return nil, err
	}
	wheel, err := readPatch(luckyJunctionWheelScript)
	if err == nil {
		script = bytes.Join([][]byte{script, wheel}, []byte{'\n'})
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, name := range storePatchScripts {
		source, err := readPatch(name)
		if err != nil {
			return nil, err
		}
		script = bytes.Join([][]byte{script, source}, []byte{'\n'})
	}
	for _, entry := range storePatchCatalogs {
		catalog, err := readPatch(entry.name)
		if err != nil {
			return nil, err
		}
		if !json.Valid(catalog) {
			return nil, fmt.Errorf("资源目录格式不正确: %s", entry.name)
		}
		script = bytes.Join([][]byte{script, append([]byte("const "+entry.variable+" = "), catalog...)}, []byte{'\n'})
	}
	assemblyHash, _ := fileSHA256(filepath.Join(gameDir, "GameAssembly.dll"))
	return &storePatch{
		helper: helper, script: filepath.Join(dir, "store_patch.js"),
		source:            script,
		supportedAssembly: assemblyHash == "8a6d9e6c1375d03cbd215881bb2f1e92be3b4a8a34a990eb7c9f4a7379344971",
		gameData:          filepath.Join(gameDir, "rf4_x64_Data", "Data"),
	}, nil
}

func (p *storePatch) installScript(workshopItems map[string]string) error {
	source := p.source
	if len(workshopItems) != 0 {
		// Keep the multilingual catalog out of the Windows process command line.
		catalog, err := json.Marshal(workshopItems)
		if err != nil {
			return err
		}
		workshopScript, err := workshopAssets.ReadFile("workshop_enhancement.js")
		if err != nil {
			return err
		}
		source = bytes.Join([][]byte{source, []byte("const workshopItemNames ="), catalog, []byte(";"), workshopScript}, []byte{'\n'})
	}
	return installStorePatchFile(filepath.Dir(p.script), filepath.Base(p.script), source)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	return hex.EncodeToString(hash.Sum(nil)), err
}

func installStorePatchFile(dir, name string, content []byte) error {
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("补丁文件 %s 必须为普通文件", name)
		}
		hash, err := fileSHA256(path)
		expected := sha256.Sum256(content)
		if err == nil && hash == hex.EncodeToString(expected[:]) {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(content)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

type storeBridge struct {
	listener  net.Listener
	transport *http.Transport
	client    *http.Client
	upstream  string
	secret    string
	key       string
	logf      func(string, ...any)
	pid       uint32
	ready     chan struct{}
	initOnce  sync.Once
	checkout  sync.Mutex
}

func newStoreBridge(pool *x509.CertPool, upstream string, logf func(string, ...any)) (*storeBridge, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	return &storeBridge{
		listener: listener, transport: transport, upstream: upstream,
		client: &http.Client{Transport: transport, Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		secret: randomStoreKey(), key: randomStoreKey(), ready: make(chan struct{}), logf: logf,
	}, nil
}

func randomStoreKey() string {
	var key [32]byte
	rand.Read(key[:])
	return hex.EncodeToString(key[:])
}

func (b *storeBridge) close() {
	_ = b.listener.Close()
	b.transport.CloseIdleConnections()
}

func (b *storeBridge) serve(ctx context.Context, pid int) {
	b.pid = uint32(pid)
	go func() {
		for {
			conn, err := b.listener.Accept()
			if err != nil {
				return
			}
			go b.handle(ctx, conn)
		}
	}()
}

func (p *storePatch) injectionCommand(ctx context.Context, gamePID int, b *storeBridge) (*exec.Cmd, error) {
	settings, err := json.Marshal(map[string]any{
		"port": b.listener.Addr().(*net.TCPAddr).Port, "key": b.key, "playerPresence": p.supportedAssembly,
		"gameData": p.gameData, "luckyBagConfirm": p.supportedAssembly, "profileNickname": p.supportedAssembly,
		"fishDisplay": p.supportedAssembly, "luckyJunction": p.supportedAssembly,
	})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, p.helper, "-p", strconv.Itoa(gamePID), "-s", p.script, "-P", string(settings), "-e")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}

func (p *storePatch) attach(ctx context.Context, gamePID int, b *storeBridge, logf func(string, ...any)) error {
	cmd, err := p.injectionCommand(ctx, gamePID, b)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	select {
	case <-b.ready:
		logf("游戏商店补丁已加载")
		return nil
	case err := <-exited:
		if err != nil {
			return fmt.Errorf("补丁进程退出: %w", err)
		}
		select {
		case <-b.ready:
			logf("游戏商店补丁已加载")
			return nil
		case <-deadline.C:
			return errors.New("商店补丁未响应")
		case <-ctx.Done():
			return ctx.Err()
		}
	case <-deadline.C:
		return errors.New("商店补丁加载超时")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *storeBridge) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	reader := bufio.NewReaderSize(conn, 21*1024)
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return
	}
	var event struct {
		Key                   string
		Ready                 bool
		SKU                   string
		Quantity              int64
		Window                string
		Presence              json.RawMessage
		PresenceLevel         string
		PresenceWorld         bool
		PresenceDiagnostic    string
		GiftPond              bool
		FishDisplay           bool
		FishDisplayRods       *[]string
		FishDisplayDiagnostic string
		Workshop              *workshopBridgeOrder
		LuckyJunction         json.RawMessage
	}
	if json.Unmarshal(line, &event) != nil || subtle.ConstantTimeCompare([]byte(event.Key), []byte(b.key)) != 1 {
		return
	}
	if event.Ready {
		b.initOnce.Do(func() { close(b.ready) })
		return
	}
	if event.PresenceDiagnostic != "" {
		if b.logf != nil {
			b.logf("同图联机 %.900q", event.PresenceDiagnostic)
		}
		return
	}
	if len(event.Presence) != 0 {
		b.syncPlayerPresence(ctx, conn, event.Presence, event.PresenceLevel, event.PresenceWorld)
		return
	}
	if event.GiftPond {
		b.giftPondStatus(ctx, conn)
		return
	}
	if event.FishDisplay {
		b.fishDisplay(ctx, conn, event.FishDisplayRods)
		return
	}
	if len(event.LuckyJunction) != 0 {
		b.luckyJunction(ctx, conn, event.LuckyJunction)
		return
	}
	if event.FishDisplayDiagnostic != "" {
		if b.logf != nil {
			b.logf("原生鱼情 %.400q", event.FishDisplayDiagnostic)
		}
		return
	}
	handle, err := strconv.ParseUint(event.Window, 0, 64)
	if err != nil || !b.checkout.TryLock() {
		return
	}
	defer b.checkout.Unlock()
	if !storeWindowOwned(uintptr(handle), b.pid) || ctx.Err() != nil {
		return
	}
	if event.Workshop != nil {
		b.workshopRequest(ctx, conn, event.Workshop)
		return
	}
	b.confirmAndBuy(ctx, conn, reader, event.SKU, event.Quantity)
}

func (b *storeBridge) giftPondStatus(ctx context.Context, conn net.Conn) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.upstream+"/game-store/gift-pond", nil)
	if err != nil {
		return
	}
	req.Header.Set("X-RF4-Store-Session", b.secret)
	res, err := b.client.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = io.Copy(conn, io.LimitReader(res.Body, 512))
}

type storeDialogMessage struct {
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Confirm bool   `json:"confirm,omitempty"`
}

func (b *storeBridge) confirmAndBuy(ctx context.Context, conn net.Conn, reader *bufio.Reader, sku string, quantity int64) {
	send := func(message storeDialogMessage) error {
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		return json.NewEncoder(conn).Encode(message)
	}
	var quote struct {
		Name     string `json:"name"`
		Currency string `json:"currency"`
		Price    int64  `json:"priceMinor"`
		Variable bool   `json:"variable"`
	}
	input := map[string]any{"sku": sku, "quantityHundredths": quantity}
	if err := b.storeRequest(ctx, "quote", input, &quote); err != nil {
		_ = send(storeDialogMessage{Title: "暂时无法购买", Detail: err.Error()})
		return
	}
	name := quote.Name
	if quote.Variable {
		name = fmt.Sprintf("%g 金币", float64(quantity)/100)
	}
	confirmation := storeDialogMessage{
		Title:   "确认",
		Detail:  fmt.Sprintf("购买 %s？\n支付 %.2f %s", name, float64(quote.Price)/100, quote.Currency),
		Confirm: true,
	}
	if err := send(confirmation); err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
	answer, err := reader.ReadSlice('\n')
	if err != nil || string(answer) != "yes\n" || ctx.Err() != nil {
		return
	}
	input["priceMinor"] = quote.Price
	input["requestId"] = randomStoreKey()
	var receipt struct{}
	if err := b.storeRequest(ctx, "purchase", input, &receipt); err != nil {
		_ = send(storeDialogMessage{Title: "未能完成购买", Detail: err.Error()})
		return
	}
	_ = send(storeDialogMessage{Title: "购买成功", Detail: name})
}

func (b *storeBridge) storeRequest(ctx context.Context, operation string, input map[string]any, output any) error {
	payload, err := json.Marshal(input)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+b.upstream+"/game-store/"+operation, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-RF4-Store-Session", b.secret)
	response, err := b.client.Do(request)
	if err != nil {
		return errors.New("商店连接中断，请先核对余额和会员状态")
	}
	defer response.Body.Close()
	limit := int64(4096)
	if operation == "lucky-junction" {
		limit = 128 * 1024
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, limit))
	if response.StatusCode != http.StatusOK {
		var result struct{ Error, Code string }
		if decoder.Decode(&result) == nil && result.Error != "" {
			return &storeHTTPError{response.StatusCode, result.Code, result.Error}
		}
		return &storeHTTPError{status: response.StatusCode, message: "商店暂时不可用"}
	}
	return decoder.Decode(output)
}

type storeHTTPError struct {
	status  int
	code    string
	message string
}

func (e *storeHTTPError) Error() string { return e.message }

func (b *storeBridge) luckyJunction(ctx context.Context, conn net.Conn, data json.RawMessage) {
	var request struct {
		Action       string `json:"action"`
		Revision     string `json:"revision"`
		CallID       uint32 `json:"callId"`
		Currency     string `json:"currency"`
		MixedRewards bool   `json:"mixedRewards"`
		WeightedOdds bool   `json:"weightedOdds"`
	}
	if json.Unmarshal(data, &request) != nil {
		return
	}
	path, payload := "lucky-junction", map[string]any{"currency": request.Currency}
	if request.MixedRewards {
		payload["mixedRewards"] = request.MixedRewards
	}
	if request.WeightedOdds {
		payload["weightedOdds"] = request.WeightedOdds
	}
	switch request.Action {
	case "open":
	case "spin":
		path = "lucky-junction-spin"
		payload["callId"], payload["revision"] = request.CallID, request.Revision
	default:
		return
	}
	var reply json.RawMessage
	if err := b.storeRequest(ctx, path, payload, &reply); err != nil {
		var responseErr *storeHTTPError
		failed := map[string]any{"error": "连接中断，请重试同一笔抽奖。", "retryable": true}
		if errors.As(err, &responseErr) && responseErr.status < http.StatusInternalServerError {
			failed = map[string]any{"error": responseErr.message, "code": responseErr.code}
		}
		reply, _ = json.Marshal(failed)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_ = json.NewEncoder(conn).Encode(reply)
}

var storeUser32 = windows.NewLazySystemDLL("user32.dll")
var getWindowPID = storeUser32.NewProc("GetWindowThreadProcessId")

func storeWindowOwned(window uintptr, pid uint32) bool {
	var owner uint32
	_, _, _ = getWindowPID.Call(window, uintptr(unsafe.Pointer(&owner)))
	return pid != 0 && owner == pid
}
