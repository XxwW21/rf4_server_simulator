package portal

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/launcherauth"
	"rf4server/internal/store"
)

func TestLauncherAccountPairing(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "portal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("portal-test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO account(id,username,userid,password_hash,game_password_hash,created_ts,updated_ts)
		VALUES(17,'angler',701,?,?,0,0),(18,'other',702,?,?,0,0)`, string(hash), string(hash), string(hash), string(hash)); err != nil {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "seed")
	if err := os.WriteFile(file, []byte(base64.StdEncoding.EncodeToString(key.Seed())), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(db, nil)
	if err := s.ConfigureLauncher(file, "https://files.test:8443/manifest.json", "rf4start-v1.3.11.exe", "https://game.test/portal/"); err != nil {
		t.Fatal(err)
	}
	call := func(method, uri, body, token, origin string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://game.test"+uri, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: HTTP %d want %d: %s", method, uri, w.Code, want, w.Body.String())
		}
		return w
	}
	decode := func(w *httptest.ResponseRecorder, dst any) {
		t.Helper()
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	login := func(user string) *http.Cookie {
		w := call("POST", "/portal/api/account/session",
			`{"username":"`+user+`","password":"portal-test-password"}`, "", "https://game.test", nil, 200)
		c := w.Result().Cookies()[0]
		if c.Name != browserSessionCookie || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
			t.Fatalf("unsafe browser session flags: %+v", c)
		}
		return c
	}
	secret, err := launcherauth.RandomID()
	if err != nil {
		t.Fatal(err)
	}
	proof := launcherauth.Proof(secret)
	owner, other := login("angler"), login("other")
	var state map[string]bool
	decode(call("GET", "/portal/api/session", "", "", "", owner, 200), &state)
	if !state["browserSession"] || !state["launcherDownloads"] {
		t.Fatal(state)
	}
	base := launcherauth.API
	call("POST", base+"ticket", "", secret, "", nil, 401)
	w := call("POST", base+"pair", `{"id":"`+proof+`","label":"QA Windows"}`, "", "", nil, 200)
	var pair struct {
		URL string `json:"authorize_url"`
	}
	decode(w, &pair)
	browser, err := url.Parse(pair.URL)
	if err != nil || browser.Host != "game.test" || !strings.HasPrefix(browser.Fragment, "launcher=") {
		t.Fatal(pair)
	}
	payload := `{"pair":"` + strings.TrimPrefix(browser.Fragment, "launcher=") + `"}`
	call("POST", base+"approve", payload, "", "", owner, 403)
	call("POST", base+"approve", payload, "", "https://elsewhere.test", owner, 403)
	call("POST", base+"approve", payload, "", "https://game.test", nil, 401)
	expired, _ := launcherauth.Seal(key, launcherauth.Claims{Kind: launcherauth.Pair, Audience: "game.test", ID: proof, Label: "expired", Until: time.Now().Unix() - 1})
	call("POST", base+"approve", `{"pair":"`+expired+`"}`, "", "https://game.test", owner, 400)
	call("POST", base+"approve", payload, "", "https://game.test", owner, 200)
	call("POST", base+"approve", payload, "", "https://game.test", other, 409)
	call("DELETE", base+"devices/"+proof, "", "", "https://game.test", other, 200)
	for _, tc := range []struct {
		route, secret, origin, kind string
		cookie                      *http.Cookie
	}{
		{"ticket", secret, "", launcherauth.Files, nil},
		{"download", "", "https://game.test", launcherauth.Web, owner},
	} {
		var grant launcherauth.Grant
		decode(call("POST", base+tc.route, "{}", tc.secret, tc.origin, tc.cookie, 200), &grant)
		c, err := launcherauth.Open(pub, grant.Ticket, tc.kind, "files.test:8443", time.Now())
		if err != nil || c.AccountID != 17 {
			t.Fatalf("grant did not use stable account id: %+v %v", c, err)
		}
	}
	if _, err := db.SQL.Exec(`UPDATE account SET status='disabled' WHERE id=17`); err != nil {
		t.Fatal(err)
	}
	call("POST", base+"ticket", "", secret, "", nil, 401)
	call("POST", base+"download", "", "", "https://game.test", owner, 403)
	if _, err := db.SQL.Exec(`UPDATE account SET status='active' WHERE id=17`); err != nil {
		t.Fatal(err)
	}
	call("DELETE", base+"devices/"+proof, "", "", "https://game.test", owner, 200)
	call("POST", base+"ticket", "", secret, "", nil, 401)
	call("POST", base+"approve", payload, "", "https://game.test", owner, 409)
}
