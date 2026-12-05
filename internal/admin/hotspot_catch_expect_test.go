package admin

import (
	"math"
	"testing"

	baitfirst "rf4server/internal/ecology/baitfirst"
)

func TestHotspotExpectPaceTiers(t *testing.T) {
	tun := map[string]string{
		"bite_pace_enabled":   "1",
		"pace_good_min":       "6",
		"pace_good_max":       "60",
		"pace_mid_min":        "10",
		"pace_mid_max":        "60",
		"pace_bad_min":        "20",
		"pace_bad_max":        "60",
		"pace_prob_good":      "1",
		"pace_prob_mid":       "0.5",
		"pace_prob_bad":       "0.12",
		"pace_lure_prob_good": "1",
		"pace_lure_prob_mid":  "0.5",
		"pace_lure_prob_bad":  "0.12",
	}

	cases := []struct {
		tier     int
		lure     bool
		paceOn   bool
		wantWait float64
		wantProb float64
	}{
		{baitfirst.TierGood, false, true, 33, 1},
		{baitfirst.TierMid, false, true, 35, 0.5},
		{baitfirst.TierBad, false, true, 40, 0.12},
		{baitfirst.TierBad, true, true, 40, 0.12},
		{baitfirst.TierBad, false, false, 13, 1},
	}
	for _, tc := range cases {
		wait, prob := hotspotExpectPace(tc.tier, tc.lure, tc.paceOn, tun)
		if math.Abs(wait-tc.wantWait) > 1e-9 || math.Abs(prob-tc.wantProb) > 1e-9 {
			t.Errorf("tier=%d lure=%v paceOn=%v: got (%g,%g), want (%g,%g)",
				tc.tier, tc.lure, tc.paceOn, wait, prob, tc.wantWait, tc.wantProb)
		}
	}
}

func TestHotspotExpectPaceClampDefaults(t *testing.T) {
	// 缺 tunable 时与判鱼默认值一致：差饵概率 0.12，等待 20..60 均值 40。
	wait, prob := hotspotExpectPace(baitfirst.TierBad, false, true, map[string]string{})
	if math.Abs(wait-40) > 1e-9 || math.Abs(prob-0.12) > 1e-9 {
		t.Fatalf("defaults: got (%g,%g), want (40,0.12)", wait, prob)
	}
}

func TestHotspotExpectPaceLureWindow(t *testing.T) {
	off := map[string]string{
		"bite_delay_lure_max": "3",
		"pace_lure_min":       "10",
		"pace_lure_max":       "30",
	}
	if wait, prob := hotspotExpectPace(baitfirst.TierGood, true, false, off); math.Abs(wait-2.25) > 1e-9 || prob != 1 {
		t.Fatalf("pace-off lure=(%g,%g), want (2.25,1)", wait, prob)
	}
	on := map[string]string{
		"bite_delay_lure_max": "3",
		"pace_lure_min":       "1.5",
		"pace_lure_max":       "30",
		"pace_lure_prob_good": "1",
	}
	if wait, prob := hotspotExpectPace(baitfirst.TierGood, true, true, on); math.Abs(wait-2.25) > 1e-9 || prob != 1 {
		t.Fatalf("pace-on good lure=(%g,%g), want capped (2.25,1)", wait, prob)
	}
}
