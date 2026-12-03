package store

import (
	"context"
	"strings"
	"testing"
)

func TestGameStoreSettlement(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 76)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,name,silver,gold) VALUES(42,'兑换测试',80000,0);
		INSERT INTO account(username,password_hash,userid,created_ts,updated_ts) VALUES('store_test','test',42,0,0)`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const uid, now = 42, 1700000000
	secret := strings.Repeat("a", 64)
	if err := db.SaveGameStoreSession(ctx, secret, "token", "login-token", uid, now); err != nil {
		t.Fatal(err)
	}
	if active, err := db.HasGameStoreSession(ctx, uid, "login-token", now); err != nil || !active {
		t.Fatalf("patched retail session: %v %v", active, err)
	}
	if active, err := db.HasGameStoreSession(ctx, uid, "unpatched-token", now); err != nil || active {
		t.Fatalf("unpatched session must not receive retail offers: %v %v", active, err)
	}
	const goldSKU, premiumSKU = "rf4.gold.any", "rf4.premium.3d"
	if _, err := db.QuoteGameStore(ctx, goldSKU, 150); membershipCode(err) != "not_available" {
		t.Fatalf("missing price: %v", err)
	}
	if err := db.SetGameStorePrice(ctx, goldSKU, 15000, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetGameStorePrice(ctx, premiumSKU, 75, "admin"); err != nil {
		t.Fatal(err)
	}
	quote, err := db.QuoteGameStore(ctx, goldSKU, 150)
	if err != nil || quote.Price != 22500 {
		t.Fatalf("1.5 * 150 = 225 silver: %+v %v", quote, err)
	}
	buy := func(order GameStoreOrder, id string) (GameStoreOrder, error) {
		return db.BuyGameStore(ctx, uid, secret, order, id, now)
	}
	gold := GameStoreOrder{SKU: goldSKU, Quantity: 150, Price: 22500}
	if _, err := buy(GameStoreOrder{SKU: goldSKU, Quantity: 150, Price: 1}, "quote-stale"); membershipCode(err) != "price_changed" {
		t.Fatalf("client price must match the current quote: %v", err)
	}
	premium := GameStoreOrder{SKU: premiumSKU, Quantity: 100, Price: 75}
	if _, err := buy(premium, "no-gold-yet"); membershipCode(err) != "insufficient_gold" {
		t.Fatalf("wallet should reject a purchase without gold: %v", err)
	}
	if _, err := buy(gold, "gold-order"); err != nil {
		t.Fatal(err)
	}
	if _, err := buy(gold, "gold-order"); err != nil {
		t.Fatal(err)
	}
	if _, err := buy(premium, "gold-order"); membershipCode(err) != "request_conflict" {
		t.Fatalf("reused order ID accepted: %v", err)
	}
	first, err := buy(premium, "member-first")
	if err != nil || first.ExpiresAt != now+3*86400 {
		t.Fatalf("first membership: %+v %v", first, err)
	}
	second, err := buy(premium, "member-renew")
	if err != nil || second.ExpiresAt != now+6*86400 {
		t.Fatalf("renewed membership: %+v %v", second, err)
	}
	profile, err := db.GetProfile(ctx, uid)
	if err != nil || profile.Silver != 57500 || profile.Gold != 0 || profile.Membership != 1 || profile.MembershipExp != second.ExpiresAt {
		t.Fatalf("settled profile: %+v %v", profile, err)
	}
	assertCount(t, db, `SELECT count(*) FROM game_store_order`, 3)
	assertCount(t, db, `SELECT count(*) FROM txn WHERE kind='game_store'`, 3)
	assertCount(t, db, `SELECT count(*) FROM admin_queue`, 3)
}
