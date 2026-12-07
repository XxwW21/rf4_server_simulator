package gateway

import (
	"math"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

const (
	presenceTestRod       = "11111111111111111111111111111111"
	presenceTestOtherRod  = "22222222222222222222222222222222"
	presenceTestFish      = "33333333333333333333333333333333"
	presenceTestOtherFish = "44444444444444444444444444444444"
)

func presenceFishTestBody(t *testing.T, value *proto.Value) []byte {
	t.Helper()
	body, err := proto.EncodeValue(value, wiregen.Table())
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func presenceFishTestRequest(t *testing.T, call uint32, main, sub, expect uint8, args ...*proto.Value) []byte {
	t.Helper()
	body := presenceFishTestBody(t, proto.Args524(args...))
	return proto.BuildRequestEnvelope(call, main, sub, append(body, expect))
}

func presenceFishTestPush(t *testing.T, fish *presenceFishState, rod, guid, species, model string, length float32) {
	t.Helper()
	value := wiregen.MustMakeObj("fgogccpglhb", map[int]*proto.Value{
		0: proto.Guid(guid), 1: proto.StrVal(species), 3: proto.F32(length), 22: proto.StrVal(model), 23: proto.Guid(guid),
	})
	fish.response(presenceFishTestRequest(t, 1, 14, 14, 1, proto.Guid(rod), value))
}

func presenceFishTestReport(t *testing.T, fish *presenceFishState, rod, guid string, status uint32) {
	t.Helper()
	value := wiregen.MustMakeObj("lhicjpmglbo", map[int]*proto.Value{0: proto.U32(status)})
	fish.request(presenceFishTestRequest(t, 2, 14, 12, 1, proto.Guid(rod), proto.Guid(guid), value))
}

func TestPlayerPresenceFishWirePushAndMetadata(t *testing.T) {
	var fish presenceFishState
	pose := func() presenceFightFish {
		return fish.entryForVisual(presenceTestRod, presenceTestFish).presenceFightFish
	}
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 6)
	if pose().GUID != "" {
		t.Fatal("client report introduced a fish")
	}
	presenceFishTestPush(t, &fish, presenceTestRod, presenceTestFish, "a.sleeper", "a_sleeper_2", 0.75)
	if pose().GUID != "" || fish.target(presenceTestRod) != nil {
		t.Fatal("unacknowledged push returned a current fish")
	}
	presenceFishTestReport(t, &fish, presenceTestOtherRod, presenceTestFish, 6)
	if pose().GUID != "" {
		t.Fatal("report from different rod acknowledged a fish")
	}
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 6)
	want := presenceFightFish{GUID: presenceTestFish, Model: "a_sleeper_2", Species: "a.sleeper", Length: 0.75}
	if got := pose(); got != want {
		t.Fatalf("current fish = %+v, want %+v", got, want)
	}
	presenceFishTestPush(t, &fish, presenceTestRod, presenceTestOtherFish, "c.roach", "c_roach_player_name", 0.5)
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestOtherFish, 6)
	if pose().GUID != presenceTestFish || fish.entryForVisual(presenceTestRod, presenceTestOtherFish).GUID != presenceTestOtherFish {
		t.Fatal("separate fish on the same rod could not be found by GUID")
	}
	if fish.target(presenceTestRod) == nil || fish.target(presenceTestOtherRod) != nil {
		t.Fatal("acknowledged fish did not activate sampling for their own rod")
	}
	if got := fish.entryForVisual(presenceTestRod, presenceTestOtherFish); got.GUID != presenceTestOtherFish || got.Model != "" {
		t.Fatalf("named fish = %+v", got)
	}
	fish.response(presenceFishTestRequest(t, 3, 14, 15, 1, proto.Guid(presenceTestRod), proto.Guid(presenceTestOtherFish)))
	if got := pose(); got != want {
		t.Fatalf("14/15 removed another fish or failed to remove the target: %+v", got)
	}
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 5)
	if pose().GUID != "" {
		t.Fatal("14/12 rejection retained fish")
	}
	presenceFishTestPush(t, &fish, presenceTestRod, presenceTestFish, "a.sleeper", "a_sleeper_2", float32(math.NaN()))
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 6)
	if pose().GUID != "" {
		t.Fatal("invalid length was accepted")
	}
	presenceFishTestPush(t, &fish, presenceTestRod, presenceTestFish, "a.sleeper", "a_sleeper_2", 0.75)
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 6)
	if got := pose(); got != want {
		t.Fatalf("valid repush did not restore fish: %+v", got)
	}
}

func TestPlayerPresenceGiftBagUsesAuthoritativeProp(t *testing.T) {
	owner := &clientSession{}
	push := func(guid, key string) {
		t.Helper()
		value := wiregen.MustMakeObj("fgogccpglhb", map[int]*proto.Value{
			0: proto.Guid(guid), 1: proto.StrVal("perch"), 3: proto.F32(.3), 23: proto.Guid(guid),
			24: wiregen.MustMakeObj("llfjgdbbgph", map[int]*proto.Value{0: proto.StrVal(key)}),
		})
		owner.presenceFish.response(presenceFishTestRequest(t, 1, 14, 14, 1, proto.Guid(presenceTestRod), value))
		presenceFishTestReport(t, &owner.presenceFish, presenceTestRod, guid, 6)
	}
	bind := func(guid, body string) *presenceFishing {
		t.Helper()
		peer := presencePeer{
			Animation: &presenceAnimation{Parameters: presenceAnimationParameters{Flags: 1}},
			Fishing:   &presenceFishing{fish: &presenceFishTransform{ID: guid, Body: body}},
		}
		peer.bindFishing(t.Context(), nil, owner, presenceTestRod, time.Now())
		return peer.Fishing
	}

	push(presenceTestFish, "gift_bag_1")
	got := bind(presenceTestFish, "gift_bag_1")
	if got == nil || got.Fish == nil || got.Fish.Prop != "gift_bag_1" {
		t.Fatalf("stock prop missing from presence: %+v", got)
	}
	if bind(presenceTestFish, "gift_bag_2") != nil {
		t.Fatal("sender substituted a different bag model")
	}
	push(presenceTestOtherFish, "gift_bag_999")
	if got := owner.presenceFish.entryForVisual(presenceTestRod, presenceTestOtherFish); got.Prop != "" {
		t.Fatalf("unknown prop was relayed: %+v", got)
	}
}

func TestPlayerPresenceFishSettlement(t *testing.T) {
	var fish presenceFishState
	rod := proto.Guid(presenceTestRod)
	for _, guid := range []string{presenceTestFish, presenceTestOtherFish} {
		presenceFishTestPush(t, &fish, presenceTestRod, guid, "a_salmon", "a_salmon_f2", 0.75)
		presenceFishTestReport(t, &fish, presenceTestRod, guid, 6)
	}
	keep := wiregen.MustMakeObj("ecknbkpeeji", map[int]*proto.Value{16: proto.Guid(presenceTestFish)})
	stats := wiregen.MustMakeObj("ndiejnnioni", map[int]*proto.Value{9: keep})
	landed := wiregen.MustMakeObj("caagocpofin", map[int]*proto.Value{0: proto.Args(proto.S("174"), stats)})
	end := presenceFishTestRequest(t, 1, 14, 4, 0, rod)
	fish.request(end)
	fish.response(proto.BuildResponseEnvelope(1, presenceFishTestBody(t, landed)))
	if got := fish.entryForVisual(presenceTestRod, presenceTestFish); got.GUID != presenceTestFish || fish.entryForVisual(presenceTestRod, presenceTestOtherFish).GUID != "" {
		t.Fatalf("settlement did not keep only the main fish: %+v", got)
	}
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 2)
	fish.request(presenceFishTestRequest(t, 2, 14, 5, 0, rod, proto.Guid(presenceTestFish)))
	fish.response(proto.BuildFailureEnvelope(2, "System.InvalidOperationException", "Keepnet full"))
	if got := fish.entryForVisual(presenceTestRod, presenceTestFish); got.GUID != presenceTestFish {
		t.Fatalf("late leave or failed keep dropped settled catch: %+v", got)
	}
	fish.request(presenceFishTestRequest(t, 3, 14, 6, 0, rod, proto.Guid(presenceTestFish), proto.Null()))
	release := wiregen.MustMakeObj("gnilpafigmn", nil)
	fish.response(proto.BuildResponseEnvelope(3, presenceFishTestBody(t, release)))
	if fish.target(presenceTestRod) != nil {
		t.Fatal("release retained settled catch")
	}
	// A new server push after the request must survive an older reply.
	fish.request(presenceFishTestRequest(t, 4, 14, 4, 0, rod))
	presenceFishTestPush(t, &fish, presenceTestRod, presenceTestOtherFish, "a_salmon", "a_salmon_f2", 0.75)
	presenceFishTestReport(t, &fish, presenceTestRod, presenceTestOtherFish, 6)
	empty := wiregen.MustMakeObj("caagocpofin", nil)
	fish.response(proto.BuildResponseEnvelope(4, presenceFishTestBody(t, empty)))
	if got := fish.entryForVisual(presenceTestRod, presenceTestOtherFish); got.GUID != presenceTestOtherFish {
		t.Fatalf("late response dropped a newer fish: %+v", got)
	}
	fish.request(presenceFishTestRequest(t, 6, 14, 4, 0, rod))
	fish.response(proto.BuildResponseEnvelope(6, presenceFishTestBody(t, landed)))
	if got := fish.entryForVisual(presenceTestRod, presenceTestOtherFish); got.GUID != presenceTestOtherFish {
		t.Fatalf("replayed result closed a different fish: %+v", got)
	}
	fish.request(presenceFishTestRequest(t, 5, 14, 4, 0, rod))
	fish.response(proto.BuildResponseEnvelope(5, presenceFishTestBody(t, empty)))
	if fish.target(presenceTestRod) != nil {
		t.Fatal("empty settlement retained fish")
	}
}

func TestPlayerPresenceFishGearAndMapTransitions(t *testing.T) {
	var fish presenceFishState
	rod := proto.Guid(presenceTestRod)
	newFish := func() {
		presenceFishTestPush(t, &fish, presenceTestRod, presenceTestFish, "c.roach", "", 0.75)
		presenceFishTestReport(t, &fish, presenceTestRod, presenceTestFish, 6)
	}
	newFish()
	unequipped := proto.Guid(presenceTestOtherRod)
	fish.request(presenceFishTestRequest(t, 1, 17, 9, 0, rod, unequipped))
	reelDamage := wiregen.MustMakeObj("ikmdmfoojfg", map[int]*proto.Value{0: proto.U32(0), 1: unequipped})
	fish.response(proto.BuildResponseEnvelope(1, presenceFishTestBody(t, reelDamage)))
	if fish.entryForVisual(presenceTestRod, presenceTestFish).GUID != presenceTestFish {
		t.Fatal("reel-only damage ended the fight")
	}
	fish.request(presenceFishTestRequest(t, 2, 17, 9, 0, rod, unequipped))
	lineBreak := wiregen.MustMakeObj("ikmdmfoojfg", map[int]*proto.Value{0: proto.U32(1), 1: unequipped})
	fish.response(proto.BuildResponseEnvelope(2, presenceFishTestBody(t, lineBreak)))
	if fish.target(presenceTestRod) != nil {
		t.Fatal("confirmed line break retained fish")
	}
	newFish()
	fish.request(presenceFishTestRequest(t, 3, 17, 10, 0, rod, proto.U32(1)))
	full := wiregen.MustMakeObj("dlbahppbdad", map[int]*proto.Value{0: proto.Args(proto.S("61"))})
	fish.response(proto.BuildResponseEnvelope(3, presenceFishTestBody(t, full)))
	if fish.entryForVisual(presenceTestRod, presenceTestFish).GUID != presenceTestFish {
		t.Fatal("cut rejection cleared fish despite returning the full snapshot")
	}
	fish.request(presenceFishTestRequest(t, 4, 17, 10, 0, rod, proto.U32(1)))
	delta := wiregen.MustMakeObj("dlbahppbdad", nil)
	fish.response(proto.BuildResponseEnvelope(4, presenceFishTestBody(t, delta)))
	if fish.target(presenceTestRod) != nil {
		t.Fatal("confirmed cut retained fish")
	}
	newFish()
	fish.request(presenceFishTestRequest(t, 7, 14, 2, 0, rod))
	fish.response(proto.BuildResponseEnvelope(7, presenceFishTestBody(t, full)))
	if fish.target(presenceTestRod) != nil {
		t.Fatal("accepted recast retained a fish from the previous cast")
	}
	newFish()
	fish.request(presenceFishTestRequest(t, 5, 1, 14, 0, proto.StrVal("maps")))
	fish.response(proto.BuildFailureEnvelope(5, "RF4.API.APIError", "1"))
	if fish.entryForVisual(presenceTestRod, presenceTestFish).GUID != presenceTestFish {
		t.Fatal("failed travel cleared fish")
	}
	fish.request(presenceFishTestRequest(t, 6, 1, 14, 0, proto.StrVal("maps")))
	travel := &proto.Value{Kind: proto.KindValList, Items: []*proto.Value{wiregen.MustMakeObj("dobfogbcggd", nil)}}
	fish.response(proto.BuildResponseEnvelope(6, presenceFishTestBody(t, travel)))
	if fish.target(presenceTestRod) != nil {
		t.Fatal("successful travel retained fish")
	}
}

func TestPlayerPresenceTracksOrdinaryFishAndBagThroughLanding(t *testing.T) {
	for _, tc := range []struct {
		name string
		prop string
	}{
		{name: "fish"},
		{name: "gift bag", prop: "gift_bag_1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := &clientSession{}
			owner.presenceRod.guid = presenceTestRod
			state := &owner.presenceFish
			rod, guid := proto.Guid(presenceTestRod), proto.Guid(presenceTestFish)
			fields := map[int]*proto.Value{0: guid, 1: proto.StrVal("perch"), 3: proto.F32(.3)}
			body := "perch_m"
			if tc.prop != "" {
				fields[24] = wiregen.MustMakeObj("llfjgdbbgph", map[int]*proto.Value{0: proto.StrVal(tc.prop)})
				body = tc.prop
			}
			value := wiregen.MustMakeObj("fgogccpglhb", fields)
			state.response(presenceFishTestRequest(t, 1, 14, 14, 1, rod, value))
			presenceFishTestReport(t, state, presenceTestRod, presenceTestFish, 6)
			presenceFishTestPush(t, state, presenceTestRod, presenceTestOtherFish, "perch", "", .25)
			presenceFishTestReport(t, state, presenceTestRod, presenceTestOtherFish, 6)
			if got := state.target(presenceTestRod); got == nil || got.ID != presenceTestFish || got.Landed {
				t.Fatalf("expected the main fish to be the current target, got %+v", got)
			}
			observer := presencePeer{FishingVisuals: true}
			bind := func(held string) presencePeer {
				t.Helper()
				peer := presencePeer{Fishing: &presenceFishing{
					presenceFishingLines: presenceFishingLines{Line: [][]float64{{0, 0, 0}, {0, 0, 1}}},
					fish:                 &presenceFishTransform{ID: presenceTestFish, Body: body, Scale: 1},
				}}
				peer.bindFishing(t.Context(), nil, owner, held, time.Now())
				return peer
			}
			peer := bind(presenceTestRod)
			if got := peer.visibleFishing(observer, owner, 1); got == nil || got.Fish == nil || !got.empty() {
				t.Fatalf("an acknowledged fish should be visible even without held animation or terminal parts: %+v", got)
			}
			if state.target("") != nil || bind("").Fishing != nil {
				t.Fatal("a fighting fish was published without its selected rod")
			}

			state.request(presenceFishTestRequest(t, 3, 14, 4, 0, rod))
			var card *proto.Value
			if tc.prop == "" {
				fish := wiregen.MustMakeObj("ecknbkpeeji", map[int]*proto.Value{16: guid})
				card = wiregen.MustMakeObj("ndiejnnioni", map[int]*proto.Value{9: fish})
			} else {
				bag := wiregen.MustMakeObj("cdmnfgijenb", map[int]*proto.Value{0: guid})
				card = wiregen.MustMakeObj("jelikepbdbp", map[int]*proto.Value{0: bag})
			}
			result := wiregen.MustMakeObj("caagocpofin", map[int]*proto.Value{0: proto.Args(proto.S("174"), card)})
			state.response(proto.BuildResponseEnvelope(3, presenceFishTestBody(t, result)))
			owner.presenceRod.guid = ""
			presenceFishTestReport(t, state, presenceTestRod, presenceTestFish, 2)
			if got := state.target(""); got == nil || got.ID != presenceTestFish || !got.Landed ||
				state.target(presenceTestOtherRod) != nil {
				t.Fatalf("expected only the landed target after the display rod was released, got %+v", got)
			}
			peer = bind("")
			if got := peer.visibleFishing(observer, owner, 1); got == nil || got.Fish == nil || got.Fish.Prop != tc.prop {
				t.Fatalf("landed model disappeared before confirmation: %+v", got)
			}
			if got := peer.visibleFishing(observer, owner, 61*61); got != nil {
				t.Fatal("landed model was visible outside the fishing range")
			}

			state.request(presenceFishTestRequest(t, 4, 14, 5, 0, rod, guid))
			state.response(proto.BuildFailureEnvelope(4, "System.InvalidOperationException", "confirmation failed"))
			if peer.visibleFishing(observer, owner, 1) == nil {
				t.Fatal("failed confirmation cleared the model")
			}
			state.request(presenceFishTestRequest(t, 5, 14, 5, 0, rod, guid))
			done := presenceFishTestBody(t, wiregen.MustMakeObj("dlbahppbdad", nil))
			state.response(proto.BuildResponseEnvelope(5, done))
			if state.target("") != nil || peer.visibleFishing(observer, owner, 1) != nil {
				t.Fatal("successful confirmation left a stale model in the observer snapshot")
			}
		})
	}
}
