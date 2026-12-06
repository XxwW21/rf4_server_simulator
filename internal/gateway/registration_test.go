package gateway

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestWebRegistrationCreatesNativeGameLogin(t *testing.T) {
	ctx := t.Context()
	db := openGateTestDB(t)
	gateway, _ := newLoginGateTestServerWithNative(t, db, true, true)
	code, err := db.CreateRegistrationCode(ctx, "fixture-admin")
	if err != nil {
		t.Fatal(err)
	}

	call := func(method, location, contentType, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, location, strings.NewReader(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		gateway.handler.ServeHTTP(w, r)
		return w
	}

	const registration = "https://api.rf4game.ru/portal/register"
	const formType = "application/x-www-form-urlencoded"
	page := call("GET", registration, "", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `action="/portal/register"`) ||
		strings.Contains(page.Body.String(), "登录个人中心") {
		t.Fatalf("standalone form unavailable: %d", page.Code)
	}
	const username, password = "web_angler", "test-only-鱼线"
	form := url.Values{"username": {username}, "password": {password}, "code": {code}}
	insecure := call("POST", "http://api.rf4game.ru/portal/register", formType, form.Encode())
	if insecure.Code != http.StatusForbidden {
		t.Fatalf("insecure registration accepted: %d", insecure.Code)
	}
	noCode := url.Values{"username": {username}, "password": {password}}
	if bad := call("POST", registration, formType, noCode.Encode()); bad.Code != http.StatusBadRequest {
		t.Fatalf("registration without a code returned %d", bad.Code)
	}

	response := call("POST", registration, formType, form.Encode())
	body := response.Body.String()
	if response.Code != http.StatusCreated || strings.Contains(body, password) || strings.Contains(body, code) {
		t.Fatalf("valid registration failed or echoed sensitive fields: %d", response.Code)
	}

	account, err := db.AccountByUsername(ctx, username)
	if err != nil || account.Userid < 100000 || account.Userid > 999999 || !strings.Contains(body, strconv.FormatInt(account.Userid, 10)) {
		t.Fatalf("six-digit UID not displayed: %v", err)
	}
	if after := call("POST", registration, formType, form.Encode()); after.Code != http.StatusBadRequest {
		t.Fatalf("code replay accepted: %d", after.Code)
	}
	p, err := db.GetProfile(ctx, account.Userid)
	if err != nil || p.Silver != 100000 {
		t.Fatalf("expected 1000 silver at registration: %+v %v", p, err)
	}

	sum := sha1.Sum([]byte(password))
	login := url.Values{"login": {username}, "password": {hex.EncodeToString(sum[:])}}
	game := call("GET", "https://api.rf4game.ru/login.php?"+login.Encode(), "", "")
	var reply struct {
		UID   int64  `xml:"userid"`
		Token string `xml:"token"`
	}
	if game.Code != http.StatusOK || xml.Unmarshal(game.Body.Bytes(), &reply) != nil ||
		reply.UID != account.Userid || reply.Token == "" {
		t.Fatalf("native login failed for the registered account: %d", game.Code)
	}
}
