package gameserver

import (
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
				DepthCM:       3000, // 目标钓深不能代替当前饵深。
				BaitDepthM:    float64(tc.limit-1) / 100,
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

func TestBaitDepthGateFloatCannotExceedSetDepth(t *testing.T) {
	srv := &Server{}
	fall := time.Now()
	st := &FishState{RigType: 1, DepthCM: 18, FallTs: fall, BaitDepthM: 4.391288, BaitDepthSeen: true}
	if srv.baitDepthGateReachedLocked(st, fall.Add(10*time.Second), floatBaitMinDepthCM) {
		t.Fatal("a float set to 18cm cannot pass the 40cm gate despite the 4.39m report")
	}
	st.DepthCM = 40
	if srv.baitDepthGateReachedLocked(st, fall.Add(time.Second), floatBaitMinDepthCM) {
		t.Fatal("a float cannot pass the gate before its descent reaches 40cm")
	}
	if !srv.baitDepthGateReachedLocked(st, fall.Add(2*time.Second), floatBaitMinDepthCM) {
		t.Fatal("a float should pass once it reaches exactly 40cm")
	}
}

func TestBaitDepthGateBottomCannotSkipDescent(t *testing.T) {
	srv := &Server{}
	fall := time.Now()
	st := &FishState{RigType: 12, DepthCM: 300, FallTs: fall, BaitDepthM: 3.6488, BaitDepthSeen: true}
	if srv.baitDepthGateReachedLocked(st, fall.Add(2*time.Second), bottomBaitMinDepthCM) {
		t.Fatal("a 3.65m report must not pass the 1m gate after two seconds of descent")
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
	st.CastActive, st.InWater = true, true
	st.Resolved = true
	st.mu.Unlock()

	fields := make([]proto.Field, 11)
	for i := range fields {
		fields[i] = proto.Field{Op: "U32", Num: ptrU64(0)}
	}
	fields[5] = proto.Field{Op: "U32", Num: ptrU64(0x80000)}
	fields[9] = proto.Field{Op: "U32", Num: ptrU64(uint64(proto.F32Bits(20.25)))}
	tree := proto.Args524(proto.Obj("lobemkloehp", 0, fields...))
	if _, ok := hFishingStep(&Ctx{Sess: sess, Main: 14, Sub: 7, Tree: tree, DecodeOK: true, Log: logging.Discard()}); !ok {
		t.Fatal("14/7 未处理")
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.BaitDepthSeen || st.BaitDepthM != 20.25 {
		t.Fatalf("bait depth seen=%v depth=%.2fm, want 20.25m", st.BaitDepthSeen, st.BaitDepthM)
	}
}
