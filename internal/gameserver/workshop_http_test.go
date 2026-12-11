package gameserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rf4server/internal/store"
)

func TestLauncherWorkshopUsesCurrentAccountAndSingleSettlement(t *testing.T) {
	t.Run("shared production catalog", func(t *testing.T) {
		e := equipTest(t)
		ctx := t.Context()
		account, err := e.DB.CreateAccount(ctx, "workshop-tester", "test-hash")
		if err != nil {
			t.Fatal(err)
		}
		e.sess.Userid = account.Userid
		e.sess.Token = "current-game-token"
		if err := e.DB.UpdateBalance(ctx, account.Userid, 3_000_000, 0, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := e.CreateItem(ctx, account.Userid, "enhance_stone", "backpack", 20); err != nil {
			t.Fatal(err)
		}
		const id = "carp_10140_13_4_50_plus1"
		rod := e.item(t, id)
		e.diag(t, rod.GUID)
		terms, err := e.DB.GetEnhancementRule(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		terms.SuccessPercent = 100
		if err := e.DB.SetEnhancementRule(ctx, terms, "test"); err != nil {
			t.Fatal(err)
		}
		handler := e.WorkshopHTTPHandler()
		secret := strings.Repeat("a", 64)
		if err := e.DB.SaveGameStoreSession(ctx, secret, e.sess.Token, "login-token", account.Userid, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
		call := func(path, key, address, ticket string, status int) workshopHTTPDialog {
			t.Helper()
			data, _ := json.Marshal(map[string]string{"itemId": id, "ticket": ticket})
			req := httptest.NewRequest(http.MethodPost, "/game-workshop/"+path, strings.NewReader(string(data)))
			req.RemoteAddr = address
			req.Header.Set(store.GameStoreSessionHeader, key)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != status {
				t.Fatalf("%s returned %d, expected %d: %s", path, w.Code, status, w.Body.String())
			}
			var dialog workshopHTTPDialog
			if status != http.StatusNotFound {
				if err := json.Unmarshal(w.Body.Bytes(), &dialog); err != nil {
					t.Fatal(err)
				}
			}
			return dialog
		}
		const local = "127.0.0.1:12345"
		call("quote", secret, "192.0.2.1:12345", "", http.StatusNotFound)
		call("quote", strings.Repeat("b", 64), local, "", http.StatusUnauthorized)
		quote := call("quote", secret, local, "", http.StatusOK)
		if !quote.Confirm || quote.Ticket == "" || !strings.Contains(quote.Detail, "10 颗") ||
			!strings.Contains(quote.Detail, "10000.00 银币") {
			t.Fatalf("unexpected quote: %+v", quote)
		}
		call("confirm", secret, local, quote.Ticket+"bad", http.StatusConflict)
		for i := 0; i < 2; i++ {
			result := call("confirm", secret, local, quote.Ticket, http.StatusOK)
			if result.Title != "强化成功" || result.Detail != "" || !result.ReturnToWorkshop {
				t.Fatalf("unexpected result: %+v", result)
			}
		}
		var balance, stones, upgraded int64
		if err := e.DB.SQL.QueryRowContext(ctx, `SELECT silver,
			(SELECT sum(qty) FROM item WHERE uid=? AND item_id='enhance_stone'),
			(SELECT count(*) FROM item WHERE uid=? AND item_id='carp_10140_13_4_50_plus2')
			FROM profile WHERE uid=?`, account.Userid, account.Userid, account.Userid).Scan(&balance, &stones, &upgraded); err != nil ||
			balance != 2_000_000 || stones != 10 || upgraded != 1 {
			t.Fatalf("wrong committed inventory %d, %d, %d: %v", balance, stones, upgraded, err)
		}
	})
}
