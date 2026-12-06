package gameserver

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/limitedgear"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestMailLineTransferPreservesSentLength(t *testing.T) {
	const sender, recipient = 2341, 2342
	cases := []struct {
		name, itemID   string
		original, sent int64
		legacySnapshot bool
	}{
		{"braid", limitedgear.Braid, 1200, 250, false},
		{"old_braid_snapshot", limitedgear.Braid, 1200, 1, true},
		{"leader_wire", "br_leader_40077", 15, 3, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := store.OpenWithStatic(filepath.Join(t.TempDir(), "player.db"),
				filepath.Join("..", "..", "server_data", "static.sqlite3"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := db.Migrate(); err != nil {
				t.Fatal(err)
			}
			srv := NewServer(config.Game{}, logging.Discard(), nil)
			srv.SetDB(db)
			for _, uid := range []int64{sender, recipient} {
				if _, err := db.EnsureProfile(ctx, uid); err != nil {
					t.Fatal(err)
				}
			}
			source := economyTestItem(t, srv, sender, tc.itemID, "backpack", 1)
			own := economyTestItem(t, srv, recipient, tc.itemID, "backpack", 1)
			if got := srv.itemLength(ctx, source); got != tc.original {
				t.Fatalf("fixture length=%d, want %d", got, tc.original)
			}
			if _, err := db.SQL.ExecContext(ctx, `
				UPDATE item SET durability=0.6, workmanship=0.7 WHERE guid=?`, source.GUID); err != nil {
				t.Fatal(err)
			}

			if tc.legacySnapshot {
				row, err := db.GetItemByGUID(ctx, source.GUID)
				if err != nil {
					t.Fatal(err)
				}
				old, err := mailItemSnapshotFromRow(row, tc.sent, false)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal([]store.MailItem{old})
				if err != nil {
					t.Fatal(err)
				}
				tx, err := db.SQL.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if taken, err := consumeItemQtyTx(ctx, tx, row, tc.sent); err != nil || taken != tc.sent {
					t.Fatalf("legacy sender debit: taken=%d err=%v", taken, err)
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO mail(uid,sender,kind,text,items_json,attachment_snapshot_version,created_ts,read)
					VALUES(?,?,1,'',?,?,0,0)`, recipient, sender, string(raw), mailItemSnapshotVersion); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			} else {
				send := economyTestCtx(srv, sender, proto.Args524(
					proto.U32(recipient), proto.U32(uint32(tc.sent)), proto.Guid(source.GUID)))
				if body, ok := hMailSendItem(send); !ok || len(body) == 0 || body[0] == 0x0f {
					t.Fatalf("19/2 did not send attachment: ok=%v body=%x", ok, body)
				}
			}
			var id int64
			var raw string
			if err := db.SQL.QueryRowContext(ctx, `SELECT id, items_json FROM mail WHERE uid=? AND sender=?`,
				recipient, sender).Scan(&id, &raw); err != nil {
				t.Fatal(err)
			}
			var attachment []store.MailItem
			if err := json.Unmarshal([]byte(raw), &attachment); err != nil || len(attachment) != 1 {
				t.Fatalf("invalid attachment snapshot: %v", err)
			}
			if attachment[0].Qty != tc.sent || attachment[0].GUID != source.GUID {
				t.Fatalf("mail metadata did not retain the sent length and source identity")
			}

			accept := economyTestCtx(srv, recipient, proto.Args524(proto.Guid(mailIDToGUID(id))))
			count, received, err := srv.acceptMails(accept, []int64{id})
			if err != nil || count != 1 || len(received) != 1 {
				t.Fatalf("mail should deliver the sent line, got count=%d items=%d err=%v", count, len(received), err)
			}
			got := received[0]
			if got.GUID == source.GUID || got.GUID == own.GUID || got.UID != recipient ||
				got.ItemID != tc.itemID || got.WireClass != source.WireClass || got.Qty != tc.sent ||
				got.Durability != 0.6 || got.Workmanship != 0.7 {
				t.Fatalf("wrong claimed instance: %+v", got)
			}
			if length := srv.itemLength(ctx, got); length != tc.sent {
				t.Fatalf("claim delivered %d meters, want %d", length, tc.sent)
			}
			tree, err := srv.ItemToTree(ctx, got)
			if err != nil || tree.Field(fieldIdxByCS(got.WireClass, csGUID)).Hex != got.GUID {
				t.Fatalf("client inventory tree did not retain the new instance GUID: %v", err)
			}

			if !tc.legacySnapshot {
				savedFields, err := FieldsFromJSON(attachment[0].FieldsJSON)
				if err != nil || itemLengthField(source, savedFields) != tc.sent {
					t.Fatalf("new snapshot did not save the actual sent length: %v", err)
				}
			}
			for _, check := range []struct {
				guid string
				want int64
			}{{source.GUID, tc.original - tc.sent}, {own.GUID, tc.original}} {
				row, err := db.GetItemByGUID(ctx, check.guid)
				if err != nil || srv.itemLength(ctx, row) != check.want {
					t.Fatalf("backpack length changed unexpectedly: want %d, err=%v", check.want, err)
				}
			}
			assertMailClaimed(t, db, recipient, id)
			if count, _, err := srv.acceptMails(accept, []int64{id}); err != nil || count != 0 {
				t.Fatalf("repeated claim granted another line: count=%d err=%v", count, err)
			}
		})
	}
}
