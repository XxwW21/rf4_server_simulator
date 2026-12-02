//go:build windows && rf4logindiag

package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/sys/windows"

	"rf4server/internal/config"
	"rf4server/internal/gateway"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

func main() {
	// Console selection can pause writes and stall a request handled by this process.
	input := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(input, &mode) == nil {
		_ = windows.SetConsoleMode(input, (mode|windows.ENABLE_EXTENDED_FLAGS)&^windows.ENABLE_QUICK_EDIT_MODE)
	}
	if err := runDiagnostic(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "按回车关闭")
		_, _ = fmt.Scanln()
		os.Exit(1)
	}
}

func runDiagnostic() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	gamePath := findGameExecutable(dir)
	if gamePath == "" {
		return errors.New(gameDirectoryHint)
	}
	lockName, err := windows.UTF16PtrFromString(`Global\RF4LoginHostsSession`)
	if err != nil {
		return err
	}
	lock, err := windows.CreateMutex(nil, false, lockName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(lock)
		return errors.New("请先关闭正在运行的 RF4 登录器")
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)

	logFile, err := os.Create(filepath.Join(dir, "rf4-login-probe.log"))
	if err != nil {
		return err
	}
	defer logFile.Close()
	report := log.New(logFile, "", log.Ltime|log.Lmicroseconds)
	temporary, err := os.MkdirTemp("", "rf4-login-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	staticPath := filepath.Join(dir, "rf4-probe-assets", "static.sqlite3")
	if info, err := os.Stat(staticPath); err != nil || !info.Mode().IsRegular() {
		return errors.New("缺少 rf4-probe-assets\\static.sqlite3，请完整解压游戏内登录测试包")
	}
	db, err := store.OpenWithStatic(filepath.Join(temporary, "probe.db"), staticPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(diagnosticFixtureGameCredential()), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	account, err := db.CreateAccount(context.Background(), diagnosticFixtureUser, string(hash))
	if err != nil {
		return err
	}
	cfg := config.Gateway{
		LoginDomain: loginDomains[0], RequireAccount: true,
		CertFile:      filepath.Join(temporary, "gateway.crt"),
		KeyFile:       filepath.Join(temporary, "gateway.key"),
		UseridMapFile: filepath.Join(temporary, "ip-uids.json"),
		AdvertiseHost: "127.0.0.1",
		Region:        "CN",
		ServerName:    "RF4 Login Probe",
		TokenTTL:      1,
	}
	if err := gateway.EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain, nil); err != nil {
		return err
	}
	pool, err := LoadCAPool(cfg.CertFile)
	if err != nil {
		return err
	}
	logger := logging.Discard()
	storage := gateway.NewSQLiteStore(db, logger)
	realtime, stopRealtime, err := startDiagnosticGame(db, storage, cfg, account.Userid, report)
	if err != nil {
		return err
	}
	defer stopRealtime()
	_, port, err := net.SplitHostPort(realtime)
	if err != nil {
		return err
	}
	cfg.AdvertisePort, err = strconv.Atoi(port)
	if err != nil {
		return err
	}
	login, err := gateway.NewLoginServer(cfg, storage, logger, nil)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	observe := observeDiagnosticRequests(adaptDiagnosticLogin(login.DiagnosticHandler(), report), report)
	newProbe := func() *http.Server {
		return &http.Server{
			ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 12 * time.Second,
			Handler: observe, ErrorLog: log.New(io.Discard, "", 0),
		}
	}
	probe := newProbe()
	defer probe.Close()
	go func() {
		if err := probe.ServeTLS(listener, cfg.CertFile, cfg.KeyFile); err != nil && !errors.Is(err, http.ErrServerClosed) {
			report.Printf("测试网关停止: %v", err)
		}
	}()

	proxyCertPath := filepath.Join(dir, "proxy.crt")
	proxyCert, err := ensureProxyCert(proxyCertPath, filepath.Join(dir, "proxy.key"))
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	certCtx, cancelCert := context.WithTimeout(ctx, 15*time.Second)
	err = ensureCAInstalled(certCtx, proxyCertPath)
	cancelCert()
	if err != nil {
		return err
	}
	proxy, err := startProxy(ctx, proxyListenAddr, listener.Addr().String(), proxyCert, pool, report.Printf)
	if err != nil {
		return err
	}
	defer proxy.Close()
	httpListener, err := net.Listen("tcp", net.JoinHostPort(proxyLoopbackIP, "80"))
	if err != nil {
		return fmt.Errorf("监听游戏 HTTP 端口失败: %w", err)
	}
	defer httpListener.Close()
	plainProbe := newProbe()
	defer plainProbe.Close()
	go func() {
		if err := plainProbe.Serve(httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			report.Printf("测试 HTTP 监听停止: %v", err)
		}
	}()
	hostsPath := filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	defer func() {
		if err := applyHostsBlock(hostsPath, ""); err != nil {
			report.Printf("清理游戏域名映射失败: %v", err)
		}
	}()
	if err := applyHostsBlock(hostsPath, renderHostsBlock(proxyLoopbackIP, loginDomains)); err != nil {
		return err
	}
	report.Print("隔离游戏服和测试网关已就绪。测试账号未预绑定，游戏内登录将执行账号校验。")
	fmt.Println("隔离游戏服已就绪。请在游戏内使用测试账号登录。详情见 rf4-login-probe.log。")
	cmd := exec.CommandContext(ctx, gamePath, "-region", "CN")
	cmd.Dir = dir
	return cmd.Run()
}

const (
	diagnosticFixtureUser     = "rf4probe2026"
	diagnosticFixturePassword = "RF4Probe-Example-72"
)

func diagnosticFixtureGameCredential() string {
	sum := sha1.Sum([]byte(diagnosticFixturePassword))
	return hex.EncodeToString(sum[:])
}

// Adapt only the diagnostic game login. Require Portal verification every time,
// including after a prior success has established a binding.
func adaptDiagnosticLogin(next http.Handler, logger *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || (r.URL.Path != "/login.php" && !strings.HasSuffix(r.URL.Path, "/https://"+loginDomains[0]+"/login.php") && !strings.HasSuffix(r.URL.Path, "/https://"+loginDomains[1]+"/login.php")) {
			next.ServeHTTP(w, r)
			return
		}
		query := r.URL.Query()
		user, password := query.Get("login"), query.Get("password")
		if user != diagnosticFixtureUser || len(query["login"]) != 1 || password == "" || len(query["password"]) != 1 {
			logger.Printf("game_auth=rejected fixture_user_matched=%t password_present=%t", user == diagnosticFixtureUser, password != "")
			http.Error(w, "account required", http.StatusUnauthorized)
			return
		}
		logger.Printf("game_auth=password_format %s", diagnosticPasswordFormat(password))
		digest, err := hex.DecodeString(password)
		if err != nil || len(digest) != sha1.Size {
			http.Error(w, "account authentication failed", http.StatusUnauthorized)
			return
		}
		password = hex.EncodeToString(digest)
		body, err := json.Marshal(map[string]string{"username": user, "password": password})
		if err != nil {
			http.Error(w, "authentication unavailable", http.StatusInternalServerError)
			return
		}
		verify, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://localhost/portal/api/account/session", bytes.NewReader(body))
		if err != nil {
			http.Error(w, "authentication unavailable", http.StatusInternalServerError)
			return
		}
		verify.RemoteAddr = r.RemoteAddr
		verify.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		next.ServeHTTP(result, verify)
		logger.Printf("game_auth=portal_check status=%d", result.Code)
		if result.Code != http.StatusOK {
			http.Error(w, "account authentication failed", result.Code)
			return
		}

		clean := r.Clone(r.Context())
		query.Del("login")
		query.Del("password")
		clean.URL.RawQuery = query.Encode()
		clean.RequestURI = clean.URL.RequestURI()
		next.ServeHTTP(w, clean)
	})
}

// Compare only against the public test fixture. Never log the supplied value
// or any digest, and never treat an encoding match as successful authentication.
func diagnosticPasswordFormat(received string) string {
	password := []byte(diagnosticFixturePassword)
	if received == diagnosticFixturePassword {
		return "fixture=plaintext"
	}
	md5Sum := md5.Sum(password)
	sha1Sum := sha1.Sum(password)
	sha256Sum := sha256.Sum256(password)
	for _, candidate := range []struct {
		name string
		sum  []byte
	}{{"md5", md5Sum[:]}, {"sha1", sha1Sum[:]}, {"sha256", sha256Sum[:]}} {
		if strings.EqualFold(received, hex.EncodeToString(candidate.sum)) {
			return "fixture=" + candidate.name + "_hex"
		}
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if received == encoding.EncodeToString(candidate.sum) {
				return "fixture=" + candidate.name + "_base64"
			}
		}
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if received == encoding.EncodeToString(password) {
			return "fixture=base64"
		}
	}
	kind := "other"
	if _, err := hex.DecodeString(received); err == nil {
		kind = "hex"
	} else if _, err := base64.StdEncoding.DecodeString(received); err == nil {
		kind = "base64-shaped"
	}
	return fmt.Sprintf("fixture=no_match shape=%s length=%d", kind, len(received))
}

// The gateway sees a documentation-only, unbound address, so the normal account
// gate applies even though the diagnostic listener itself is loopback-only.
func observeDiagnosticRequests(next http.Handler, logger *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "203.0.113.20:5000"
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		kind := "other"
		var fields []string
		if mediaType == "application/json" || mediaType == "application/x-www-form-urlencoded" {
			kind = mediaType
			const limit = 4096
			original := r.Body
			prefix, err := io.ReadAll(io.LimitReader(original, limit+1))
			r.Body = diagnosticBody{Reader: io.MultiReader(bytes.NewReader(prefix), original), Closer: original}
			if err == nil && len(prefix) <= limit {
				fields = diagnosticFields(kind, prefix)
			}
		} else if r.ContentLength == 0 {
			kind = "none"
		}
		query := diagnosticKeys(r.URL.Query())
		headers := diagnosticKeys(r.Header)
		authScheme := diagnosticAuthScheme(r.Header.Get("Authorization"))
		cookie := len(r.Header.Values("Cookie")) > 0
		response := &diagnosticResponse{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(response, r)
		logger.Printf("HTTP method=%s route=%s type=%s length=%d fields=%v query=%v headers=%v authorization=%s cookie=%t status=%d",
			diagnosticMethod(r.Method), diagnosticRoute(r.URL), kind, r.ContentLength, fields,
			query, headers, authScheme, cookie, response.status)
	})
}

type diagnosticBody struct {
	io.Reader
	io.Closer
}

type diagnosticResponse struct {
	http.ResponseWriter
	status int
}

func (w *diagnosticResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func diagnosticMethod(method string) string {
	switch method {
	case "GET", "POST", "PUT", "PATCH", "HEAD", "OPTIONS", "DELETE":
		return method
	default:
		return "other"
	}
}

var diagnosticRoutePart = regexp.MustCompile(`^(?:lv[0-9]{1,4}|v[0-9]{1,4}|login(?:\.php|-link)?|logon|portal|api|account|session|auth|oauth|token|profile|authorize|signin|authenticate|game|rf4|client|healthz)$`)

func diagnosticRoute(u *url.URL) string {
	path := u.Path
	for _, host := range loginDomains {
		path = strings.ReplaceAll(path, "https://"+host+"/", "")
		path = strings.ReplaceAll(path, "http://"+host+"/", "")
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if part != "" && !diagnosticRoutePart.MatchString(part) {
			parts[i] = "{redacted}"
		}
	}
	return strings.Join(parts, "/")
}

var diagnosticFieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,29}$`)

func diagnosticKeys[M ~map[string]V, V any](fields M) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		if diagnosticFieldName.MatchString(key) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func diagnosticAuthScheme(header string) string {
	parts := strings.Fields(header)
	if len(parts) == 0 {
		return "none"
	}
	switch scheme := strings.ToLower(parts[0]); scheme {
	case "basic", "bearer", "digest", "negotiate", "ntlm":
		return scheme
	default:
		return "other"
	}
}

func diagnosticFields(mediaType string, body []byte) []string {
	if mediaType == "application/json" {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return nil
		}
		return diagnosticKeys(fields)
	}
	fields, err := url.ParseQuery(string(body))
	if err != nil {
		return nil
	}
	return diagnosticKeys(fields)
}
