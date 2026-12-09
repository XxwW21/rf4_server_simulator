package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	if _, err := db.SQL.ExecContext(ctx, "UPDATE profile SET silver=1000,gold=2500 WHERE uid=?", uid); err != nil {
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
		w := call("lucky-junction", `{"currency":"gold"}`, secret)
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
	spin := func(id uint32, rev string) string {
		return fmt.Sprintf(`{"callId":%d,"revision":%q,"currency":"gold","mixedRewards":true,"weightedOdds":true}`, id, rev)
	}
	requireCode := func(w *httptest.ResponseRecorder, code string) {
		t.Helper()
		var result struct{ Code string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 409 || result.Code != code {
			t.Fatalf("wanted conflict %q, got %d %s", code, w.Code, w.Body)
		}
	}
	requireCode(call("lucky-junction", "{}", secret), "currency_changed")
	disabled := open(http.StatusOK)
	if disabled.Enabled || len(disabled.Prizes) != 24 || len(disabled.Slots) != 24 ||
		disabled.GoldCostMinor != 2000 || disabled.GoldBalanceMinor != 2500 {
		t.Fatalf("unexpected initial config %+v", disabled)
	}
	requireCode(call("lucky-junction-spin", spin(1, disabled.Revision), secret), "disabled")
	set := func(lastLabel string, mixed, customOdds bool) {
		t.Helper()
		config := store.LuckyJunctionConfig{Enabled: true}
		for i, label := range []string{"Test A", "Test B", "Test C", "Test D", lastLabel} {
			prize := store.LuckyJunctionPrize{Label: label, SilverMinor: 125}
			if mixed {
				prize.GoldMinor = 300
				prize.Items = []store.LuckyJunctionItem{{ItemID: "qa_rod", Name: "测试竿", Qty: 2}}
			}
			if customOdds {
				probability := 0
				if i == 1 {
					probability = 10000
				}
				prize.ProbabilityBps = &probability
			}
			config.Prizes = append(config.Prizes, prize)
		}
		raw, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.TunableSet(ctx, store.LuckyJunctionTunable, string(raw), "test"); err != nil {
			t.Fatal(err)
		}
	}
	set("Test E", false, false)
	view := open(http.StatusOK)
	if view.GoldCostMinor != 2000 || view.GoldBalanceMinor != 2500 || len(view.Slots) != 24 {
		t.Fatalf("legacy pool returned incorrect gold configuration: %+v", view)
	}
	counts := make(map[int]int)
	for _, index := range view.Slots {
		counts[index]++
	}
	for index := -1; index < len(view.Prizes); index++ {
		if counts[index] != 4 {
			t.Fatalf("expected four tiles per prize and four blank tiles, got %v", counts)
		}
	}
	legacy := fmt.Sprintf(`{"callId":2,"revision":%q}`, view.Revision)
	requireCode(call("lucky-junction-spin", legacy, secret), "currency_changed")
	requireCode(call("lucky-junction-spin", spin(2, disabled.Revision), secret), "config_changed")
	set("Test E", true, true)
	requireCode(call("lucky-junction", `{"currency":"gold"}`, secret), "update_required")
	requireCode(call("lucky-junction", `{"currency":"gold","mixedRewards":true}`, secret), "update_required")
	mixed := call("lucky-junction", `{"currency":"gold","mixedRewards":true,"weightedOdds":true}`, secret)
	if err := json.Unmarshal(mixed.Body.Bytes(), &view); err != nil || mixed.Code != http.StatusOK || len(view.Prizes[0].Items) != 1 {
		t.Fatalf("mixed pool response: HTTP %d %s (%v)", mixed.Code, mixed.Body, err)
	}
	if len(view.SlotWeights) != len(view.Slots) {
		t.Fatalf("missing slot weights: %+v", view)
	}
	for slot, index := range view.Slots {
		want := 0
		if index == 1 {
			want = 10000
		}
		if view.SlotWeights[slot] != want {
			t.Fatalf("slot %d weight %d, want %d", slot, view.SlotWeights[slot], want)
		}
	}
	legacy = fmt.Sprintf(`{"callId":3,"revision":%q,"currency":"gold","mixedRewards":true}`, view.Revision)
	requireCode(call("lucky-junction-spin", legacy, secret), "update_required")
	body := spin(3, view.Revision)
	requireCode(call("lucky-junction-spin", body, secret), "invalid_prize")
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO item_def(numeric_id,item_id,category) VALUES(8001,'qa_rod',4)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, `CREATE TRIGGER reject_wheel_mail BEFORE INSERT ON mail
		BEGIN SELECT RAISE(ABORT,'test mail failure'); END`); err != nil {
		t.Fatal(err)
	}
	if w := call("lucky-junction-spin", body, secret); w.Code != http.StatusInternalServerError {
		t.Fatalf("failed prize delivery HTTP %d: %s", w.Code, w.Body)
	}
	if _, err := db.SQL.ExecContext(ctx, "DROP TRIGGER reject_wheel_mail"); err != nil {
		t.Fatal(err)
	}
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
	if err := json.Unmarshal(results[0].Body.Bytes(), &receipt); err != nil || receipt.GoldBalanceMinor != 800 ||
		receipt.GoldCostMinor != 2000 || receipt.Index != 1 ||
		receipt.Slot < 0 || receipt.Slot >= len(view.Slots) || view.Slots[receipt.Slot] != receipt.Index ||
		receipt.MailID <= 0 || !reflect.DeepEqual(receipt.Prize, view.Prizes[receipt.Index]) {
		t.Fatalf("unexpected settlement %+v: %v", receipt, err)
	}
	mails, err := db.MailList(ctx, uid, true)
	if err != nil || len(mails) != 1 || mails[0].ID != receipt.MailID {
		t.Fatalf("expected one reward mail, got %v (%v)", mails, err)
	}
	var attachments []store.MailItem
	if err := json.Unmarshal([]byte(mails[0].ItemsJSON), &attachments); err != nil ||
		len(attachments) != 1 || attachments[0].ItemID != "qa_rod" || attachments[0].Qty != 2 || !attachments[0].GrantEach {
		t.Fatalf("unexpected prize attachments: %v (%v)", attachments, err)
	}
	set("Test F", false, false)
	changed := open(http.StatusOK)
	if w := call("lucky-junction-spin", body, secret); w.Code != 200 || w.Body.String() != results[0].Body.String() {
		t.Fatalf("receipt after config edit: %d %s", w.Code, w.Body)
	}
	requireCode(call("lucky-junction-spin", spin(3, changed.Revision), secret), "request_conflict")
	requireCode(call("lucky-junction-spin", spin(4, changed.Revision), secret), "insufficient_gold")
	var silver, gold, txns, receipts, queued int64
	if err := db.SQL.QueryRowContext(ctx, `SELECT silver,gold,
		(SELECT COUNT(*) FROM txn WHERE uid=? AND kind='lucky_junction' AND silver_delta=125 AND gold_delta=-1700),
		(SELECT COUNT(*) FROM request_receipts WHERE main=255 AND sub=1),
		(SELECT COUNT(*) FROM admin_queue WHERE json_extract(payload,'$.op')='refresh_player' AND json_extract(payload,'$.mail_id')=?)
		FROM profile WHERE uid=?`, uid, receipt.MailID, uid).Scan(&silver, &gold, &txns, &receipts, &queued); err != nil ||
		silver != 1125 || gold != 800 || txns != 1 || receipts != 1 || queued != 1 {
		t.Fatalf("silver=%d gold=%d transactions=%d receipts=%d queued=%d err=%v", silver, gold, txns, receipts, queued, err)
	}
}
