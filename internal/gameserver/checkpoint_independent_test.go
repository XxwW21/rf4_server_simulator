package gameserver

import (
	"testing"
	"time"
)

// 三档空轮检查点：好/中/差各自按自身上限独立周期重抽，互不干涉。
// 好档每 18s 抽一次自己的档，中/差档各按自身上限独立到期。
func TestCheckpointTiersRerollIndependently(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	setWeatherTestTunable(t, srv, "pace_good_max", "18")
	setWeatherTestTunable(t, srv, "pace_mid_max", "60")
	setWeatherTestTunable(t, srv, "pace_bad_max", "60")
	sess := newProbeSess(srv)
	st := srv.stateFor(sess.Userid)
	t.Cleanup(func() {
		st.mu.Lock()
		if st.biteTimer != nil {
			st.biteTimer.Stop()
		}
		st.mu.Unlock()
	})

	base := time.Now()
	st.mu.Lock()
	st.GearGuid = "rod-checkpoint"
	st.RigType = 0
	st.castGeneration = 7
	st.BaitFirstGeneration = 7
	st.BaitFirstEmpty = true
	srv.armBaitFirstCheckpointLocked(sess, st, base, 1, true)
	st.mu.Unlock()

	check := func(step string, wantStage int, wantOffset time.Duration) {
		t.Helper()
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.BaitFirstRerollStage != wantStage {
			t.Fatalf("%s: 档=%d 期望 %d", step, st.BaitFirstRerollStage, wantStage)
		}
		got := st.BiteAt.Sub(base)
		if got < wantOffset-100*time.Millisecond || got > wantOffset+600*time.Millisecond {
			t.Fatalf("%s: 到期偏移=%v 期望约 %v", step, got, wantOffset)
		}
	}
	advance := func(step string, at time.Duration) {
		t.Helper()
		st.mu.Lock()
		srv.advanceBaitFirstCheckpointLocked(sess, st, base.Add(at))
		st.mu.Unlock()
	}

	check("首次到期", 1, 18*time.Second)
	advance("好档第1次空", 18*time.Second)
	check("好档第2次到期", 1, 36*time.Second)
	advance("好档第2次空", 36*time.Second)
	check("好档第3次到期", 1, 54*time.Second)
	advance("好档第3次空", 54*time.Second)
	check("中档首次到期", 2, 60*time.Second)
	advance("中档首次空", 60*time.Second)
	check("差档首次到期", 3, 60*time.Second+500*time.Millisecond)
	advance("差档首次空", 60*time.Second+500*time.Millisecond)
	check("好档第4次到期", 1, 72*time.Second)
}
