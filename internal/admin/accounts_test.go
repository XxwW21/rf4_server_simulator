package admin

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// accountCall 已登录管理员身份调 API。
func accountCall(t *testing.T, s *Server, token, method, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func newAccountAdmin(t *testing.T) (*Server, *store.DB, string) {
	t.Helper()
	db := testDB(t)
	if err := db.EnsureAdmin(t.Context(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Admin{JWTSecret: "accounts-test"}, db, logging.Discard(), WebFS())
	r := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"username":"admin","password":"admin123"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("登录失败: %d %s", w.Code, w.Body)
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		t.Fatalf("登录响应无 token: %v %s", err, w.Body)
	}
	return s, db, resp.Token
}

func TestAccountsCreateAndList(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	code, body := accountCall(t, s, token, "POST", "/api/accounts", `{"username":"alice","password":"password123"}`)
	if code != 200 {
		t.Fatalf("创建账号: %d %s", code, body)
	}
	code, body = accountCall(t, s, token, "GET", "/api/accounts", "")
	if code != 200 {
		t.Fatalf("列表: %d %s", code, body)
	}
	if !strings.Contains(body, `"alice"`) || !strings.Contains(body, `"active"`) {
		t.Fatalf("列表缺账号: %s", body)
	}
	if strings.Contains(body, "password_hash") || strings.Contains(body, "$2a$") {
		t.Fatalf("列表不得泄露密码哈希: %s", body)
	}
	acc, err := db.AccountByUsername(t.Context(), "alice")
	if err != nil || acc.Userid <= 0 {
		t.Fatalf("建号后档案: %v %+v", err, acc)
	}
}

func TestAccountsValidation(t *testing.T) {
	s, _, token := newAccountAdmin(t)
	for _, tc := range []struct{ name, body string }{
		{"用户名过短", `{"username":"ab","password":"password123"}`},
		{"用户名含非法字符", `{"username":"bad name","password":"password123"}`},
		{"密码过短", `{"username":"validname","password":"short"}`},
	} {
		if code, body := accountCall(t, s, token, "POST", "/api/accounts", tc.body); code != 400 {
			t.Fatalf("%s: 期望 400，实得 %d %s", tc.name, code, body)
		}
	}
	accountCall(t, s, token, "POST", "/api/accounts", `{"username":"dup","password":"password123"}`)
	if code, _ := accountCall(t, s, token, "POST", "/api/accounts", `{"username":"dup","password":"password123"}`); code != 409 {
		t.Fatalf("重复用户名应 409，实得 %d", code)
	}
}

func TestAccountsResetPassword(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	accountCall(t, s, token, "POST", "/api/accounts", `{"username":"bob","password":"password123"}`)
	acc, _ := db.AccountByUsername(t.Context(), "bob")
	code, body := accountCall(t, s, token, "POST", "/api/accounts/password",
		`{"id":`+jsonNumber(acc.ID)+`,"password":"newpass456"}`)
	if code != 200 {
		t.Fatalf("重置密码: %d %s", code, body)
	}
	acc, _ = db.AccountByUsername(t.Context(), "bob")
	if bcrypt.CompareHashAndPassword([]byte(acc.PasswordHash), []byte("newpass456")) != nil {
		t.Fatal("新密码未生效")
	}
	if bcrypt.CompareHashAndPassword([]byte(acc.PasswordHash), []byte("password123")) == nil {
		t.Fatal("旧密码仍然有效")
	}
}

func TestAccountsDisable(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	accountCall(t, s, token, "POST", "/api/accounts", `{"username":"carol","password":"password123"}`)
	acc, _ := db.AccountByUsername(t.Context(), "carol")
	code, _ := accountCall(t, s, token, "POST", "/api/accounts/status",
		`{"id":`+jsonNumber(acc.ID)+`,"status":"disabled"}`)
	if code != 200 {
		t.Fatalf("禁用: %d", code)
	}
	acc, _ = db.AccountByUsername(t.Context(), "carol")
	if acc.Status != "disabled" {
		t.Fatalf("status=%q", acc.Status)
	}
	if code, _ := accountCall(t, s, token, "POST", "/api/accounts/status",
		`{"id":`+jsonNumber(acc.ID)+`,"status":"bogus"}`); code != 400 {
		t.Fatalf("非法状态应 400，实得 %d", code)
	}
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// 账号密码重置与启停必须在审计日志里留下操作对象（否则公网账号体系无法追责）。
func TestAccountsAuditTarget(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	accountCall(t, s, token, "POST", "/api/accounts", `{"username":"audited","password":"password123"}`)
	acc, _ := db.AccountByUsername(t.Context(), "audited")
	accountCall(t, s, token, "POST", "/api/accounts/password", `{"id":`+jsonNumber(acc.ID)+`,"password":"newpass456"}`)
	accountCall(t, s, token, "POST", "/api/accounts/status", `{"id":`+jsonNumber(acc.ID)+`,"status":"disabled"}`)
	for _, action := range []string{"account_create", "account_password", "account_status"} {
		var target string
		err := db.SQL.QueryRow(`SELECT target FROM audit_log WHERE action=? ORDER BY id DESC LIMIT 1`, action).Scan(&target)
		if err != nil {
			t.Fatalf("审计缺 %s 行: %v", action, err)
		}
		if target != "audited" {
			t.Fatalf("%s 审计 target=%q，期望账号名", action, target)
		}
	}
}
func TestRegistrationCodeAdminOnlyAndAudited(t *testing.T) {
	s, db, token := newAccountAdmin(t)
	const path = "/api/accounts/registration-codes"
	if code, _ := accountCall(t, s, "", "POST", path, "{}"); code != 401 {
		t.Fatalf("anonymous issuance returned %d", code)
	}
	code, body := accountCall(t, s, token, "POST", path, "{}")
	var resp struct {
		Code string `json:"code"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &resp) != nil || len(resp.Code) != 26 {
		t.Fatalf("admin issuance failed: %d", code)
	}
	var target, detail string
	if err := db.SQL.QueryRow("SELECT target, detail FROM audit_log WHERE action='registration_code_create'").Scan(&target, &detail); err != nil ||
		target == "" || strings.Contains(target+detail, resp.Code) {
		t.Fatalf("admin issuance audit missing or contains the code: %v", err)
	}
	if ok, err := db.RegistrationCodeAvailable(t.Context(), resp.Code); err != nil || !ok {
		t.Fatalf("issued code cannot be used: %v", err)
	}
}
