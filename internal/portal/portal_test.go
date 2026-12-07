package portal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/store"
)

func TestPortalProfileLogoutAndRetiredMembershipRoutes(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "portal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []int64{42, 43} {
		if _, err := db.EnsureProfile(context.Background(), uid); err != nil {
			t.Fatal(err)
		}
	}
	expires := time.Now().Add(time.Hour).Unix()
	if _, err := db.SQL.Exec(`UPDATE profile SET gold=500, xp=1874200, membership=1, membership_exp=? WHERE uid=42`, expires); err != nil {
		t.Fatal(err)
	}
	s := New(db, func(remote string) int64 {
		if strings.HasPrefix(remote, "192.0.2.1:") {
			return 42
		}
		return 43
	})
	call := func(method, path, token, body, remote, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://game.test"+path, strings.NewReader(body))
		r.RemoteAddr = remote
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	const own = "192.0.2.1:1000"
	if w := call("GET", "/portal/api/profile", "", "", own, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/portal/api/session", "", "{}", own, "https://other.test"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := call("POST", "/portal/api/session", "", "{}", own, "")
	var result struct {
		Token string `json:"token"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Token == "" {
		t.Fatal(w.Body.String())
	}
	token := result.Token
	if w := call("GET", "/portal/api/profile", token, "", "192.0.2.2:1000", ""); w.Code != 401 {
		t.Fatal("session accepted from another device")
	}
	if w := call("GET", "/portal/api/profile", token, "", "192.0.2.1:2000", ""); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"userId":42`) || !strings.Contains(w.Body.String(), `"experience":1874200`) ||
		!strings.Contains(w.Body.String(), `"premium":true`) {
		t.Fatal(w.Body.String())
	}
	if w := call("GET", "/portal/api/membership", token, "", own, ""); w.Code != 404 {
		t.Fatalf("retired membership catalog returned %d", w.Code)
	}
	if w := call("POST", "/portal/api/membership/purchase", token, `{"planID":"premium_1d","requestID":"purchase-0001"}`, own, ""); w.Code != 404 {
		t.Fatalf("retired membership purchase returned %d", w.Code)
	}
	p, err := db.GetProfile(t.Context(), 42)
	if err != nil || p.Gold != 500 || p.MembershipExp != expires {
		t.Fatalf("retired purchase changed membership: %+v / %v", p, err)
	}
	var orders int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM membership_order`).Scan(&orders); err != nil || orders != 0 {
		t.Fatalf("retired purchase created an order: %d / %v", orders, err)
	}
	if w := call("DELETE", "/portal/api/session", token, "", own, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/portal/api/profile", token, "", own, ""); w.Code != 401 {
		t.Fatal("logout did not revoke session")
	}
	for _, path := range []string{"/portal/", "/portal/local.js", "/portal/local.css", "/portal/harbor-dawn.webp"} {
		if w := call("GET", path, "", "", own, ""); w.Code != 200 {
			t.Fatalf("missing asset %s: %d", path, w.Code)
		}
	}
	if w := call("GET", "/portal/api/debug", "", "", own, ""); w.Code != 404 {
		t.Fatal("excluded debug endpoint exposed")
	}
}

// ---- 账号密码登录（公网账号模式）----

func openAccountPortal(t *testing.T) (*Server, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "portal_account.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, func(string) int64 { return 0 })
	return s, db
}

func postAccountSession(t *testing.T, s *Server, body, remote string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "https://game.test/portal/api/account/session", strings.NewReader(body))
	r.RemoteAddr = remote
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func mustAccount(t *testing.T, db *store.DB, username, password string) *store.Account {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := db.CreateAccount(context.Background(), username, string(hash))
	if err != nil {
		t.Fatal(err)
	}
	return acc
}

func TestAccountSessionSuccess(t *testing.T) {
	s, db := openAccountPortal(t)
	acc := mustAccount(t, db, "alice", "secret123")

	w := postAccountSession(t, s, `{"username":"alice","password":"secret123"}`, "192.0.2.9:5000")
	if w.Code != 200 {
		t.Fatalf("code=%d body=%s", w.Code, w.Body)
	}
	var resp struct {
		Token string `json:"token"`
		UID   int64  `json:"uid"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Token == "" || resp.UID != acc.Userid {
		t.Fatalf("响应不符: %+v", resp)
	}
	// 绑定表出现来源 IP 行
	uid, ok, err := db.BoundUserid(context.Background(), "192.0.2.9", time.Now())
	if err != nil || !ok || uid != acc.Userid {
		t.Fatalf("绑定未写入: uid=%d ok=%v err=%v", uid, ok, err)
	}
	// 携 token 调 profile 返回该 uid 档案
	r := httptest.NewRequest("GET", "https://game.test/portal/api/profile", nil)
	r.RemoteAddr = "192.0.2.9:5001"
	r.Header.Set("Authorization", "Bearer "+resp.Token)
	pw := httptest.NewRecorder()
	s.ServeHTTP(pw, r)
	if pw.Code != 200 {
		t.Fatalf("profile code=%d body=%s", pw.Code, pw.Body)
	}
	if !strings.Contains(pw.Body.String(), `"userId":`) {
		t.Fatalf("profile 响应异常: %s", pw.Body)
	}
}

func TestAccountOnlyPortalIgnoresDeviceAddress(t *testing.T) {
	_, db := openAccountPortal(t)
	s := New(db, nil)
	account := mustAccount(t, db, "alice", "fixture-alice")
	other := mustAccount(t, db, "bob", "fixture-bob")
	const sharedIP = "192.0.2.9"
	const newIP = "192.0.2.11"

	call := func(method, url, ip, token string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, url, nil)
		r.RemoteAddr = ip + ":5000"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	const sessionURL = "https://game.test/portal/api/session"
	const profileURL = "https://game.test/portal/api/profile"
	if w := call(http.MethodGet, sessionURL, sharedIP, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"accountRequired":true`) {
		t.Fatalf("unexpected login mode: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodPost, sessionURL, sharedIP, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("account mode allowed device login: %d", w.Code)
	}
	if w := call(http.MethodGet, "http://game.test/portal/api/session", sharedIP, ""); w.Code != http.StatusForbidden {
		t.Fatalf("account mode allowed plaintext portal access: %d", w.Code)
	}

	signIn := func(body string, uid int64) string {
		t.Helper()
		w := postAccountSession(t, s, body, sharedIP+":5000")
		var reply struct {
			UID   int64  `json:"uid"`
			Token string `json:"token"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.UID != uid || reply.Token == "" {
			t.Fatalf("sign in for uid=%d failed: HTTP %d", uid, w.Code)
		}
		return reply.Token
	}
	const alice = `{"username":"alice","password":"fixture-alice"}`
	aliceToken := signIn(alice, account.Userid)
	bobToken := signIn(`{"username":"bob","password":"fixture-bob"}`, other.Userid)
	aliceSecondToken := signIn(alice, account.Userid)
	if aliceToken == aliceSecondToken || aliceToken == bobToken {
		t.Fatal("independent account logins shared a session")
	}
	if _, ok, err := db.BoundUserid(t.Context(), sharedIP, time.Now()); err != nil || ok {
		t.Fatalf("account-only login created an IP binding: ok=%v err=%v", ok, err)
	}
	checkProfile := func(token string, uid int64) {
		t.Helper()
		w := call(http.MethodGet, profileURL, newIP, token)
		var reply struct {
			UID int64 `json:"userId"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.UID != uid {
			t.Fatalf("profile on changed IP: status=%d uid=%d, want uid=%d", w.Code, reply.UID, uid)
		}
	}
	checkProfile(aliceToken, account.Userid)
	checkProfile(bobToken, other.Userid)
	if w := call(http.MethodDelete, sessionURL, newIP, aliceToken); w.Code != http.StatusOK {
		t.Fatalf("logout on changed IP failed: %d", w.Code)
	}
	if w := call(http.MethodGet, profileURL, sharedIP, aliceToken); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session accepted: %d", w.Code)
	}
	checkProfile(aliceSecondToken, account.Userid)
}

func TestAccountSessionBadCredentials(t *testing.T) {
	s, db := openAccountPortal(t)
	mustAccount(t, db, "bob", "secret123")

	wrong := postAccountSession(t, s, `{"username":"bob","password":"wrong"}`, "192.0.2.10:5000")
	if wrong.Code != 401 {
		t.Fatalf("错误密码 code=%d", wrong.Code)
	}
	ghost := postAccountSession(t, s, `{"username":"nobody","password":"wrong"}`, "192.0.2.11:5000")
	if ghost.Code != 401 {
		t.Fatalf("不存在用户 code=%d", ghost.Code)
	}
	if wrong.Body.String() != ghost.Body.String() {
		t.Fatalf("401 响应必须逐字节一致: %q vs %q", wrong.Body, ghost.Body)
	}
}

func TestAccountSessionDisabled(t *testing.T) {
	s, db := openAccountPortal(t)
	acc := mustAccount(t, db, "carol", "secret123")
	if err := db.SetAccountStatus(context.Background(), acc.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	w := postAccountSession(t, s, `{"username":"carol","password":"secret123"}`, "192.0.2.12:5000")
	if w.Code != 401 {
		t.Fatalf("禁用账号 code=%d body=%s", w.Code, w.Body)
	}
	// 与错误密码响应逐字节一致
	bad := postAccountSession(t, s, `{"username":"carol","password":"nope"}`, "192.0.2.13:5000")
	if bad.Body.String() != w.Body.String() {
		t.Fatalf("禁用与密码错误响应必须一致: %q vs %q", w.Body, bad.Body)
	}
}

func TestAccountSessionRateLimit(t *testing.T) {
	s, db := openAccountPortal(t)
	mustAccount(t, db, "dave", "secret123")
	for i := 0; i < 5; i++ {
		w := postAccountSession(t, s, `{"username":"dave","password":"wrong"}`, "192.0.2.14:5000")
		if w.Code != 401 {
			t.Fatalf("第 %d 次失败应 401，实得 %d", i+1, w.Code)
		}
	}
	// 第 6 次即使密码正确也 429
	w := postAccountSession(t, s, `{"username":"dave","password":"secret123"}`, "192.0.2.14:5001")
	if w.Code != 429 {
		t.Fatalf("限流后应 429，实得 %d body=%s", w.Code, w.Body)
	}
}

// 密码喷洒：同一来源 IP 用不同用户名试错也必须在总量窗口内被锁定；
// 否则攻击者固定弱密码遍历用户名即可绕过 账号|IP 级限流。
func TestAccountSessionSprayLockout(t *testing.T) {
	s, db := openAccountPortal(t)
	mustAccount(t, db, "victim", "secret123")
	for i := 0; i < loginSprayLimit; i++ {
		body := `{"username":"user` + strings.Repeat("x", 1) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + `","password":"wrong"}`
		postAccountSession(t, s, body, "192.0.2.20:5000")
	}
	w := postAccountSession(t, s, `{"username":"victim","password":"secret123"}`, "192.0.2.20:5001")
	if w.Code != 429 {
		t.Fatalf("喷洒锁定后应 429，实得 %d body=%s", w.Code, w.Body)
	}
}
