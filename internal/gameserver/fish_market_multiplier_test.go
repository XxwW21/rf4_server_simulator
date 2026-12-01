package gameserver

import (
	"math"
	"testing"
	"time"

	"rf4server/internal/store"
)

func TestFishSellPriceMultiplier(t *testing.T) {
	srv, _ := newProgressSrv(t)
	now := float64(time.Now().Unix())
	entry := &store.KeepnetEntry{Species: "perch", Cat: 2, WeightG: 782, TS: now}
	const mapKey = "level_001_lake"
	base := marketPriceCentsForMap(entry, now, mapKey)

	setWeatherTestTunable(t, srv, fishSellPriceMultiplierKey, "1")
	if got := srv.fishMarketQuoteCents(entry, now, mapKey); got != base {
		t.Fatalf("1x price=%d, want base=%d", got, base)
	}

	setWeatherTestTunable(t, srv, fishSellPriceMultiplierKey, "2")
	wantDouble := int64(math.Max(1, math.Round(float64(base)*2)))
	if got := srv.fishMarketQuoteCents(entry, now, mapKey); got != wantDouble {
		t.Fatalf("2x price=%d, want %d", got, wantDouble)
	}

	setWeatherTestTunable(t, srv, fishSellPriceMultiplierKey, "0.5")
	wantHalf := int64(math.Max(1, math.Round(float64(base)*0.5)))
	if got := srv.fishMarketQuoteCents(entry, now, mapKey); got != wantHalf {
		t.Fatalf("0.5x price=%d, want %d", got, wantHalf)
	}
}
