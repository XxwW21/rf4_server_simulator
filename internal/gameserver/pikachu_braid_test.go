package gameserver

import (
	"bytes"
	"path/filepath"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/limitedgear"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestPikachuBraidShelfPurchase(t *testing.T) {
	const uid = 1000001
	const shop = "fishing_store_02"
	const price = 1396
	ctx := t.Context()
	db, err := store.OpenWithStatic(filepath.Join(t.TempDir(), "player.db"), filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	definition, err := db.GetItemDef(ctx, 16440)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStrengthKg(definition); got != 300 {
		t.Fatalf("braid strength = %v kg, want 300", got)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, "UPDATE profile SET gold=50000 WHERE uid=?", uid); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "pikachu-braid"}}, logging.Discard(), nil)
	srv.SetDB(db)
	client := newReceiptTestSession(t, srv, 1, "pikachu-braid-test")
	client.sess.equipmentPack = true
	list, err := proto.EncodeValue(proto.Args524(proto.StrVal(shop)), srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	purchase, err := proto.EncodeValue(proto.Args524(proto.StrVal(shop), proto.StrVal(limitedgear.Braid), proto.U64(price)), srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	client.send(22, 1, 1, list, 0)
	shelf := waitReceiptResponse(t, client)
	if shelf.Marker != -2 || !bytes.Contains(shelf.Body, []byte(limitedgear.Reel)) || bytes.Contains(shelf.Body, []byte(limitedgear.Braid)) {
		t.Fatal("previous pack should see the reel but not the braid")
	}
	client.send(22, 3, 2, purchase, 0)
	if got := waitReceiptResponse(t, client); got.Marker != -3 {
		t.Fatal("previous pack could buy the braid")
	}

	client.sess.braidPack = true
	client.send(22, 1, 3, list, 0)
	shelf = waitReceiptResponse(t, client)
	if shelf.Marker != -2 {
		t.Fatal("new pack failed to list the shop")
	}
	offers, _, err := proto.DecodeValue(shelf.Body, 0, srv.Table())
	if err != nil || offers.ArgCodeStr() != "140" {
		t.Fatalf("decode shop offers: %v", err)
	}
	var found bool
	for _, item := range offers.Items {
		if item.Fields[0].StrOr() == limitedgear.Braid {
			found = item.Fields[2].U64() == price
			break
		}
	}
	if !found {
		t.Fatal("shop did not list the braid at 13.96 gold")
	}
	client.send(22, 3, 4, purchase, 0)
	if got := waitReceiptResponse(t, client); got.Marker != -2 {
		t.Fatalf("purchase failed: %x", got.Body)
	}
	items, err := db.ListItemsByContainer(ctx, uid, "backpack")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ItemID != limitedgear.Braid || item.NumericID != 16440 {
			continue
		}
		rod, err := srv.CreateItem(ctx, uid, limitedgear.Rod, "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		sess := newProbeSess(srv)
		sess.Userid = uid
		runRodSet(t, srv, sess, rod.GUID, item.GUID, 0)
		components, err := db.ListRigComponents(ctx, rod.GUID)
		if err != nil {
			t.Fatal(err)
		}
		for _, component := range components {
			line, err := db.GetItemByGUID(ctx, component.GUID)
			if err == nil && line.ItemID == limitedgear.Braid && line.NumericID == 16440 {
				return
			}
		}
		t.Fatal("purchased braid was not attached to the special rod")
	}
	t.Fatal("purchased braid is missing from the backpack")
}
