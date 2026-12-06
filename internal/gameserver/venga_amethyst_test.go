package gameserver

import (
	"bytes"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/ulikunitz/xz/lzma"
	"rf4server/internal/proto"
)

func TestVengaAmethystCatalog(t *testing.T) {
	const sku = "spin_5372_amethyst"
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	for _, tc := range []struct {
		item   string
		id     int64
		spool  int64
		drag   float64
		locked float64
		gear   float64
	}{
		{sku, 16441, 24, 100, 300, 4.6},
		{"spin_5372", 13754, 7, 31.7, 99, 5.1},
	} {
		row := mustCreateReel(t, srv, tc.item)
		def, err := db.GetItemDefByItemID(ctx, tc.item)
		if err != nil || def == nil || row.NumericID != tc.id {
			t.Fatalf("%s: cannot resolve reel identity: %v", tc.item, err)
		}
		_, size, _ := srv.castReelSpoolStats(ctx, row, "")
		perf, err := srv.syncReelPerformance(ctx, row)
		if err != nil {
			t.Fatal(err)
		}
		if size != tc.spool || math.Abs(perf.BaseDragKg-tc.drag) > 0.001 || perf.LockedDragKg != tc.locked || math.Abs(reelGearRatio(def)-tc.gear) > 0.001 {
			t.Fatalf("%s: spool=%d drag=%v lock=%v ratio=%v", tc.item, size, perf.BaseDragKg, perf.LockedDragKg, reelGearRatio(def))
		}
	}
	for _, shop := range []string{"fishing_store_01", "belugastore_006"} {
		item, err := db.ShopItemGet(ctx, shop, sku)
		if !errors.Is(err, sql.ErrNoRows) || item != nil {
			t.Fatalf("%s includes the reward reel: %v %v", shop, item, err)
		}
	}
	versions, err := configVersions()
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []int{1, 2} {
		blob, err := configBlob(typ)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha1.Sum(blob)
		if hex.EncodeToString(digest[:]) != string(versions[typ-1]) {
			t.Fatalf("config %d SHA1 does not match the client handshake", typ)
		}
		r, err := lzma.NewReader(bytes.NewReader(blob))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		cfg, end, err := proto.DecodeValue(data, 0, srv.Table())
		if err != nil || end != len(data) {
			t.Fatalf("config %d cannot be decoded in full: %v at %d/%d", typ, err, end, len(data))
		}
		want := []string{sku, "BLG_Spool_VengaAM30000", "blg_fb_venga_am100", "RGM_BLG_Venga_AM460"}
		for i, item := range want {
			var record *proto.Value
			if typ == 2 {
				record = cfg.Items[12617+i]
				if record.TypeID != 500 || record.Fields[0].StrOr() != item || record.Fields[3].U64() != 0 {
					t.Fatalf("incorrect non-sale catalog entry %s", item)
				}
				continue
			}
			id := 16441 + i
			record = cfg.Items[id]
			idField := [...]int{24, 6, 2, 3}[i]
			if record.Fields[idField+1].StrOr() != item || record.Fields[idField].U64() != uint64(id) {
				t.Fatalf("incorrect equipment entry %s (%d)", item, id)
			}
		}
	}
}
