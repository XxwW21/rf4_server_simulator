package gameserver

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/limitedgear"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestMailSendFullSpoolAndInventorySync(t *testing.T) {
	const sender, recipient = 2351, 2352
	for _, tc := range []struct {
		name                  string
		itemID                string
		length, request, sent int64
		push                  uint8
		legacyLength          bool
	}{
		{"full spool", limitedgear.Braid, 1200, 1, 1200, 21, false},
		{"used spool", limitedgear.Braid, 1175, 1, 1175, 21, false},
		{"legacy spool length", limitedgear.Braid, 1199, 1, 1199, 21, true},
		{"explicit meters", limitedgear.Braid, 1200, 250, 250, 22, false},
		{"partial stack", "mail_test_bait", 5, 2, 2, 22, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var srv *Server
			var db *store.DB
			if tc.itemID == limitedgear.Braid {
				var err error
				db, err = store.OpenWithStatic(filepath.Join(t.TempDir(), "player.db"),
					filepath.Join("..", "..", "server_data", "static.sqlite3"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if err := db.Migrate(); err != nil {
					t.Fatal(err)
				}
				srv = NewServer(config.Game{Tunnel: config.Tunnel{PSK: "mail-spool-test"}}, logging.Discard(), nil)
				srv.SetDB(db)
			} else {
				srv, db = newEconomyTxTestServer(t)
				seedEconomyItemDef(t, db, 9452, tc.itemID, 27)
			}
			for _, uid := range []int64{sender, recipient} {
				if _, err := db.EnsureProfile(ctx, uid); err != nil {
					t.Fatal(err)
				}
			}
			source := economyTestItem(t, srv, sender, tc.itemID, "backpack", tc.length)
			fields, err := FieldsFromJSON(source.FieldsJSON)
			if err != nil || !setItemQty(source.WireClass, fields, uint64(tc.length)) {
				t.Fatalf("cannot set fixture length: %v", err)
			}
			if tc.legacyLength {
				fields[stackQtyFieldIdx(source.WireClass)].Num = nil
			}
			encodedFields, err := FieldsToJSON(fields)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpdateItemFields(ctx, source.GUID, encodedFields, tc.length, source.Durability, source.Workmanship, source.RigGUID); err != nil {
				t.Fatal(err)
			}

			online := newMailTestSession(t, srv, 1, sender)
			request := proto.Args524(proto.U32(recipient), proto.Guid(source.GUID), proto.U32(uint32(tc.request)))
			body, err := proto.EncodeValue(request, online.sess.Table())
			if err != nil {
				t.Fatal(err)
			}
			srv.handleEnvelopePayload(online.sess, proto.BuildRequestEnvelope(11, 19, 2, append(body, 0)))
			select {
			case env := <-online.envelopes:
				if env == nil || env.Marker != -2 || env.CallID != 11 {
					t.Fatalf("expected the successful send reply before inventory pushes: %+v", env)
				}
				reply, _, err := proto.DecodeValue(env.Body, 0, online.sess.Table())
				if err != nil || len(reply.Items) != 1 {
					t.Fatalf("unexpected send reply: %v", err)
				}
				if length, ok := itemStackQtyValue(source.WireClass, reply.Items[0].Fields); !ok || length != uint64(tc.sent) {
					t.Fatalf("send reply reports %d, want %d", length, tc.sent)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("send reply did not arrive")
			}

			update := nextMailTestPush(t, online, 4, tc.push)
			wantLeft := tc.length - tc.sent
			if tc.push == 21 {
				item, err := db.GetItemByGUID(ctx, source.GUID)
				if item != nil || (err != nil && !errors.Is(err, sql.ErrNoRows)) {
					t.Fatalf("sent spool remained in the sender inventory: %v", err)
				}
				if guids := deepGUIDs(update); len(guids) != 1 || guids[0] != source.GUID {
					t.Fatalf("sender removal push did not identify the sent spool: %+v", update)
				}
			} else {
				left, err := db.GetItemByGUID(ctx, source.GUID)
				if err != nil || left.Qty != wantLeft {
					t.Fatalf("sender inventory differs from the unmailed remainder: %+v %v", left, err)
				}
				if len(update.Items) != 1 {
					t.Fatalf("unexpected inventory delta: %+v", update)
				}
				if length, ok := itemStackQtyValue(source.WireClass, update.Items[0].Fields); !ok || length != uint64(wantLeft) ||
					update.Items[0].Field(fieldIdxByCS(source.WireClass, csGUID)).Hex != source.GUID {
					t.Fatalf("sender did not receive the authoritative remainder: %d", length)
				}
			}

			var id int64
			var snapshot string
			if err := db.SQL.QueryRowContext(ctx, `SELECT id, items_json FROM mail WHERE uid=? AND sender=?`, recipient, sender).Scan(&id, &snapshot); err != nil {
				t.Fatal(err)
			}
			var attachments []store.MailItem
			if err := json.Unmarshal([]byte(snapshot), &attachments); err != nil || len(attachments) != 1 || attachments[0].Qty != tc.sent {
				t.Fatalf("mail snapshot did not store the actual sent length or count: %v", err)
			}
			accept := economyTestCtx(srv, recipient, proto.Args524(proto.Guid(mailIDToGUID(id))))
			n, items, err := srv.acceptMails(accept, []int64{id})
			if err != nil || n != 1 || len(items) != 1 || items[0].Qty != tc.sent {
				t.Fatalf("recipient did not receive the sent quantity: n=%d items=%v err=%v", n, items, err)
			}
		})
	}
}
