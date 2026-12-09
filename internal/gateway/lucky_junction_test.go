package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"rf4server/internal/store"
)

func TestLuckyJunctionSessionAndAtomicReplay(t *testing.T) {
	db := openGateTestDB(t)
	gateway, _ := newLoginGateTestServerWithNative(t, db, true, true)
	ctx := t.Context()
	account, err := db.CreateAccountWithGameCredential(ctx, "wheel_test", "unused", "wheel-credential")
	if err != nil {
		t.Fatal(err)
	}
	uid := account.Userid
	const secret = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := db.SaveGameStoreSession(ctx, secret, "wheel-session-token", "wheel-login-token", uid, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE profile SET silver=1000 WHERE uid=?", uid); err != nil {
		t.Fatal(err)
	}
	call := func(path, body, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "https://api.rf4game.ru/game-store/"+path, strings.NewReader(body))
		r.Header.Set(store.GameStoreSessionHeader, key)
		w := httptest.NewRecorder()
		gateway.handler.ServeHTTP(w, r)
		return w
	}
	open := func(want int) store.LuckyJunctionView {
		t.Helper()
		w := call("lucky-junction", "{}", secret)
		if w.Code != want {
			t.Fatalf("open HTTP %d, want %d: %s", w.Code, want, w.Body)
		}
		var view store.LuckyJunctionView
		if w.Code == 200 && json.Unmarshal(w.Body.Bytes(), &view) != nil {
			t.Fatalf("invalid view: %s", w.Body)
		}
		return view
	}
	if w := call("lucky-junction", "{}", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated open HTTP %d", w.Code)
	}
	open(http.StatusConflict)
	if err := db.SetPlayerLocation(ctx, uid, store.LuckyJunctionLevel, store.LuckyJunctionLevel, 0); err != nil {
		t.Fatal(err)
	}
	spin := func(id uint32, rev string) string { return fmt.Sprintf(`{"callId":%d,"revision":%q}`, id, rev) }
	requireCode := func(w *httptest.ResponseRecorder, code string) {
		t.Helper()
		var result struct{ Code string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 409 || result.Code != code {
			t.Fatalf("wanted conflict %q, got %d %s", code, w.Code, w.Body)
		}
	}
	disabled := open(http.StatusOK)
	if disabled.Enabled || len(disabled.Prizes) != 24 || disabled.CostMinor != 500 || disabled.BalanceMinor != 1000 {
		t.Fatalf("unexpected initial config %+v", disabled)
	}
	requireCode(call("lucky-junction-spin", spin(1, disabled.Revision), secret), "disabled")
	set := func(cost int) {
		t.Helper()
		config := fmt.Sprintf(`{"enabled":true,"costMinor":%d,"prizes":[{"label":"Test A","silverMinor":125},{"label":"Test B","silverMinor":125}]}`, cost)
		if err := db.TunableSet(ctx, store.LuckyJunctionTunable, config, "test"); err != nil {
			t.Fatal(err)
		}
	}
	set(500)
	view := open(http.StatusOK)
	requireCode(call("lucky-junction-spin", spin(2, disabled.Revision), secret), "config_changed")
	body := spin(3, view.Revision)
	results := make([]*httptest.ResponseRecorder, 4)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i] = call("lucky-junction-spin", body, secret) })
	}
	wg.Wait()
	var receipt store.LuckyJunctionResult
	for _, w := range results {
		if w.Code != 200 || w.Body.String() != results[0].Body.String() {
			t.Fatalf("replay differs: HTTP %d %s", w.Code, w.Body)
		}
	}
	if err := json.Unmarshal(results[0].Body.Bytes(), &receipt); err != nil || receipt.BalanceMinor != 625 ||
		receipt.CostMinor != 500 || receipt.Index < 0 || receipt.Index > 1 || receipt.Prize != view.Prizes[receipt.Index] {
		t.Fatalf("unexpected settlement %+v: %v", receipt, err)
	}
	set(700)
	changed := open(http.StatusOK)
	if w := call("lucky-junction-spin", body, secret); w.Code != 200 || w.Body.String() != results[0].Body.String() {
		t.Fatalf("receipt after config edit: %d %s", w.Code, w.Body)
	}
	requireCode(call("lucky-junction-spin", spin(3, changed.Revision), secret), "request_conflict")
	requireCode(call("lucky-junction-spin", spin(4, changed.Revision), secret), "insufficient_silver")
	var balance, txns, receipts, queued int64
	if err := db.SQL.QueryRowContext(ctx, `SELECT silver,
		(SELECT COUNT(*) FROM txn WHERE uid=? AND kind='lucky_junction' AND silver_delta=-375),
		(SELECT COUNT(*) FROM request_receipts WHERE main=255 AND sub=1),
		(SELECT COUNT(*) FROM admin_queue WHERE json_extract(payload,'$.op')='refresh_player')
		FROM profile WHERE uid=?`, uid, uid).Scan(&balance, &txns, &receipts, &queued); err != nil ||
		balance != 625 || txns != 1 || receipts != 1 || queued != 1 {
		t.Fatalf("balance=%d transactions=%d receipts=%d queued=%d err=%v", balance, txns, receipts, queued, err)
	}
}
