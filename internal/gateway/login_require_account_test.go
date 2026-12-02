package gateway

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// newLoginGateTestServer 装配带真实 SQLiteStore 的 LoginServer（不监听端口），
// 让 require_account 闸门测试直接打到 handleLogin。
func newLoginGateTestServer(t *testing.T, db *store.DB, require bool) (*LoginServer, *SQLiteStore) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Gateway{
		CertFile:       filepath.Join(dir, "cert.pem"),
		KeyFile:        filepath.Join(dir, "key.pem"),
		UseridMapFile:  filepath.Join(dir, "ip_uids.json"), // 测试不得向源码树写真实文件
		AdvertiseHost:  "127.0.0.1",
		AdvertisePort:  9341,
		Region:         "CN",
		ServerName:     "t",
		LoginDomain:    "api.rf4game.ru",
		TokenTTL:       1,
		UseridStart:    1000001,
		RequireAccount: require,
	}
	if err := EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain, nil); err != nil {
		t.Fatal(err)
	}
	log := logging.Discard()
	st := NewSQLiteStore(db, log)
	s, err := NewLoginServer(cfg, st, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, st
}

func openGateTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "gate.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func callLogin(s *LoginServer, remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://api.rf4game.ru/login.php", nil)
	r.RemoteAddr = remote
	r.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	s.handleLogin(w, r)
	return w
}

func tokenCount(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM gw_token`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRequireAccountRejectsUnbound(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServer(t, db, true)
	before := tokenCount(t, db)
	w := callLogin(s, "203.0.113.9:5000")
	if w.Code != 403 {
		t.Fatalf("未绑定来源应 403，实得 %d body=%s", w.Code, w.Body)
	}
	if got := tokenCount(t, db); got != before {
		t.Fatalf("拒绝后不得签发 token: %d → %d", before, got)
	}
}

func TestForwardedGameLoginNeedsPortalAuthentication(t *testing.T) {
	db := openGateTestDB(t)
	ctx := t.Context()
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := db.CreateAccount(ctx, "forward_fixture", string(hash))
	if err != nil {
		t.Fatal(err)
	}
	s, st := newLoginGateTestServer(t, db, true)
	const gamePath = "/lv54/https://api.rf4game.ru/login.php"
	const accountPath = "/portal/api/account/session"
	const correct = `{"username":"forward_fixture","password":"fixture-password"}`
	const wrong = `{"username":"forward_fixture","password":"fixture-wrong"}`
	send := func(path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "https://api.rf4game.ru"+path, strings.NewReader(body))
		r.RemoteAddr = "203.0.113.20:5000"
		w := httptest.NewRecorder()
		s.handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got HTTP %d, want %d", path, w.Code, status)
		}
		t.Logf("%s returned HTTP %d", path, w.Code)
		return w
	}
	send(gamePath, "", http.StatusForbidden)
	send(gamePath, correct, http.StatusForbidden)
	send(accountPath, wrong, http.StatusUnauthorized)
	send(gamePath, "", http.StatusForbidden)
	if got := tokenCount(t, db); got != 0 {
		t.Fatalf("unauthenticated requests issued %d game tokens", got)
	}
	send(accountPath, correct, http.StatusOK)
	body := send(gamePath, "", http.StatusOK).Body.String()
	if !strings.Contains(body, "<userid>"+strconv.FormatInt(acc.Userid, 10)+"</userid>") {
		t.Fatal("game response did not identify the authenticated account")
	}
	_, token, ok := strings.Cut(body, "<token>")
	if !ok {
		t.Fatal("game response missing its token")
	}
	token, _, ok = strings.Cut(token, "</token>")
	if !ok || token == "" {
		t.Fatal("game response has an invalid token element")
	}
	if _, found, err := st.LookupToken(ctx, token); err != nil || !found {
		t.Fatalf("game token was not registered: found=%v err=%v", found, err)
	}
}

func TestRequireAccountBoundLogin(t *testing.T) {
	db := openGateTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, "gate_user", "h")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BindAccountIP(ctx, acc.ID, "203.0.113.10", time.Hour); err != nil {
		t.Fatal(err)
	}
	s, st := newLoginGateTestServer(t, db, true)
	w := callLogin(s, "203.0.113.10:5000")
	if w.Code != 200 {
		t.Fatalf("已绑定来源应 200，实得 %d body=%s", w.Code, w.Body)
	}
	body := w.Body.String()
	if !strings.Contains(body, "<userid>"+strconv.FormatInt(acc.Userid, 10)+"</userid>") {
		t.Fatalf("响应 userid 应为绑定账号 uid=%d: %s", acc.Userid, body)
	}
	// XML 里的 token 必须已登记，否则 realtime 会拒
	start := strings.Index(body, "<token>")
	end := strings.Index(body, "</token>")
	if start < 0 || end < 0 {
		t.Fatalf("响应缺 token: %s", body)
	}
	tok := body[start+len("<token>") : end]
	if _, found, err := st.LookupToken(ctx, tok); err != nil || !found {
		t.Fatalf("签发 token 未登记: found=%v err=%v", found, err)
	}
}

func TestRequireAccountLookupErrorDenies(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServer(t, db, true)
	s.boundUID = func(context.Context, string, time.Time) (int64, bool, error) {
		return 0, false, fmt.Errorf("注入读库故障")
	}
	before := tokenCount(t, db)
	w := callLogin(s, "203.0.113.11:5000")
	if w.Code == 200 {
		t.Fatal("绑定查询出错时必须拒绝，不得放行")
	}
	if got := tokenCount(t, db); got != before {
		t.Fatalf("出错路径不得签发 token: %d → %d", before, got)
	}
}

func TestRequireAccountLoopbackBypass(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServer(t, db, true)
	w := callLogin(s, "127.0.0.1:5000")
	if w.Code != 200 {
		t.Fatalf("本机回环应放行，实得 %d body=%s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "<userid>1000001</userid>") {
		t.Fatalf("回环应走本机固定 userid: %s", w.Body)
	}
}

func TestRequireAccountOffUnchanged(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServer(t, db, false)
	w := callLogin(s, "203.0.113.12:5000")
	if w.Code != 200 {
		t.Fatalf("开关关闭时既有行为不变，实得 %d", w.Code)
	}
}

// I2：被拒绝的未认证来源不得在 ipUID 表留条目（闸门必须先于 useridForRemote）。
func TestRequireAccountRejectDoesNotTouchIPUID(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServer(t, db, true)
	w := callLogin(s, "203.0.113.20:5000")
	if w.Code != 403 {
		t.Fatalf("应 403，实得 %d", w.Code)
	}
	if _, err := os.Stat(s.cfg.UseridMapFile); !os.IsNotExist(err) {
		t.Fatalf("被拒来源不得创建/写入 ipUID 映射文件: err=%v", err)
	}
}

// I3：登录接口按来源 IP 限流（抗公网扫描），超限 429 且不签发 token。
func TestLoginRateLimit(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServer(t, db, false)
	var last *httptest.ResponseRecorder
	for i := 0; i <= loginRatePerMinute; i++ {
		last = callLogin(s, "203.0.113.30:5000")
	}
	if last.Code != 429 {
		t.Fatalf("第 %d 次请求应 429，实得 %d", loginRatePerMinute+1, last.Code)
	}
}
