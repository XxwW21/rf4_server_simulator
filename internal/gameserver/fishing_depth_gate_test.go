package gameserver

import (
	"math"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestBaitMinimumDepthByRig(t *testing.T) {
	srv := &Server{}
	cases := []struct {
		name string
		rig  int64
		want int64
	}{
		{"浮钓", 1, floatBaitMinDepthCM},
		{"底钓", 12, bottomBaitMinDepthCM},
		{"海钓", 50, marineBaitMinDepthCM},
		{"海钓底钓", 55, marineBaitMinDepthCM},
		{"淡水路亚", 5, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := srv.minBaitDepthCMForRig(tc.rig); got != tc.want {
				t.Fatalf("rig=%d min depth=%d, want %d", tc.rig, got, tc.want)
			}
		})
	}
}

func TestBaitMinimumDepthAdminOverrides(t *testing.T) {
	srv := &Server{
		tunCache: map[string]float64{
			floatBaitMinDepthKey:  55,
			bottomBaitMinDepthKey: 150,
			marineBaitMinDepthKey: 2500,
		},
		tunAt: time.Now(),
	}
	cases := []struct {
		rig  int64
		want int64
	}{
		{1, 55},
		{12, 150},
		{50, 2500},
	}
	for _, tc := range cases {
		if got := srv.minBaitDepthCMForRig(tc.rig); got != tc.want {
			t.Fatalf("rig=%d min depth=%d, want %d", tc.rig, got, tc.want)
		}
	}
}

func TestBaitDepthForBite(t *testing.T) {
	srv := &Server{}
	now := time.Now()

	floatState := &FishState{RigType: 1, DepthCM: 100, FallTs: now.Add(-2 * time.Second)}
	if got := srv.baitDepthForBiteCMLocked(floatState, now); got != 50 {
		t.Fatalf("float depth=%d, want 50cm", got)
	}

	bottomState := &FishState{RigType: 12, DepthCM: 100, FallTs: now.Add(-4 * time.Second)}
	if got := srv.baitDepthForBiteCMLocked(bottomState, now); got != 100 {
		t.Fatalf("bottom depth=%d, want 100cm", got)
	}

	marineState := &FishState{RigType: 50, DepthCM: 2000, FallTs: now.Add(-30 * time.Second)}
	if got := srv.baitDepthForBiteCMLocked(marineState, now); got != 1000 {
		t.Fatalf("marine depth=%d, want 1000cm at half descent", got)
	}
	marineState.FallTs = now.Add(-60 * time.Second)
	if got := srv.baitDepthForBiteCMLocked(marineState, now); got != 2000 {
		t.Fatalf("marine depth=%d, want 2000cm at full descent", got)
	}
}

func TestBaitDepthGateUsesObservedClientDepth(t *testing.T) {
	srv := &Server{}
	now := time.Now()

	for _, tc := range []struct {
		name  string
		rig   int64
		limit int64
	}{
		{"浮钓", 1, floatBaitMinDepthCM},
		{"底钓", 12, bottomBaitMinDepthCM},
		{"海钓", 50, marineBaitMinDepthCM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &FishState{
				RigType:       tc.rig,
				BaitDepthM:    float64(tc.limit)/100 - 0.001,
				BaitDepthSeen: true,
			}
			if srv.baitDepthGateReachedLocked(st, now, tc.limit) {
				t.Fatalf("observed bait %.2fm should not pass %.2fm", st.BaitDepthM, float64(tc.limit)/100)
			}
			st.BaitDepthM = float64(tc.limit) / 100
			if !srv.baitDepthGateReachedLocked(st, now, tc.limit) {
				t.Fatalf("observed bait %.2fm should pass %.2fm", st.BaitDepthM, float64(tc.limit)/100)
			}
		})
	}
}

func TestBaitDepthGateMarineUnknownDepthFailsOpen(t *testing.T) {
	srv := &Server{}
	now := time.Now()
	st := &FishState{RigType: 50, CastActive: true, InWater: true, DepthCM: 3000}

	if !srv.baitDepthGateReachedLocked(st, now, marineBaitMinDepthCM) {
		t.Fatal("unknown marine depth must not add a synthetic 20m waiting period")
	}
}

func TestBaitDepthGateFloatFallsBackToSetDepth(t *testing.T) {
	srv := &Server{}
	fall := time.Now()
	st := &FishState{RigType: 1, DepthCM: 18, FallTs: fall}
	if srv.baitDepthGateReachedLocked(st, fall.Add(10*time.Second), floatBaitMinDepthCM) {
		t.Fatal("without a report, a float set to 18cm cannot pass the 40cm gate")
	}
	st.DepthCM = 40
	if srv.baitDepthGateReachedLocked(st, fall.Add(time.Second), floatBaitMinDepthCM) {
		t.Fatal("a float cannot pass the gate before its descent reaches 40cm")
	}
	if !srv.baitDepthGateReachedLocked(st, fall.Add(2*time.Second), floatBaitMinDepthCM) {
		t.Fatal("a float should pass once it reaches exactly 40cm")
	}
}

func TestBaitDepthGateBottomFallsBackToDescent(t *testing.T) {
	srv := &Server{}
	fall := time.Now()
	st := &FishState{RigType: 12, DepthCM: 300, FallTs: fall}
	if srv.baitDepthGateReachedLocked(st, fall.Add(2*time.Second), bottomBaitMinDepthCM) {
		t.Fatal("without a report, a bottom rig cannot pass the 1m gate after two seconds")
	}
	if !srv.baitDepthGateReachedLocked(st, fall.Add(4*time.Second), bottomBaitMinDepthCM) {
		t.Fatal("a bottom rig should pass its descent gate at exactly 1m")
	}
}

func TestBaitDepthGateFloatStillTracksDescent(t *testing.T) {
	srv := &Server{}
	now := time.Now()
	st := &FishState{
		RigType: 1,
		DepthCM: 300,
		FallTs:  now.Add(-time.Second),
	}
	if srv.baitDepthGateReachedLocked(st, now, floatBaitMinDepthCM) {
		t.Fatal("float rig should not pass 40cm after only one second of descent")
	}
	st.FallTs = now.Add(-2 * time.Second)
	if !srv.baitDepthGateReachedLocked(st, now, floatBaitMinDepthCM) {
		t.Fatal("float rig should pass 40cm after two seconds of descent")
	}
}

func TestFishingStepRecordsClientBaitDepth(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	t.Cleanup(func() { stopFishingRecoveryTimers(srv) })
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	st.mu.Lock()
	st.CastActive = true
	st.Resolved = true
	st.mu.Unlock()

	fields := make([]proto.Field, 11)
	for i := range fields {
		fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
	}
	// A distant cast can report more than 20m in f9 while f1 is still shallow.
	fields[9].Num = ptrU64(uint64(proto.F32Bits(24.25)))
	for _, sample := range []struct {
		height  float32
		inWater bool
		seen    bool
		depth   float64
	}{
		{-20.25, false, false, 0},
		{-8.25, true, true, 8.25},
		{-20.25, true, true, 20.25},
		{float32(math.NaN()), true, true, 20.25},
		{2, true, true, 0},
	} {
		st.mu.Lock()
		st.InWater = sample.inWater
		st.mu.Unlock()
		fields[1].Num = ptrU64(uint64(math.Float32bits(sample.height)))
		tree := proto.Args524(proto.Obj("lobemkloehp", 0, fields...))
		if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7, Tree: tree, DecodeOK: true, Log: logging.Discard()}); !ok {
			t.Fatal("14/7 未处理")
		}
		st.mu.Lock()
		gotSeen, gotDepth := st.BaitDepthSeen, st.BaitDepthM
		st.mu.Unlock()
		if gotSeen != sample.seen || gotDepth != sample.depth {
			t.Fatalf("f1=%v inWater=%v: depth seen=%v depth=%.2fm, want %v and %.2fm",
				sample.height, sample.inWater, gotSeen, gotDepth, sample.seen, sample.depth)
		}
	}
}
