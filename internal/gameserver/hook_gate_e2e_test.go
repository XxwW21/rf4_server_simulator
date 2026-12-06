package gameserver

import (
	"testing"

	"rf4server/internal/logging"
)

// 抬竿端的钩型保持率惩罚必须与发鱼端的钩型筛选同源，这条约束此前只有中间量
// 断言（HookHoldP），闸门写错位置或只放开一半测试依旧全绿。这里整条走 14/11，
// 覆盖三个独立结论：
//
//  1. 嘬饵率与钩型几何无关，是一个固定基线。用例统一把 hook_nibble_rate 置 0，
//     于是"小钩 + 995g 超容量鱼"这种旧实现必判嘬饵的组合现在必须真的挂上鱼。
//  2. 保持率只在发鱼端真的做过钩型筛选时按超载下降；未筛选时归 1。
//  3. 嘬饵率调到 1 时仍必须真的判嘬饵，证明开关没有被改成空操作。
func TestStrikeHookGateEndToEnd(t *testing.T) {
	cases := []struct {
		name         string
		spawnMatched bool
		gradeRatio   bool
		strength     string
		nibbleRate   string
		wantHooked   bool
		wantBiteQ    string
	}{
		{name: "档位比例开启_未筛选_不惩罚", spawnMatched: false, gradeRatio: true,
			nibbleRate: "0", wantHooked: true, wantBiteQ: "solid"},
		{name: "保底奖杯跳过筛选_不惩罚", spawnMatched: false, gradeRatio: false, strength: "2",
			nibbleRate: "0", wantHooked: true, wantBiteQ: "solid"},
		{name: "软匹配生效_只压保持率_抬竿仍中鱼", spawnMatched: true, gradeRatio: false, strength: "2",
			nibbleRate: "0", wantHooked: true, wantBiteQ: "solid"},
		{name: "嘬饵率置满_必须判嘬饵", spawnMatched: false, gradeRatio: true,
			nibbleRate: "1", wantHooked: false, wantBiteQ: "nibble"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newDetachTestServer(t)
			setWeatherTestTunable(t, srv, tunableHookNibbleEnabled, "1")
			setWeatherTestTunable(t, srv, tunableHookNibbleRate, tc.nibbleRate)
			if tc.strength != "" {
				setWeatherTestTunable(t, srv, tunableHookSpawnMatchStrength, tc.strength)
			}
			grade := "0"
			if tc.gradeRatio {
				grade = "1"
			}
			setWeatherTestTunable(t, srv, "grade_ratio_enabled", grade)

			spec := gearPhysicsSpec{HookPresent: true, HookSize: 6, HookLengthMM: 3.3}
			fish := &RolledFish{FishGUID: newFishGUID(), Species: "c.carp", Grade: 2, WeightG: 995,
				HookSpawnMatched: tc.spawnMatched}
			// 把两次掷骰（嘬饵、保持率）都钉在 0.5：高于 0 的嘬饵率必判 nibble，
			// 低于 0.75 的保持率下限必过。否则软匹配用例会按 25% 的概率随机变红。
			srv.randFloat = fixedRolls(.5)
			srv.applyHookBiteQuality(fish, spec)

			sess := newProbeSess(srv)
			srv.sessions[sess.ID] = sess
			st := srv.stateFor(sess.Userid)
			st.mu.Lock()
			st.GearGuid = "rod-hook-gate"
			st.Loc = "lvl_004_05"
			st.Bait = "dough_garlic"
			st.CastActive = true
			st.InWater = true
			st.Pending = fish
			st.PushSent = true
			st.Hooked = false
			st.Resolved = false
			st.RigType = 1
			st.mu.Unlock()
			t.Cleanup(func() {
				st.mu.Lock()
				if st.biteTimer != nil {
					st.biteTimer.Stop()
				}
				st.mu.Unlock()
			})

			if _, ok := hFishingHooked(&Ctx{Sess: sess, Main: 14, Sub: 11, Log: logging.Discard()}); !ok {
				t.Fatal("14/11 未处理")
			}
			st.mu.Lock()
			defer st.mu.Unlock()
			if st.Hooked != tc.wantHooked {
				t.Fatalf("Hooked=%v，期望 %v（鱼 %s，BiteQuality=%q HookHoldP=%.3f）",
					st.Hooked, tc.wantHooked, fish.FishGUID, fish.BiteQuality, fish.HookHoldP)
			}
			if fish.BiteQuality != tc.wantBiteQ {
				t.Fatalf("BiteQuality=%q，期望 %q（HookHoldP=%.3f）",
					fish.BiteQuality, tc.wantBiteQ, fish.HookHoldP)
			}
			if tc.wantHooked && st.Hooked && fish.HookHoldP == 0 {
				t.Fatal("挂上的鱼必须带有效保持率")
			}
		})
	}
}
