package gameserver

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/ulikunitz/xz/lzma"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func TestGiftPondClientOffer(t *testing.T) {
	const price = 425
	decode := func(blob []byte) []byte {
		t.Helper()
		r, err := lzma.NewReader(bytes.NewReader(blob))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, tour := range []struct {
		realSeconds int64
		gameMinutes uint32
	}{{store.GiftPondDurationSeconds, 720}, {300, 120}} {
		config, err := getGiftPondWire(price, tour.realSeconds)
		if err != nil {
			t.Fatal(err)
		}
		product := appendGiftPondString(append(binary.LittleEndian.AppendUint32([]byte{1}, 12055), 5), store.GiftPondLevel)
		product = binary.LittleEndian.AppendUint32(product, tour.gameMinutes)
		if data := decode(config.products); binary.LittleEndian.Uint16(data[5:7]) != 16445 || !bytes.Contains(data, product) {
			t.Fatalf("tour product missing for duration %d", tour.realSeconds)
		}
		data := decode(config.maps)
		key := appendGiftPondString(binary.LittleEndian.AppendUint32([]byte{1}, 1505), store.GiftPondLevel)
		key = binary.LittleEndian.AppendUint32(key, tour.gameMinutes)
		key = binary.LittleEndian.AppendUint64(key, 0)
		key = binary.LittleEndian.AppendUint64(key, price)
		if bytes.Count(data, key) != 1 {
			t.Fatalf("expected one gold-only, %d-second offer", tour.realSeconds)
		}
	}
}

func TestGiftPondIndependentTrips(t *testing.T) {
	db := openStaticTestDB(t)
	s := newLocationTestServer(t, db)
	const first int64 = 7401
	const second int64 = 7402
	const price = 125
	now := time.Now().Unix()
	if err := db.TunableSet(t.Context(), store.GiftPondGoldTunable, "125", "gift pond test"); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(t.Context(), store.GiftPondMinutesTunable, "5", "gift pond test"); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(t.Context(), FishingLuckyBagsTunable, luckyBagTestConfig, "gift pond test"); err != nil {
		t.Fatal(err)
	}
	goToPond := proto.Args524(proto.StrVal(store.GiftPondLevel))
	rods := make(map[int64]string)
	for _, uid := range []int64{first, second} {
		if _, err := db.EnsureProfile(t.Context(), uid); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`UPDATE profile SET gold=1000 WHERE uid=?`, uid); err != nil {
			t.Fatal(err)
		}
		if body, _ := hTravel(tripReviewCtx(s, uid, goToPond)); body != nil {
			t.Fatal("unpaid entry succeeded")
		}
		buy := func(gold bool, amount uint64) bool {
			ctx := tripReviewCtx(s, uid, tripArgs(store.GiftPondLevel, gold, amount))
			ctx.Main, ctx.Sub = 3, 38
			body, handled := hPlaceTripTx(ctx)
			return handled && body != nil
		}
		if buy(false, price) || buy(true, price-1) || !buy(true, price) || !buy(true, price) || buy(false, price) {
			t.Fatal("gold-only offer or duplicate purchase failed")
		}
		started, deadline, err := store.GiftPondTicketWindow(t.Context(), db.SQL, uid)
		if err != nil || deadline-started != 300 {
			t.Fatalf("expected five-minute ticket, started=%d deadline=%d error=%v", started, deadline, err)
		}
		if body, _ := hTravel(tripReviewCtx(s, uid, goToPond)); body == nil {
			t.Fatal("active ticket did not admit to the pond")
		}
		var gold, charges int64
		if err := db.SQL.QueryRow(`SELECT gold,(SELECT COUNT(*) FROM txn WHERE txn.uid=profile.uid AND note='gift_pond_trip') FROM profile WHERE uid=?`, uid).Scan(&gold, &charges); err != nil || gold != 1000-price || charges != 1 {
			t.Fatalf("gold=%d charges=%d error=%v", gold, charges, err)
		}
		rod, err := s.CreateItem(t.Context(), uid, "tele_10012_tl16", "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		rods[uid] = rod.GUID
	}
	if _, err := db.SQL.Exec(`UPDATE trip_state SET last_consume_ts=? WHERE uid=? AND place=?`,
		now-301, first, store.GiftPondLevel); err != nil {
		t.Fatal(err)
	}
	if !tripReviewCtx(s, first, nil).Sess.consumeTripTimes(time.Now()) {
		t.Fatal("first ticket did not expire")
	}
	if body, _ := hTravel(tripReviewCtx(s, first, goToPond)); body != nil {
		t.Fatal("expired ticket readmitted")
	}
	if body, _ := hTravel(tripReviewCtx(s, first, proto.Args524(proto.StrVal(spawnLevelKey)))); body == nil || s.currentLevel(first) != spawnLevelKey {
		t.Fatal("first account did not restore to map one")
	}
	if s.currentLevel(second) != store.GiftPondLevel || s.rollGiftPondBag(second, rods[second], 1, time.Now().Unix()) == nil {
		t.Fatal("second account could no longer fish in the pond")
	}
}
