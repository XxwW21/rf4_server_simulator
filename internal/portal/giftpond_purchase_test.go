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

	"rf4server/internal/giftpond"
	"rf4server/internal/store"
)

func TestGiftPondPurchasePendingAndIdempotency(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "giftpond-portal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	const uid = int64(77)
	if _, err := db.EnsureProfile(context.Background(), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET silver=?, gold=? WHERE uid=?`,
		giftpond.SilverCostCents, giftpond.GoldCostCents, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(context.Background(), "giftpond_enabled", "1", "test"); err != nil {
		t.Fatal(err)
	}
	s := New(db, func(string) int64 { return uid })
	token, perr := s.issueSession(uid, "192.0.2.20")
	if perr != nil {
		t.Fatal(perr)
	}
	reqID := "giftpond-test-1"
	raw, _ := json.Marshal(giftpond.Pending{
		ID:        reqID,
		CreatedAt: time.Now().Unix(),
		Status:    giftpond.PendingStatusPending,
	})
	call := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "https://game.test"+path, strings.NewReader(body))
		r.RemoteAddr = "192.0.2.20:5000"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	getPending := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "https://game.test/portal/api/giftpond/pending", nil)
		r.RemoteAddr = "192.0.2.20:5000"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := getPending(); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"pending":false`) {
		t.Fatalf("empty pending response: %d %s", w.Code, w.Body)
	}
	if err := db.KVSet(context.Background(), giftpond.PendingKey(uid), string(raw)); err != nil {
		t.Fatal(err)
	}
	if w := getPending(); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), reqID) {
		t.Fatalf("pending response: %d %s", w.Code, w.Body)
	}
	notice, _ := json.Marshal(giftpond.Notification{
		ID:        "notice-1",
		Text:      "福袋，开出：银币 50",
		CreatedAt: time.Now().Unix(),
	})
	if err := db.KVSet(context.Background(), giftpond.NotificationKey(uid), string(notice)); err != nil {
		t.Fatal(err)
	}
	if w := getPending(); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "notice-1") {
		t.Fatalf("notification response: %d %s", w.Code, w.Body)
	}
	if w := getPending(); strings.Contains(w.Body.String(), "notice-1") {
		t.Fatalf("notification was replayed: %s", w.Body)
	}
	for range 2 {
		w := call("/portal/api/giftpond/purchase", `{"requestID":"giftpond-test-1","currency":"silver"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("purchase response: %d %s", w.Code, w.Body)
		}
	}
	p, err := db.GetProfile(context.Background(), uid)
	if err != nil || p.Silver != 0 || p.Gold != giftpond.GoldCostCents {
		t.Fatalf("silver purchase/replay wrong: %+v err=%v", p, err)
	}
	state, err := db.GetTripState(context.Background(), uid, giftpond.MapKey)
	if err != nil || state == nil || state.RemainingSec != float64(giftpond.DurationSeconds) {
		t.Fatalf("trip state wrong: %+v err=%v", state, err)
	}
	var access int
	if err := db.SQL.QueryRow(
		`SELECT COUNT(*) FROM place_access WHERE uid=? AND place=? AND kind='trip'`,
		uid, giftpond.MapKey).Scan(&access); err != nil || access != 1 {
		t.Fatalf("trip access=%d err=%v", access, err)
	}
}

func TestGiftPondPurchaseGoldAndCancel(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "giftpond-portal-gold.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	const uid = int64(78)
	if _, err := db.EnsureProfile(context.Background(), uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET silver=123, gold=? WHERE uid=?`,
		giftpond.GoldCostCents, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(context.Background(), "giftpond_enabled", "1", "test"); err != nil {
		t.Fatal(err)
	}
	s := New(db, func(string) int64 { return uid })
	token, perr := s.issueSession(uid, "192.0.2.21")
	if perr != nil {
		t.Fatal(perr)
	}
	writePending := func(id string) {
		raw, _ := json.Marshal(giftpond.Pending{
			ID:        id,
			CreatedAt: time.Now().Unix(),
			Status:    giftpond.PendingStatusPending,
		})
		if err := db.KVSet(context.Background(), giftpond.PendingKey(uid), string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	call := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost,
			"https://game.test/portal/api/giftpond/purchase", strings.NewReader(body))
		r.RemoteAddr = "192.0.2.21:5000"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	writePending("gold-1")
	if w := call(`{"requestID":"gold-1","currency":"gold"}`); w.Code != http.StatusOK {
		t.Fatalf("gold purchase: %d %s", w.Code, w.Body)
	}
	p, _ := db.GetProfile(context.Background(), uid)
	if p.Silver != 123 || p.Gold != 0 {
		t.Fatalf("gold purchase wrong: %+v", p)
	}

	writePending("cancel-1")
	if w := call(`{"requestID":"cancel-1","currency":"cancel"}`); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	raw, ok, err := db.KVGet(context.Background(), giftpond.PendingKey(uid))
	if err != nil || !ok || !strings.Contains(raw, giftpond.PendingStatusCancelled) {
		t.Fatalf("cancel status raw=%q ok=%v err=%v", raw, ok, err)
	}
}
