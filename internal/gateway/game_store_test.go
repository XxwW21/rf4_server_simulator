package gateway

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rf4server/internal/accountauth"
	"rf4server/internal/store"
)

func TestNativeLoginAuthorizesGameStore(t *testing.T) {
	db := openGateTestDB(t)
	s, _ := newLoginGateTestServerWithNative(t, db, true, true)
	ctx := t.Context()
	hash, err := accountauth.HashGamePassword("store-preview")
	if err != nil {
		t.Fatal(err)
	}
	account, err := db.CreateAccountWithGameCredential(ctx, "game_store_test", "unused", hash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE profile SET silver=100000 WHERE uid=?", account.Userid); err != nil {
		t.Fatal(err)
	}
	const sku = "rf4.gold.5"
	if err := db.SetGameStorePrice(ctx, sku, 75000, "test-admin"); err != nil {
		t.Fatal(err)
	}
	call := func(method, target, body, secret string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "https://api.rf4game.ru"+target, strings.NewReader(body))
		req.Header.Set(store.GameStoreSessionHeader, secret)
		reply := httptest.NewRecorder()
		s.handler.ServeHTTP(reply, req)
		if reply.Code != want {
			t.Fatalf("%s: got HTTP %d, want %d", method, reply.Code, want)
		}
		return reply.Body.String()
	}
	secret := strings.Repeat("a", 64)
	quote := fmt.Sprintf(`{"sku":%q,"quantityHundredths":100}`, sku)
	call(http.MethodPost, "/game-store/quote", quote, secret, http.StatusUnauthorized)
	digest := sha1.Sum([]byte("store-preview"))
	reply := call(http.MethodGet, "/lv54/https://api.rf4game.ru/login.php?login=game_store_test&password="+hex.EncodeToString(digest[:]), "", secret, http.StatusOK)
	var session struct {
		Token      string `xml:"token"`
		LoginToken string `xml:"logintoken"`
	}
	if err := xml.Unmarshal([]byte(reply), &session); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{session.Token, session.LoginToken} {
		if token == "" {
			t.Fatal("game login did not return a wire token")
		}
		ok, err := db.HasGameStoreSession(ctx, account.Userid, token, time.Now().Unix())
		if err != nil || !ok {
			t.Fatalf("issued token could not load the storefront: %v %v", ok, err)
		}
	}
	call(http.MethodPost, "/game-store/quote", quote, secret, http.StatusOK)
	order := `{"sku":"rf4.gold.5","quantityHundredths":100,"priceMinor":75000,"requestId":"native-test-order"}`
	call(http.MethodPost, "/game-store/purchase", order, secret, http.StatusOK)
	call(http.MethodPost, "/game-store/purchase", order, secret, http.StatusOK)
	const premiumSKU = "rf4.premium.3d"
	if err := db.SetGameStorePrice(ctx, premiumSKU, 300, "test-admin"); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Unix()
	call(http.MethodPost, "/game-store/quote", `{"sku":"rf4.premium.3d","quantityHundredths":100}`, secret, http.StatusOK)
	premium := `{"sku":"rf4.premium.3d","quantityHundredths":100,"priceMinor":300,"requestId":"native-test-membership"}`
	call(http.MethodPost, "/game-store/purchase", premium, secret, http.StatusOK)
	call(http.MethodPost, "/game-store/purchase", premium, secret, http.StatusOK)
	p, err := db.GetProfile(ctx, account.Userid)
	if err != nil || p.Gold != 200 || p.Silver != 25000 || p.Membership != 1 ||
		p.MembershipExp < before+3*86400 || p.MembershipExp > time.Now().Unix()+3*86400 {
		t.Fatalf("store purchase balance: %+v %v", p, err)
	}
}
