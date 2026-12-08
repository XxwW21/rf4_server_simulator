package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func TestPlayerPresenceAuthenticatedLifecycle(t *testing.T) {
	db := openGateTestDB(t)
	login, _ := newLoginGateTestServerWithNative(t, db, true, true)
	realtime := &RealtimeServer{cfg: config.Gateway{PlayerPresence: true}, owners: make(map[string]uint64)}
	login.SetPresenceRealtime(realtime, nil)
	var objects []presenceObject
	var aboard, activeFight bool
	var fishTarget *presenceFishTarget
	var lastSnapshot string
	call := func(method, scheme, secret, body string, want int, level ...string) (int64, []presencePeer) {
		t.Helper()
		request := httptest.NewRequest(method, scheme+"://api.rf4game.ru"+playerPresencePath, strings.NewReader(body))
		request.Header.Set(store.GameStoreSessionHeader, secret)
		if len(level) != 0 {
			request.Header.Set(playerPresenceLevelHeader, level[0])
		}
		if len(level) > 1 {
			request.Header.Set(playerPresenceWorldHeader, level[1])
		}
		response := httptest.NewRecorder()
		login.handler.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("presence returned %d, want %d: %s", response.Code, want, response.Body.String())
		}
		if want != http.StatusOK {
			return 0, nil
		}
		lastSnapshot = response.Body.String()
		var result struct {
			SelfUID               int64            `json:"selfUid"`
			Peers                 []presencePeer   `json:"peers"`
			FishingAnimation      bool             `json:"fishingAnimation"`
			FishingVisuals        bool             `json:"fishingVisuals"`
			ToolDisplay           bool             `json:"toolDisplay"`
			HandGearDisplay       bool             `json:"handGearDisplay"`
			GroundbaitBallDisplay bool             `json:"groundbaitBallDisplay"`
			RentalGaff            bool             `json:"rentalGaff"`
			TackleDisplay         bool             `json:"tackleDisplay"`
			GearDetails           bool             `json:"gearDetails"`
			GroundRestDisplay     bool             `json:"groundRestDisplay"`
			RackHeightDisplay     bool             `json:"rackHeightDisplay"`
			PlacedReelDisplay     bool             `json:"placedReelDisplay"`
			PlacedLineDisplay     bool             `json:"placedLineDisplay"`
			BottomLeaderDisplay   bool             `json:"bottomLeaderDisplay"`
			DetailedFishingLines  bool             `json:"detailedFishingLines"`
			TerminalDisplay       bool             `json:"terminalDisplay"`
			LureBranchesDisplay   bool             `json:"lureBranchesDisplay"`
			LureBranchSlots       []string         `json:"lureBranchSlots"`
			VehicleDisplay        bool             `json:"vehicleDisplay"`
			ActiveFight           bool             `json:"activeFight"`
			NativeAnimation       bool             `json:"nativeAnimation"`
			SceneObjects          bool             `json:"sceneObjects"`
			Aboard                bool             `json:"aboard"`
			Objects               []presenceObject `json:"objects"`

			FishTarget *presenceFishTarget `json:"fishTarget"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Peers == nil || result.Objects == nil || !result.FishingAnimation || !result.NativeAnimation || !result.SceneObjects || !result.FishingVisuals || !result.ToolDisplay || !result.HandGearDisplay || !result.GroundbaitBallDisplay || !result.RentalGaff || !result.TackleDisplay || !result.GearDetails || !result.GroundRestDisplay || !result.RackHeightDisplay || !result.PlacedReelDisplay || !result.PlacedLineDisplay || !result.BottomLeaderDisplay || !result.DetailedFishingLines || !result.TerminalDisplay || !result.LureBranchesDisplay || !result.VehicleDisplay {
			t.Fatalf("invalid presence reply: %s (%v)", response.Body.String(), err)
		}
		if !slices.Equal(result.LureBranchSlots, []string{"rootRing", "spinnerBlade", "swivelSpoon",
			"spoonPointBlade", "swivelConnector", "hookRing1", "hookRing2", "hookRing3"}) {
			t.Fatalf("unexpected lure branch advertisement: %v", result.LureBranchSlots)
		}
		objects, aboard, activeFight = result.Objects, result.Aboard, result.ActiveFight
		fishTarget = result.FishTarget
		return result.SelfUID, result.Peers
	}
	pose := func(scene string, x int, yaw int) string {
		return fmt.Sprintf(`{"scene":%q,"x":%d,"y":2,"z":3,"yaw":%d}`, scene, x, yaw)
	}
	post := func(secret string, x int, want int) (int64, []presencePeer) {
		return call(http.MethodPost, "https", secret, pose(playerPresenceScene, x, -45), want)
	}
	valid := pose(playerPresenceScene, 0, 0)
	call(http.MethodPost, "https", "", valid, http.StatusNotFound)
	login.cfg.PlayerPresence = true
	login.SetPresenceRealtime(realtime, nil)
	now := time.Now()
	login.playerPresence.now = func() time.Time { return now }

	addSocket := func(sid uint64, uid int64, token string) *clientSession {
		session := &clientSession{id: sid, userid: uid, token: token}
		realtime.sids.Store(sid, session)
		realtime.claimOwnership(token, sid)
		return session
	}
	setLocation := func(uid int64, level, scene string) {
		t.Helper()
		if err := db.SetPlayerLocation(t.Context(), uid, level, scene, 0); err != nil {
			t.Fatal(err)
		}
	}
	addPlayer := func(sid uint64, name, secret, token string, shortToken bool) (int64, *clientSession) {
		t.Helper()
		account, err := db.CreateAccountWithGameCredential(t.Context(), name, "unused", "unused")
		if err != nil {
			t.Fatal(err)
		}
		setLocation(account.Userid, playerPresenceLevel, playerPresenceScene)
		if _, err := db.SQL.ExecContext(t.Context(), "UPDATE profile SET name=? WHERE uid=?", name, account.Userid); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveGameStoreSession(t.Context(), secret, token, token+"-short", account.Userid, now.Unix()); err != nil {
			t.Fatal(err)
		}
		if shortToken {
			token += "-short"
		}
		return account.Userid, addSocket(sid, account.Userid, token)
	}
	firstSecret, secondSecret := strings.Repeat("a", 64), strings.Repeat("b", 64)
	firstUID, first := addPlayer(10, "first", firstSecret, "first-token", true)
	secondUID, second := addPlayer(11, "second", secondSecret, "second-token", false)
	call(http.MethodGet, "https", firstSecret, valid, http.StatusMethodNotAllowed)
	call(http.MethodPost, "http", firstSecret, valid, http.StatusUnauthorized)
	post(strings.Repeat("c", 64), 0, http.StatusUnauthorized)
	for _, body := range []string{
		`{"scene":"loc1_01","x":0,"y":2,"yaw":0}`,
		`{"scene":"loc1_01","x":1e400,"y":2,"z":3,"yaw":0}`,
		strings.Replace(valid, "}", `,"uid":31}`, 1),
		strings.Replace(valid, "}", `,"animation":{"state":738318546}}`, 1),
		strings.Replace(valid, "}", `,"animation":{"state":738318546,"phase":1.1}}`, 1),
		strings.Replace(valid, "}", `,"animation":{"state":0,"phase":0}}`, 1),
		strings.Replace(valid, "}", `,"animation":{"state":738318546,"phase":0.25,"parameters":{"flags":512}}}`, 1),
		strings.Replace(valid, "}", `,"rod":{"model":"old_spinrod","position":[0,0,0],"rotation":[0,0,0,0]}}`, 1),
		strings.Replace(valid, "}", `,"rod":{"model":"../old_spinrod","position":[0,0,0],"rotation":[0,0,0,1]}}`, 1),
		strings.Replace(valid, "}", `,"rod":{"model":"old_spinrod","position":[0,0,0],"rotation":[0,0,0,1],"skeleton":1,"bend":"1234"}}`, 1),
		strings.Replace(valid, "}", `,"objects":[{"id":1,"kind":"boat","model":"unknown_hull","position":[0,0,0],"rotation":[0,0,0,1]}]}`, 1),
		strings.Replace(valid, "}", `,"objects":[{"id":1,"ownerUid":42,"kind":"rodPod","model":"rod_pod","position":[0,0,0],"rotation":[0,0,0,1]}]}`, 1),
		valid + `{}`,
	} {
		call(http.MethodPost, "https", firstSecret, body, http.StatusBadRequest)
	}
	call(http.MethodPost, "https", firstSecret, pose("wrong_scene", 0, 0), http.StatusConflict)

	if self, peers := post(firstSecret, 0, http.StatusOK); self != firstUID || len(peers) != 0 {
		t.Fatalf("unexpected first update: %d %+v", self, peers)
	}
	if self, peers := post(secondSecret, 10, http.StatusOK); self != secondUID || len(peers) != 1 ||
		peers[0].UID != firstUID || peers[0].Name != "first" || peers[0].X != 0 || peers[0].Y != 2 || peers[0].Z != 3 || peers[0].Yaw != 315 {
		t.Fatalf("unexpected reciprocal snapshot: %d %+v", self, peers)
	}
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].UID != secondUID || peers[0].X != 10 {
		t.Fatalf("expected nearby player: %+v", peers)
	}
	animated := strings.Replace(pose(playerPresenceScene, 10, -45), "}", `,"animation":{"state":3424922882,"phase":0.25,"parameters":{"flags":3,"itemType":2,"source":1}}}`, 1)
	call(http.MethodPost, "https", secondSecret, animated, http.StatusOK)
	wantAnimation := presenceAnimation{State: 3424922882, Phase: 0.25, Parameters: presenceAnimationParameters{Flags: 3, ItemType: 2, Source: 1}}
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].Animation == nil ||
		*peers[0].Animation != wantAnimation {
		t.Fatalf("animation sample did not follow the nearby player: %+v", peers)
	}
	const native = `,"nativeAnimation":{"layers":[{"state":3379399232,"phase":0.4,"next":{"state":2655992850,"phase":0.1}},{"state":3424922882,"phase":0.25},null],"floats":[1.1,0,0.5,0,1,0,0,0,0,1,0,0,-0.75,0.4,0,0],"weights":[1,0.5,1,0],"flags":0,"boatPose":0,"boxingAction":-1}}`
	nativePose := func(x int) string {
		return strings.TrimSuffix(strings.Replace(animated, `"x":10`, fmt.Sprintf(`"x":%d`, x), 1), "}") + native
	}
	for _, body := range []string{
		strings.Replace(nativePose(10), `"phase":0.4`, `"phase":1.2`, 1),
		strings.Replace(nativePose(10), `"weights":[1,0.5,1,0]`, `"weights":[1,1.5,1,0]`, 1),
		strings.Replace(nativePose(10), `"state":3424922882,"phase":0.25},null`, `"state":3424922882,"phase":0.24},null`, 1),
	} {
		call(http.MethodPost, "https", secondSecret, body, http.StatusBadRequest)
	}
	call(http.MethodPost, "https", secondSecret, nativePose(10), http.StatusOK)
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].NativeAnimation != nil || peers[0].Animation == nil {
		t.Fatalf("legacy observer should receive the original animation shape: %+v", peers)
	}
	_, peers := call(http.MethodPost, "https", firstSecret, nativePose(0), http.StatusOK)
	if len(peers) != 1 || peers[0].NativeAnimation == nil || peers[0].NativeAnimation.Layers[0].Next.State != 2655992850 ||
		peers[0].NativeAnimation.Floats[12] != -.75 || peers[0].NativeAnimation.Weights[1] != .5 {
		t.Fatalf("original gait, transition, or blend data was lost: %+v", peers)
	}
	if _, peers := call(http.MethodPost, "https", firstSecret, nativePose(95), http.StatusOK); len(peers) != 1 || peers[0].NativeAnimation != nil {
		t.Fatalf("distant player should use the smaller animation sample: %+v", peers)
	}
	const rodGUID = "32000000000000000000000000000019"
	const emptyGUID = "00000000000000000000000000000000"
	if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO item_def(numeric_id,item_id,category) VALUES(998581,'rings_test',5)`); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertItem(t.Context(), &store.Item{GUID: rodGUID, UID: secondUID, ItemID: "old_spinrod",
		NumericID: 10019, Container: "backpack", Qty: 1, Durability: 1, WireClass: "cnolibojkao",
		FieldsJSON: `[{}, {}, {"f":"val","v":{"t":"obj","class":"knocoeggfdk","fields":[{},{},{},{"f":"u32","v":998581}]}}]`}); err != nil {
		t.Fatal(err)
	}
	ready := wiregen.MustMakeObj("lfnjkiffphn", map[int]*proto.Value{0: proto.Guid(rodGUID), 1: proto.U32(0), 2: proto.U32(0), 3: proto.Guid(emptyGUID)})
	readyBody, err := proto.EncodeValue(ready, wiregen.Table())
	if err != nil {
		t.Fatal(err)
	}
	bend := strings.Repeat("0000000000007fff", 35)
	held := strings.Replace(animated, `"source":1}}}`, fmt.Sprintf(`"source":1}},"rod":{"model":"old_spinrod","position":[0.1,0,0],"rotation":[0,0,0,1],"skeleton":42,"bend":%q}}`, bend), 1)
	sendHeld := func(body string, wantRod bool) {
		t.Helper()
		call(http.MethodPost, "https", secondSecret, body, http.StatusOK)
		_, peers := post(firstSecret, 0, http.StatusOK)
		if len(peers) != 1 || (peers[0].Rod != nil) != wantRod {
			t.Fatalf("expected held rod %v: %+v", wantRod, peers)
		}
		if wantRod && (peers[0].Rod.Model != "old_spinrod" || peers[0].Rod.Position[0] != 0.1 || peers[0].Rod.Skeleton != 42 ||
			peers[0].Rod.Bend != bend || peers[0].Rod.Guide != "rings_test") {
			t.Fatalf("wrong rod display: %+v", peers[0].Rod)
		}
	}
	sendHeld(held, false)
	second.presenceRod.request(proto.BuildRequestEnvelope(10, 17, 7, nil))
	second.presenceRod.response(proto.BuildResponseEnvelope(9, readyBody))
	sendHeld(held, false)
	second.presenceRod.response(proto.BuildResponseEnvelope(10, readyBody))
	sendHeld(held, true)
	{
		const reelGUID = "32000000000000000000000000000051"
		const bobberGUID = "32000000000000000000000000000052"
		const spareGUID = "32000000000000000000000000000053"
		for guid, model := range map[string]string{reelGUID: "spin_5820", bobberGUID: "bob_25164", spareGUID: "spin_5821"} {
			if err := db.InsertItem(t.Context(), &store.Item{GUID: guid, UID: secondUID, ItemID: model, Container: "backpack", Qty: 1, Durability: 1}); err != nil {
				t.Fatal(err)
			}
		}
		mount := func(slot int64, guid string) {
			t.Helper()
			if err := db.UpsertRigComponentAt(t.Context(), rodGUID, slot, 0, guid, 0); err != nil {
				t.Fatal(err)
			}
		}
		mount(presenceReelSlot, reelGUID)
		mount(presenceBobberSlot, bobberGUID)
		withTackle := func(body, fields string) string {
			return strings.TrimSuffix(body, "}") + `,"tackleDisplay":true` + fields + "}"
		}
		const parts = `,"tackle":{"reel":{"model":"spin_5820","position":[0.2,0,0],"rotation":[0,0,0,1]},"bobber":{"model":"bob_25164","position":[50,0,3],"rotation":[0,0,0,1]}}`
		tacklePose := withTackle(held, parts)
		observe := func() *presenceTackle {
			t.Helper()
			_, peers := call(http.MethodPost, "https", firstSecret, withTackle(valid, ""), http.StatusOK)
			if len(peers) != 1 || peers[0].UID != secondUID {
				t.Fatalf("expected tackle publisher to remain visible: %+v", peers)
			}
			return peers[0].Tackle
		}
		for _, bad := range []string{
			strings.Replace(tacklePose, `,"tackleDisplay":true`, "", 1),
			strings.Replace(tacklePose, `[0.2,0,0]`, `[2,0,0]`, 1),
			strings.Replace(tacklePose, `[50,0,3]`, `[900,0,3]`, 1),
			strings.Replace(tacklePose, `[50,0,3],"rotation":[0,0,0,1]`, `[50,0,3],"rotation":[0,0,0,0]`, 1),
		} {
			call(http.MethodPost, "https", secondSecret, bad, http.StatusBadRequest)
		}
		call(http.MethodPost, "https", secondSecret, tacklePose, http.StatusOK)
		if sample := observe(); sample == nil || sample.Reel == nil || sample.Reel.Model != "spin_5820" || sample.Bobber == nil || sample.Bobber.Position[0] != 50 {
			t.Fatalf("expected mounted reel and world bobber: %+v", sample)
		}
		const detailFlags = `,"gearDetails":true,"fishingVisuals":true`
		const bobberRender = `,"render":{"position":[50,0.1,3],"rotation":[0,0,0.70711,0.70711],"scale":1.35}`
		detailPose := strings.Replace(tacklePose, `[50,0,3],"rotation":[0,0,0,1]`, `[50,0,3],"rotation":[0,0,0,1]`+bobberRender, 1)
		detailPose = strings.TrimSuffix(detailPose, "}") + detailFlags + `,"fishing":{"line":[[10.2,3,3],[50,0,3]],"belowFloat":[[50,0,3],[50,-2,3]]}}`
		observerBody := withTackle(valid, detailFlags)
		call(http.MethodPost, "https", secondSecret, detailPose, http.StatusOK)
		if _, peers := call(http.MethodPost, "https", firstSecret, observerBody, http.StatusOK); len(peers) != 1 ||
			peers[0].Fishing == nil || len(peers[0].Fishing.BelowFloat) != 2 || peers[0].Tackle == nil ||
			peers[0].Tackle.Bobber == nil || peers[0].Tackle.Bobber.Render == nil || peers[0].Tackle.Bobber.Render.Scale != 1.35 {
			t.Fatalf("expected both actual float line and render transform: %+v", peers)
		}
		if _, peers := call(http.MethodPost, "https", firstSecret, withTackle(valid, `,"fishingVisuals":true`), http.StatusOK); len(peers) != 1 ||
			peers[0].Fishing == nil || len(peers[0].Fishing.BelowFloat) != 0 || peers[0].Tackle == nil ||
			peers[0].Tackle.Bobber == nil || peers[0].Tackle.Bobber.Render != nil {
			t.Fatalf("previous tackle launcher should see only the original line and bobber pose: %+v", peers)
		}
		call(http.MethodPost, "https", secondSecret, strings.Replace(detailPose, `,"gearDetails":true`, "", 1), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, strings.Replace(detailPose, `"scale":1.35`, `"scale":50`, 1), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, strings.Replace(detailPose, `"bob_25164"`, `"bob_25165"`, 1), http.StatusOK)
		if _, peers := call(http.MethodPost, "https", firstSecret, observerBody, http.StatusOK); len(peers) != 1 ||
			peers[0].Fishing == nil || len(peers[0].Fishing.BelowFloat) != 0 || peers[0].Tackle == nil || peers[0].Tackle.Bobber != nil {
			t.Fatalf("line below an unmounted float was relayed: %+v", peers)
		}
		if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].Tackle != nil || peers[0].Rod == nil {
			t.Fatalf("legacy observer should retain the rod without tackle: %+v", peers)
		}
		call(http.MethodPost, "https", secondSecret, strings.Replace(tacklePose, "spin_5820", "spin_5821", 1), http.StatusOK)
		if sample := observe(); sample == nil || sample.Reel != nil || sample.Bobber == nil {
			t.Fatalf("owned but unmounted reel should be omitted without hiding the bobber: %+v", sample)
		}
		call(http.MethodPost, "https", secondSecret, withTackle(animated, parts), http.StatusOK)
		if sample := observe(); sample == nil || sample.Reel != nil || sample.Bobber == nil {
			t.Fatalf("world bobber should remain independently of the visual rod: %+v", sample)
		}
		mount(presenceReelSlot, spareGUID)
		now = now.Add(time.Second)
		call(http.MethodPost, "https", secondSecret, strings.Replace(tacklePose, "spin_5820", "spin_5821", 1), http.StatusOK)
		if sample := observe(); sample == nil || sample.Reel == nil || sample.Reel.Model != "spin_5821" {
			t.Fatalf("replacement reel was not picked up: %+v", sample)
		}
		for _, part := range []struct {
			guid, model string
			slot        int64
		}{
			{"32000000000000000000000000000091", "pilkerlures_2692", 17},
			{"32000000000000000000000000000092", "feeder_30027", 31},
			{"32000000000000000000000000000093", "arsinker_30076", 29},
			{"32000000000000000000000000000094", "c_hook_20712", 12},
		} {
			if err := db.InsertItem(t.Context(), &store.Item{GUID: part.guid, UID: secondUID, ItemID: part.model, Container: "backpack", Qty: 1}); err != nil {
				t.Fatal(err)
			}
			mount(part.slot, part.guid)
		}
		const terminal = `,"terminal":[{"kind":"lure","model":"pilkerlures_2692","position":[11,1,3],"rotation":[0,0,0,1]},` +
			`{"kind":"feeder","model":"feeder_30027","position":[27,-3,3],"rotation":[0,0,0,1]},` +
			`{"kind":"sinker","model":"arsinker_30076","position":[27,-3.2,3],"rotation":[0,0,0,1]},` +
			`{"kind":"hook","model":"c_hook_20712","position":[27,-3.3,3],"rotation":[0,0,0,1],"scale":[1,1,1]}]`
		const readyLine = `,"fishingVisuals":true,"fishing":{"line":[[10,3,3],[11,1,3]]}`
		newParts := strings.TrimSuffix(strings.Replace(parts, "spin_5820", "spin_5821", 1), "}") + terminal + "}"
		const terminalFlag = `,"terminalDisplay":true`
		call(http.MethodPost, "https", secondSecret, withTackle(held, newParts+readyLine), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, withTackle(held, terminalFlag+newParts+readyLine), http.StatusOK)
		_, newer := call(http.MethodPost, "https", firstSecret, withTackle(valid, terminalFlag+`,"fishingVisuals":true`), http.StatusOK)
		if len(newer) != 1 || newer[0].Tackle == nil || len(newer[0].Tackle.Terminal) != 4 ||
			newer[0].Fishing == nil || len(newer[0].Fishing.Line) != 2 {
			t.Fatalf("held terminal tackle or ready line was not relayed: %+v", newer)
		}
		const branchFlag = `,"lureBranchesDisplay":true`
		const lure = `"model":"pilkerlures_2692",`
		const branch = `"branches":[{"slot":"spinnerBlade","position":[0,-0.105,0],"rotation":[0,0,0,1]},` +
			`{"slot":"spoonPointBlade","position":[0.023,0,0],"rotation":[0,0,0,1]},` +
			`{"slot":"swivelConnector","position":[0.03,0,0],"rotation":[0,0,0,1]},` +
			`{"slot":"hookRing1","position":[0,-0.11,0],"rotation":[0,0,0,1]}],`
		branched := strings.Replace(newParts, lure, lure+branch, 1)
		call(http.MethodPost, "https", secondSecret, withTackle(held, terminalFlag+branchFlag+
			strings.Replace(branched, "spinnerBlade", "hookRing99", 1)), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, withTackle(held, terminalFlag+branchFlag+branched), http.StatusOK)
		checkBranches := func(flags string, want int) {
			t.Helper()
			_, peers := call(http.MethodPost, "https", firstSecret, withTackle(valid, terminalFlag+flags), http.StatusOK)
			if len(peers) != 1 || peers[0].Tackle == nil || len(peers[0].Tackle.Terminal) != 4 || len(peers[0].Tackle.Terminal[0].Branches) != want {
				t.Fatalf("lure branch support changed the wrong terminal data: %s", lastSnapshot)
			}
		}
		checkBranches("", 0)
		checkBranches(branchFlag, 4)
		call(http.MethodPost, "https", secondSecret, withTackle(held, terminalFlag+branched), http.StatusOK)
		checkBranches(branchFlag, 0)
		call(http.MethodPost, "https", secondSecret, withTackle(pose(playerPresenceScene, 10, 0), terminalFlag+newParts+readyLine), http.StatusOK)
		_, transitioning := call(http.MethodPost, "https", firstSecret, withTackle(valid, terminalFlag+`,"fishingVisuals":true`), http.StatusOK)
		if len(transitioning) != 1 || transitioning[0].Tackle == nil || len(transitioning[0].Tackle.Terminal) != 4 ||
			transitioning[0].Tackle.Reel != nil || transitioning[0].Fishing == nil || len(transitioning[0].Fishing.Line) != 2 {
			t.Fatalf("confirmed held rig lost its ready line and terminal parts during animation transition: %+v", transitioning)
		}
		call(http.MethodPost, "https", secondSecret, withTackle(held, terminalFlag+newParts+readyLine), http.StatusOK)
		if sample := observe(); sample == nil || sample.Reel == nil || sample.Bobber == nil || len(sample.Terminal) != 0 {
			t.Fatalf("previous launcher's held reel and float were altered: %+v", sample)
		}
		wrongModel := strings.Replace(newParts, "feeder_30027", "feeder_30028", 1)
		call(http.MethodPost, "https", secondSecret, withTackle(held, terminalFlag+wrongModel), http.StatusOK)
		_, newer = call(http.MethodPost, "https", firstSecret, withTackle(valid, terminalFlag), http.StatusOK)
		if len(newer) != 1 || newer[0].Tackle == nil || len(newer[0].Tackle.Terminal) != 3 {
			t.Fatalf("unmounted feeder was accepted or removed mounted parts: %+v", newer)
		}
		second.presenceRod.request(proto.BuildRequestEnvelope(110, 17, 8, nil))
		if sample := observe(); sample != nil {
			t.Fatalf("already published tackle remained visible after stowing: %+v", sample)
		}
		second.presenceRod.request(proto.BuildRequestEnvelope(111, 17, 7, nil))
		second.presenceRod.response(proto.BuildResponseEnvelope(111, readyBody))
	}
	{
		withFishing := func(body, fields string) string {
			return strings.TrimSuffix(body, "}") + `,"fishingVisuals":true` + fields + "}"
		}
		const line = `"line":[[10.2,3,3],[11,2,3],[40,0,5]]`
		const fish = `"fish":{"id":"` + presenceTestFish + `","body":"perch_m","position":[40,0,5],"rotation":[0,0,0,1],"scale":1.2}`
		visualPose := withFishing(held, `,"fishing":{`+line+","+fish+"}")
		observer := func(x int) *presenceFishing {
			t.Helper()
			_, got := call(http.MethodPost, "https", firstSecret, withFishing(pose(playerPresenceScene, x, 0), ""), http.StatusOK)
			if len(got) != 1 || got[0].UID != secondUID {
				t.Fatalf("expected owner to remain visible: %+v", got)
			}
			return got[0].Fishing
		}
		for _, bad := range []string{
			strings.Replace(visualPose, `"fishingVisuals":true,`, "", 1),
			strings.Replace(visualPose, "[10.2,3,3]", "[35,3,3]", 1),
			strings.Replace(visualPose, "[40,0,5]", "[900,0,5]", 1),
			strings.Replace(visualPose, `"scale":1.2`, `"scale":50`, 1),
			strings.Replace(visualPose, `"body":"perch_m"`, `"body":"../perch_m"`, 1),
			strings.Replace(visualPose, `"scale":1.2`, `"scale":1.2,"species":"pike"`, 1),
		} {
			call(http.MethodPost, "https", secondSecret, bad, http.StatusBadRequest)
		}
		call(http.MethodPost, "https", secondSecret, visualPose, http.StatusOK)
		if activeFight || fishTarget != nil {
			t.Fatal("client pose alone enabled fight")
		}
		if sample := observer(0); sample == nil || len(sample.Line) != 3 || sample.Fish != nil {
			t.Fatalf("line should relay without the unconfirmed fish: %+v", sample)
		}
		presenceFishTestPush(t, &second.presenceFish, rodGUID, presenceTestFish, "perch", "", .375)
		presenceFishTestReport(t, &second.presenceFish, rodGUID, presenceTestFish, 6)
		call(http.MethodPost, "https", secondSecret, visualPose, http.StatusOK)
		if !activeFight || fishTarget == nil || fishTarget.ID != presenceTestFish || fishTarget.Landed {
			t.Fatalf("confirmed fish did not select the owner sample: %+v", fishTarget)
		}
		if sample := observer(0); sample == nil || sample.Fish == nil || sample.Fish.ID != presenceTestFish ||
			sample.Fish.Species != "perch" || sample.Fish.Length != .375 || sample.Fish.Scale != 1.2 {
			t.Fatalf("missing fish visual authorized by the game server: %+v", sample)
		}
		strike := wiregen.MustMakeObj("ogcmpcbkgep", nil)
		second.presenceFish.request(presenceFishTestRequest(t, 2, 14, 11, 1,
			proto.Guid(rodGUID), proto.Guid(presenceTestFish), strike))
		noHeldAnimation := strings.Replace(held, `"flags":3`, `"flags":2`, 1)
		fightLineOnly := withFishing(noHeldAnimation, `,"fishing":{`+line+"}")
		call(http.MethodPost, "https", secondSecret, fightLineOnly, http.StatusOK)
		if sample := observer(0); sample == nil || len(sample.Line) != 3 {
			t.Fatalf("a confirmed fight lost its line during an animation and fish-pose gap: %+v", sample)
		}
		call(http.MethodPost, "https", secondSecret, visualPose, http.StatusOK)
		if sample := observer(72); sample != nil {
			t.Fatalf("distant observer received a fishing visual: %+v", sample)
		}
		if _, old := post(firstSecret, 0, http.StatusOK); len(old) != 1 || old[0].Fishing != nil {
			t.Fatalf("legacy observer received fishing visual: %+v", old)
		}
		second.presenceFish.response(presenceFishTestRequest(t, 3, 14, 15, 1, proto.Guid(rodGUID), proto.Guid(presenceTestFish)))
		if sample := observer(0); sample == nil || sample.Fish != nil {
			t.Fatalf("ended fish was not removed from an already published pose: %+v", sample)
		}
		// Retaking a placed rod can start reeling before a new cast-preparation reply.
		presenceFishTestPush(t, &second.presenceFish, presenceTestOtherRod, presenceTestOtherFish, "perch", "", .375)
		second.presenceFish.request(presenceFishTestRequest(t, 4, 14, 11, 1,
			proto.Guid(presenceTestOtherRod), proto.Guid(presenceTestOtherFish), strike))
		otherFish := strings.Replace(visualPose, presenceTestFish, presenceTestOtherFish, 1)
		call(http.MethodPost, "https", secondSecret, otherFish, http.StatusOK)
		if fishTarget != nil {
			t.Fatalf("legacy selection picked a different rod's fish: %+v", fishTarget)
		}
		if sample := observer(0); sample == nil || sample.Fish != nil {
			t.Fatalf("legacy client published a fish for a different rod: %+v", sample)
		}
		withNativeRod := func(body, guid string) string {
			return strings.TrimSuffix(body, "}") + fmt.Sprintf(`,"fishingRod":%q}`, guid)
		}
		call(http.MethodPost, "https", secondSecret, withNativeRod(otherFish, presenceTestOtherRod), http.StatusOK)
		if fishTarget == nil || fishTarget.ID != presenceTestOtherFish || !strings.Contains(lastSnapshot, `"fishingRodInput":true`) {
			t.Fatalf("native held rod did not select its fish: %s", lastSnapshot)
		}
		if sample := observer(0); sample == nil || sample.Fish == nil || sample.Fish.ID != presenceTestOtherFish || len(sample.Line) != 3 {
			t.Fatalf("observer lost the reclaimed rod's confirmed fight line: %+v", sample)
		}
		second.presenceFish.response(presenceFishTestRequest(t, 5, 14, 15, 1, proto.Guid(presenceTestOtherRod), proto.Guid(presenceTestOtherFish)))
		if sample := observer(0); sample != nil {
			t.Fatalf("a fight-bound line survived fish removal without a new pose: %+v", sample)
		}
		presenceFishTestPush(t, &second.presenceFish, presenceTestOtherRod, presenceTestOtherFish, "perch", "", .375)
		second.presenceFish.request(presenceFishTestRequest(t, 6, 14, 11, 1,
			proto.Guid(presenceTestOtherRod), proto.Guid(presenceTestOtherFish), strike))
		presenceFishTestPush(t, &second.presenceFish, rodGUID, presenceTestFish, "perch", "", .375)
		presenceFishTestReport(t, &second.presenceFish, rodGUID, presenceTestFish, 6)
		call(http.MethodPost, "https", secondSecret, withNativeRod(visualPose, presenceTestOtherRod), http.StatusOK)
		if sample := observer(0); sample != nil && sample.Fish != nil {
			t.Fatalf("native rod accepted a fish that did not belong to it: %+v", sample)
		}
		call(http.MethodPost, "https", secondSecret, withNativeRod(otherFish, ""), http.StatusOK)
		if fishTarget != nil {
			t.Fatalf("an empty native hand selected an unlanded fish: %+v", fishTarget)
		}
		call(http.MethodPost, "https", secondSecret, withNativeRod(otherFish, "not-a-guid"), http.StatusBadRequest)
		second.presenceFish.response(presenceFishTestRequest(t, 5, 14, 15, 1, proto.Guid(presenceTestOtherRod), proto.Guid(presenceTestOtherFish)))
		second.presenceFish.response(presenceFishTestRequest(t, 6, 14, 15, 1, proto.Guid(rodGUID), proto.Guid(presenceTestFish)))
		const detailFlag = `,"detailedFishingLines":true`
		detailed := make([][]float64, playerPresenceMaxLinePoints)
		for i := range detailed {
			detailed[i] = []float64{float64(10 + i), 2, 3}
		}
		detailed[4][1] = 5
		withDetailedLine := func(points [][]float64, detail string) string {
			t.Helper()
			lineJSON, err := json.Marshal(points)
			if err != nil {
				t.Fatal(err)
			}
			return withFishing(held, detail+`,"fishing":{"line":`+string(lineJSON)+`}`)
		}
		call(http.MethodPost, "https", secondSecret, withDetailedLine(detailed, ""), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, withDetailedLine(append(detailed, []float64{26, 2, 3}), detailFlag), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, withDetailedLine(detailed, detailFlag), http.StatusOK)
		if sample := observer(0); sample == nil || len(sample.Line) > playerPresenceLegacyLinePoints ||
			sample.Line[0][0] != 10 || sample.Line[len(sample.Line)-1][0] != 25 ||
			!slices.ContainsFunc(sample.Line, func(point []float64) bool { return point[0] == 14 && point[1] == 5 }) {
			t.Fatalf("legacy observer lost the endpoints or strongest bend: %+v", sample)
		}
		_, detailPeers := call(http.MethodPost, "https", firstSecret, withFishing(valid, detailFlag), http.StatusOK)
		if len(detailPeers) != 1 || detailPeers[0].Fishing == nil || len(detailPeers[0].Fishing.Line) != playerPresenceMaxLinePoints {
			t.Fatalf("modern observer did not receive the original detailed line: %+v", detailPeers)
		}

		const leaderFlag = `,"bottomLeaderDisplay":true`
		const bottomLeader = `,"bottomLeader":[[40,0,5],[40,-1.5,5]]`
		const leaderLine = `,"fishing":{` + line + bottomLeader + `}`
		call(http.MethodPost, "https", secondSecret, withFishing(held, leaderLine), http.StatusBadRequest)
		for _, invalid := range []string{
			strings.Replace(leaderLine, `[40,-1.5,5]`, `[40,-53,5]`, 1),
			strings.Replace(leaderLine, `,[40,-1.5,5]`, "", 1),
		} {
			call(http.MethodPost, "https", secondSecret, withFishing(held, leaderFlag+invalid), http.StatusBadRequest)
		}
		call(http.MethodPost, "https", secondSecret, withFishing(held, leaderFlag+leaderLine), http.StatusOK)
		if activeFight {
			t.Fatal("displaying a bottom leader started a fish fight")
		}
		if sample := observer(0); sample == nil || len(sample.Line) != 3 || len(sample.BottomLeader) != 0 {
			t.Fatalf("older fishing observer did not retain just the existing main line: %+v", sample)
		}
		_, leaderPeers := call(http.MethodPost, "https", firstSecret, withFishing(valid, leaderFlag), http.StatusOK)
		if len(leaderPeers) != 1 || leaderPeers[0].Fishing == nil || len(leaderPeers[0].Fishing.BottomLeader) != 2 {
			t.Fatalf("held bottom leader was lost or required a fish: %+v", leaderPeers)
		}
		call(http.MethodPost, "https", secondSecret, withFishing(held,
			leaderFlag+strings.Replace(leaderLine, `[[40,0,5],[40,-1.5,5]]`, `[[44,0,5],[44,-1.5,5]]`, 1)), http.StatusOK)
		_, leaderPeers = call(http.MethodPost, "https", firstSecret, withFishing(valid, leaderFlag), http.StatusOK)
		if len(leaderPeers) != 1 || leaderPeers[0].Fishing == nil || len(leaderPeers[0].Fishing.BottomLeader) != 0 {
			t.Fatalf("detached held bottom leader reached observer: %+v", leaderPeers)
		}
		call(http.MethodPost, "https", secondSecret, withFishing(held, ""), http.StatusOK)
		if sample := observer(0); sample != nil {
			t.Fatalf("line disappeared locally but was retained on relay: %+v", sample)
		}
	}
	{
		const shovel = "32000000000000000000000000000021"
		const scoop = "32000000000000000000000000000022"
		const holiday = "32000000000000000000000000000023"
		for _, item := range []store.Item{
			{GUID: shovel, UID: secondUID, ItemID: "tool_shovel", Container: "backpack", Qty: 1},
			{GUID: scoop, UID: secondUID, ItemID: "tool_scoop", Container: "backpack", Qty: 1},
			{GUID: holiday, UID: firstUID, ItemID: "shovel_ny25", Container: "backpack", Qty: 1},
		} {
			if err := db.InsertItem(t.Context(), &item); err != nil {
				t.Fatal(err)
			}
		}
		publishTool := func(item, guid, hand string, status int) {
			t.Helper()
			body := strings.TrimSuffix(pose(playerPresenceScene, 10, 0), "}") +
				fmt.Sprintf(`,"toolDisplay":true,"tool":{"model":%q,"hand":%q,"guid":%q,"position":[0.25,0,0],"rotation":[0,0,0,1]}}`, item, hand, guid)
			call(http.MethodPost, "https", secondSecret, body, status)
		}
		observeTool := func() *presenceToolPose {
			t.Helper()
			body := strings.TrimSuffix(valid, "}") + `,"toolDisplay":true}`
			_, peers := call(http.MethodPost, "https", firstSecret, body, http.StatusOK)
			if len(peers) != 1 || peers[0].UID != secondUID {
				t.Fatalf("missing tool owner: %+v", peers)
			}
			return peers[0].Tool
		}
		publishTool("tool_shovel", shovel, "right", http.StatusOK)
		if shown := observeTool(); shown == nil || shown.Model != "tool_shovel" || shown.Hand != "right" ||
			shown.Position[0] != .25 || strings.Contains(lastSnapshot, shovel) {
			t.Fatalf("missing, incorrect or identifying shovel sample: %s", lastSnapshot)
		}
		if _, legacy := post(firstSecret, 0, http.StatusOK); len(legacy) != 1 || legacy[0].Tool != nil {
			t.Fatalf("legacy observer received a tool: %+v", legacy)
		}
		publishTool("tool_scoop", scoop, "left", http.StatusOK)
		if shown := observeTool(); shown == nil || shown.Model != "tool_scoop" || shown.Hand != "left" {
			t.Fatalf("tool switch did not replace shovel: %+v", shown)
		}
		publishTool("tool_shovel", scoop, "right", http.StatusOK)
		if shown := observeTool(); shown != nil {
			t.Fatalf("GUID belonging to a different model authorized a tool: %+v", shown)
		}
		publishTool("shovel_ny25", holiday, "right", http.StatusOK)
		if shown := observeTool(); shown != nil {
			t.Fatalf("foreign account's tool was visible: %+v", shown)
		}
		publishTool("../tool_shovel", shovel, "right", http.StatusBadRequest)
		publishTool("tool_shovel", shovel, "head", http.StatusBadRequest)
		publishTool("tool_shovel", "bad-guid", "right", http.StatusBadRequest)
		publishTool("tool_scoop", scoop, "right", http.StatusOK)
		if observeTool() == nil {
			t.Fatal("expected scoop before stowing")
		}
		post(secondSecret, 10, http.StatusOK)
		if shown := observeTool(); shown != nil {
			t.Fatalf("stowed tool remained on the snapshot: %+v", shown)
		}
	}
	{
		const mix = "32000000000000000000000000000081"
		const stick = "32000000000000000000000000000082"
		const foreign = "32000000000000000000000000000083"
		const loaded = "32000000000000000000000000000084"
		const empty = "32000000000000000000000000000085"
		if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO item_def(numeric_id,item_id,category)
			VALUES(5517,'feedcompleted',46),(10947,'pva_stick',30)`); err != nil {
			t.Fatal(err)
		}
		for _, item := range []store.Item{
			{GUID: mix, UID: secondUID, NumericID: 5517, Container: "backpack", Qty: 3},
			{GUID: stick, UID: secondUID, NumericID: 10947, ItemID: "feedcompleted", Container: "backpack", Qty: 1},
			{GUID: foreign, UID: firstUID, NumericID: 5517, Container: "backpack", Qty: 1},
			{GUID: loaded, UID: secondUID, NumericID: 5517, Container: "rig", Qty: 1},
			{GUID: empty, UID: secondUID, NumericID: 5517, Container: "backpack", Qty: 0},
		} {
			if err := db.InsertItem(t.Context(), &item); err != nil {
				t.Fatal(err)
			}
		}
		const toolFlag = `,"toolDisplay":true`
		const ballFlag = `,"groundbaitBallDisplay":true`
		publish := func(flags, guid string, want int) {
			t.Helper()
			body := strings.TrimSuffix(pose(playerPresenceScene, 10, 0), "}") + flags +
				fmt.Sprintf(`,"tool":{"model":"groundbait_ball","hand":"right","guid":%q,"position":[0.07,0,0],"rotation":[0,0,0,1]}}`, guid)
			call(http.MethodPost, "https", secondSecret, body, want)
		}
		observe := func(flags string) *presenceToolPose {
			t.Helper()
			_, peers := call(http.MethodPost, "https", firstSecret, strings.TrimSuffix(valid, "}")+flags+"}", http.StatusOK)
			if len(peers) != 1 || peers[0].UID != secondUID {
				t.Fatalf("missing groundbait owner: %+v", peers)
			}
			return peers[0].Tool
		}
		publish(toolFlag, mix, http.StatusBadRequest)
		publish(ballFlag, mix, http.StatusBadRequest)
		publish(toolFlag+ballFlag, "", http.StatusBadRequest)
		publish(toolFlag+ballFlag, mix, http.StatusOK)
		if visual := observe(toolFlag + ballFlag); visual == nil || visual.Model != presenceGroundbaitBallModel || strings.Contains(lastSnapshot, mix) {
			t.Fatalf("groundbait ball missing or source GUID exposed: %s", lastSnapshot)
		}
		if visual := observe(toolFlag); visual != nil {
			t.Fatalf("old tool observer received a groundbait ball: %+v", visual)
		}
		for _, guid := range []string{stick, foreign, loaded, empty} {
			publish(toolFlag+ballFlag, guid, http.StatusOK)
			if visual := observe(toolFlag + ballFlag); visual != nil {
				t.Fatalf("ineligible stack authorized a groundbait ball: %+v", visual)
			}
		}
		if row, err := db.GetItemByGUID(t.Context(), mix); err != nil || row == nil || row.Qty != 3 {
			t.Fatalf("visual publication mutated groundbait quantity: %+v %v", row, err)
		}
		publish(toolFlag+ballFlag, mix, http.StatusOK)
		if visual := observe(toolFlag + ballFlag); visual == nil {
			t.Fatal("groundbait ball was not visible before release")
		}
		post(secondSecret, 10, http.StatusOK)
		if visual := observe(toolFlag + ballFlag); visual != nil {
			t.Fatalf("released groundbait remained visible: %+v", visual)
		}
	}
	{
		const net2 = "32000000000000000000000000000071"
		const net3 = "32000000000000000000000000000072"
		const gaff = "32000000000000000000000000000073"
		const rack = "32000000000000000000000000000074"
		for _, item := range []store.Item{
			{GUID: net2, UID: secondUID, NumericID: 5279, Container: "backpack", Qty: 1},
			{GUID: net3, UID: secondUID, ItemID: "ef_land_net_3m", Container: "backpack", Qty: 1},
			{GUID: gaff, UID: secondUID, NumericID: 12754, ItemID: "ef_land_net_2m", Container: "backpack", Qty: 1},
			{GUID: rack, UID: secondUID, NumericID: 11664, Container: "backpack", Qty: 1},
		} {
			if err := db.InsertItem(t.Context(), &item); err != nil {
				t.Fatal(err)
			}
		}
		const oldFlag = `,"toolDisplay":true`
		const newFlag = oldFlag + `,"handGearDisplay":true`
		withTool := func(model, guid, hand string) string {
			return fmt.Sprintf(`,"tool":{"model":%q,"hand":%q,"guid":%q,"position":[0.25,0,0],"rotation":[0,0,0,1]}`, model, hand, guid)
		}
		publish := func(fields string, want int) {
			t.Helper()
			call(http.MethodPost, "https", secondSecret, strings.TrimSuffix(held, "}")+fields+"}", want)
		}
		observe := func(flags string) presencePeer {
			t.Helper()
			_, peers := call(http.MethodPost, "https", firstSecret, strings.TrimSuffix(valid, "}")+flags+"}", http.StatusOK)
			if len(peers) != 1 || peers[0].UID != secondUID {
				t.Fatalf("missing player with hand gear: %+v", peers)
			}
			return peers[0]
		}
		publish(oldFlag+withTool("ef_land_net_2m", net2, "left"), http.StatusBadRequest)
		for _, tc := range []struct{ model, guid, hand string }{
			{"ef_land_net_2m", net2, "left"}, {"ef_land_net_3m", net3, "left"},
			{"sf_gaff", gaff, "left"}, {"rod_pod_03al", rack, "right"},
		} {
			publish(newFlag+withTool(tc.model, tc.guid, tc.hand), http.StatusOK)
			peer := observe(newFlag)
			if peer.Tool == nil || peer.Tool.Model != tc.model || peer.Tool.Hand != tc.hand ||
				peer.Rod == nil || strings.Contains(lastSnapshot, tc.guid) {
				t.Fatalf("hand gear missing, exposed a GUID or displaced the rod: %s", lastSnapshot)
			}
			if peer := observe(oldFlag); peer.Tool != nil || peer.Rod == nil {
				t.Fatalf("older launcher received new hand gear or lost the rod: %+v", peer)
			}
		}
		for model, guid := range map[string]string{"sf_gaff": gaff, "ef_land_net_3m": net3} {
			body := newFlag + withTool(model, guid, "left")
			publish(strings.Replace(body, "[0.25,0,0]", "[0.07,0,-2.0]", 1), http.StatusOK)
			if peer := observe(newFlag); peer.Tool == nil || peer.Tool.Position[2] != -2 {
				t.Fatalf("native sliding grip was not relayed: %+v", peer.Tool)
			}
			publish(strings.Replace(body, "[0.25,0,0]", "[0,0,-2.5]", 1), http.StatusBadRequest)
		}
		publish(strings.Replace(newFlag+withTool("ef_land_net_2m", net2, "left"), "[0.25,0,0]", "[0,0,-2]", 1), http.StatusBadRequest)
		publish(newFlag+withTool("ef_land_net_2m", gaff, "left"), http.StatusOK)
		if peer := observe(newFlag); peer.Tool != nil {
			t.Fatalf("stale model name overrode catalog ownership: %+v", peer.Tool)
		}
		const placed = `,"objects":[{"id":17,"kind":"rodPod","model":"rod_pod_03al","position":[5,2,3],"rotation":[0,0,0,1]}]`
		publish(newFlag+withTool("rod_pod_03al", rack, "right")+placed, http.StatusOK)
		if peer := observe(newFlag); peer.Tool == nil || len(objects) != 0 {
			t.Fatalf("a single rack was counted as both held and placed: %s", lastSnapshot)
		}
		publish(newFlag+placed, http.StatusOK)
		if peer := observe(newFlag); peer.Tool != nil || len(objects) != 1 || objects[0].Model != "rod_pod_03al" {
			t.Fatalf("rack did not transition from the hand to the ground: %s", lastSnapshot)
		}
		const heightFlag = `,"rackHeightDisplay":true`
		adjusted := strings.Replace(placed, "}]", `,"rackHeight":[0.458,0.615]}]`, 1)
		publish(newFlag+adjusted, http.StatusBadRequest)
		publish(newFlag+heightFlag+adjusted, http.StatusOK)
		observe(newFlag + heightFlag)
		if len(objects) != 1 || len(objects[0].RackHeight) != 2 || objects[0].RackHeight[0] != .458 || objects[0].RackHeight[1] != .615 {
			t.Fatalf("placed rack did not relay both native heights: %s", lastSnapshot)
		}
		observe(newFlag)
		if len(objects) != 1 || len(objects[0].RackHeight) != 0 {
			t.Fatalf("older observer did not receive the base rack only: %s", lastSnapshot)
		}
		publish(newFlag+heightFlag+strings.Replace(adjusted, `"model":"rod_pod_03al"`, `"model":"rod_pod_03g"`, 1), http.StatusOK)
		observe(newFlag + heightFlag)
		if len(objects) != 0 {
			t.Fatalf("height field let an unowned rack through: %s", lastSnapshot)
		}
		publish(newFlag, http.StatusOK)
		if peer := observe(newFlag); peer.Tool != nil || len(objects) != 0 {
			t.Fatalf("stowed gear remained visible: %s", lastSnapshot)
		}
	}
	sendHeld(strings.Replace(held, `"model":"old_spinrod"`, `"model":"surv_rod"`, 1), false)
	sendHeld(held, true)
	if _, peers := post(firstSecret, 60, http.StatusOK); len(peers) != 1 || peers[0].Rod == nil || peers[0].Rod.Bend != "" || peers[0].Rod.Skeleton != 0 {
		t.Fatalf("distant rod should retain its model with no bone data: %+v", peers)
	}
	sendHeld(held, true)
	second.presenceRod.request(proto.BuildRequestEnvelope(11, 17, 7, nil))
	second.presenceRod.request(proto.BuildRequestEnvelope(12, 17, 8, nil))
	second.presenceRod.response(proto.BuildResponseEnvelope(11, readyBody))
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].Rod != nil {
		t.Fatalf("already published rod remained visible after put: %+v", peers)
	}
	sendHeld(held, false)
	post(secondSecret, 10, http.StatusOK)
	{
		const ground = `{"id":51,"kind":"setRod","model":"old_spinrod","position":[8,1,3],"rotation":[0,0,0,1],"guid":"` + rodGUID + `"}`
		const mounted = `{"id":51,"kind":"setRod","model":"old_spinrod","position":[8,1.8,3],"rotation":[0,0,0,1],"guid":"` + rodGUID + `"}`
		placedPose := func(body string, entries ...string) string {
			return strings.TrimSuffix(body, "}") + `,"gearDetails":true,"objects":[` + strings.Join(entries, ",") + `]}`
		}
		publisher := pose(playerPresenceScene, 10, 0)
		observer := placedPose(valid)
		withSupports := func(body string) string {
			return strings.TrimSuffix(body, "}") + `,"groundRestDisplay":true}`
		}
		const rest = `,"groundRest":{"position":[7.5,0.8,3],"rotation":[0,0,0,1]}}`
		groundWithSupports := strings.TrimSuffix(ground, "}") + rest
		legacyGround := strings.Replace(placedPose(publisher, ground), `,"gearDetails":true`, "", 1)
		call(http.MethodPost, "https", secondSecret, legacyGround, http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, placedPose(publisher, groundWithSupports), http.StatusBadRequest)
		for _, invalid := range []string{
			strings.Replace(groundWithSupports, "[7.5,0.8,3]", "[50,0.8,3]", 1),
			strings.Replace(groundWithSupports, rest, strings.Replace(rest, "[0,0,0,1]", "[0,0,0,0]", 1), 1),
			`{"id":53,"kind":"rodPod","model":"rod_pod","position":[8,1,3],"rotation":[0,0,0,1]` + rest,
		} {
			call(http.MethodPost, "https", secondSecret, withSupports(placedPose(publisher, invalid)), http.StatusBadRequest)
		}
		call(http.MethodPost, "https", secondSecret, placedPose(publisher, ground, strings.Replace(mounted, `"id":51`, `"id":52`, 1)), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, observer, http.StatusOK)
		if len(objects) != 1 || objects[0].GUID != "" || objects[0].Position[1] != 1 || objects[0].OwnerUID != secondUID {
			t.Fatalf("expected one owned ground rod without the inventory GUID: %+v", objects)
		}
		post(firstSecret, 0, http.StatusOK)
		if len(objects) != 0 {
			t.Fatalf("old observer received a placed rod: %+v", objects)
		}
		call(http.MethodPost, "https", secondSecret, withSupports(placedPose(publisher, groundWithSupports)), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withSupports(observer), http.StatusOK)
		if len(objects) != 1 || objects[0].GroundRest == nil || objects[0].GroundRest.Position[0] != 7.5 || objects[0].GUID != "" {
			t.Fatalf("stock supports did not follow the authorized rod: %+v", objects)
		}
		call(http.MethodPost, "https", firstSecret, observer, http.StatusOK)
		if len(objects) != 1 || objects[0].GroundRest != nil {
			t.Fatalf("previous launcher should retain just the rod: %+v", objects)
		}
		withAttachments := func(body string) string {
			return strings.TrimSuffix(withSupports(body), "}") + `,"placedReelDisplay":true,"terminalDisplay":true}`
		}
		const attachments = `,"reel":{"model":"spin_5821","position":[0,0.15,0.28],"rotation":[0,0,0,1]},` +
			`"terminal":[{"kind":"feeder","model":"feeder_30027","position":[56,-4,3],"rotation":[0,0,0,1]}]}`
		groundRig := strings.TrimSuffix(groundWithSupports, "}") + attachments
		rackRig := strings.TrimSuffix(mounted, "}") + attachments
		call(http.MethodPost, "https", secondSecret, withSupports(placedPose(publisher, groundRig)), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, withAttachments(placedPose(publisher, groundRig)), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withAttachments(observer), http.StatusOK)
		if len(objects) != 1 || objects[0].Reel == nil || objects[0].Reel.Model != "spin_5821" ||
			len(objects[0].Terminal) != 1 || objects[0].GroundRest == nil || objects[0].GUID != "" {
			t.Fatalf("expected mounted reel/feeder and ground supports together: %+v", objects)
		}
		withLureBranches := func(body string) string {
			return strings.TrimSuffix(withAttachments(body), "}") + `,"lureBranchesDisplay":true}`
		}
		branchedGround := strings.Replace(groundRig, `"kind":"feeder","model":"feeder_30027",`,
			`"kind":"lure","model":"pilkerlures_2692","branches":[{"slot":"rootRing","position":[0,0,0],"rotation":[0,0,0,1]},`+
				`{"slot":"spoonPointBlade","position":[0.03,0,0],"rotation":[0,0,0,1]},`+
				`{"slot":"swivelConnector","position":[0.021,0,0],"rotation":[0,0,0,1]},`+
				`{"slot":"hookRing1","position":[0,-0.11,0],"rotation":[0,0,0,1]}],`, 1)
		call(http.MethodPost, "https", secondSecret, withLureBranches(placedPose(publisher, branchedGround)), http.StatusOK)
		for _, observerMode := range []struct {
			body string
			want int
		}{{withAttachments(observer), 0}, {withLureBranches(observer), 4}} {
			call(http.MethodPost, "https", firstSecret, observerMode.body, http.StatusOK)
			if len(objects) != 1 || len(objects[0].Terminal) != 1 || objects[0].Terminal[0].Model != "pilkerlures_2692" ||
				len(objects[0].Terminal[0].Branches) != observerMode.want {
				t.Fatalf("placed branch visibility did not retain the base lure: %s", lastSnapshot)
			}
		}
		call(http.MethodPost, "https", firstSecret, observer, http.StatusOK)
		if len(objects) != 1 || objects[0].Reel != nil || len(objects[0].Terminal) != 0 {
			t.Fatalf("old observer received placed attachments: %+v", objects)
		}
		call(http.MethodPost, "https", secondSecret, withAttachments(placedPose(publisher,
			strings.Replace(rackRig, "spin_5821", "spin_5820", 1))), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withAttachments(observer), http.StatusOK)
		if len(objects) != 1 || objects[0].Reel != nil || len(objects[0].Terminal) != 1 {
			t.Fatalf("an unmounted reel was visible, or the mounted feeder disappeared: %+v", objects)
		}
		call(http.MethodPost, "https", secondSecret, withAttachments(placedPose(publisher, rackRig)), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withAttachments(observer), http.StatusOK)
		if len(objects) != 1 || objects[0].ID != 51 || objects[0].Position[1] != 1.8 ||
			objects[0].GroundRest != nil || objects[0].Reel == nil {
			t.Fatalf("rod moved to rack did not keep its exact mounted pose: %+v", objects)
		}
		const secondRod = "320000000000000000000000000000d1"
		if err := db.InsertItem(t.Context(), &store.Item{GUID: secondRod, UID: secondUID, ItemID: "old_spinrod",
			NumericID: 10019, Container: "backpack", Qty: 1}); err != nil {
			t.Fatal(err)
		}
		withPlacedLines := func(body string) string {
			return strings.TrimSuffix(withAttachments(body), "}") + `,"placedLineDisplay":true,"fishingVisuals":true}`
		}
		const groundLine = `,"fishing":{"line":[[9,2,3],[33,0,3]],"belowFloat":[[33,0,3],[33,-1,3]]}}`
		const rackLine = `,"fishing":{"line":[[9,2.8,3],[35,-4,3]]}}`
		groundFishing := strings.TrimSuffix(groundRig, "}") + groundLine
		rackFishing := strings.TrimSuffix(strings.NewReplacer(rodGUID, secondRod, `"id":51`, `"id":52`).Replace(mounted), "}") + rackLine
		call(http.MethodPost, "https", secondSecret, withAttachments(placedPose(publisher, groundFishing)), http.StatusBadRequest)
		for _, invalid := range []string{
			strings.Replace(groundFishing, "[9,2,3]", "[37,2,3]", 1),
			strings.Replace(groundFishing, "[33,-1,3]", "[33,-53,3]", 1),
			strings.Replace(groundFishing, "fishing\":{", "fishing\":{\"fish\":{},", 1),
		} {
			call(http.MethodPost, "https", secondSecret, withPlacedLines(placedPose(publisher, invalid)), http.StatusBadRequest)
		}
		call(http.MethodPost, "https", secondSecret, withPlacedLines(placedPose(publisher, groundFishing, rackFishing)), http.StatusOK)
		checkPlacedLines := func(body string, groundEnd float64) {
			t.Helper()
			call(http.MethodPost, "https", firstSecret, withPlacedLines(body), http.StatusOK)
			if len(objects) != 2 || objects[0].ID != 51 || objects[0].Guide != "rings_test" ||
				objects[0].Fishing == nil || objects[0].Fishing.Line[1][0] != groundEnd ||
				len(objects[0].Fishing.BelowFloat) != 2 || objects[1].ID != 52 || objects[1].Fishing == nil ||
				objects[1].Fishing.Line[1][0] != 35 || len(objects[1].Fishing.BelowFloat) != 0 ||
				strings.Contains(lastSnapshot, rodGUID) || strings.Contains(lastSnapshot, secondRod) {
				t.Fatalf("placed lines did not follow their respective rods: %s", lastSnapshot)
			}
		}
		checkPlacedLines(observer, 33)
		call(http.MethodPost, "https", secondSecret, withPlacedLines(placedPose(publisher,
			strings.Replace(groundFishing, "[33,0,3]", "[34,0,3]", 1), rackFishing)), http.StatusOK)
		checkPlacedLines(observer, 34)

		detailedRackPoints := make([][]float64, playerPresenceMaxLinePoints)
		for i := range detailedRackPoints {
			detailedRackPoints[i] = []float64{float64(9 + i), float64(i % 3), 3}
		}
		wire, err := json.Marshal(detailedRackPoints)
		if err != nil {
			t.Fatal(err)
		}
		detailedRack := strings.Replace(rackFishing, "[[9,2.8,3],[35,-4,3]]", string(wire), 1)
		withDetail := func(body string) string {
			return strings.TrimSuffix(body, "}") + `,"detailedFishingLines":true}`
		}
		call(http.MethodPost, "https", secondSecret, withPlacedLines(placedPose(publisher, detailedRack)), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret, withDetail(withPlacedLines(placedPose(publisher, detailedRack))), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withPlacedLines(observer), http.StatusOK)
		if len(objects) != 1 || objects[0].Fishing == nil || len(objects[0].Fishing.Line) > playerPresenceLegacyLinePoints ||
			objects[0].Fishing.Line[0][0] != 9 {
			t.Fatalf("legacy observer did not receive the adapted mounted line: %s", lastSnapshot)
		}
		call(http.MethodPost, "https", firstSecret, withDetail(withPlacedLines(observer)), http.StatusOK)
		if len(objects) != 1 || objects[0].Fishing == nil || len(objects[0].Fishing.Line) != playerPresenceMaxLinePoints {
			t.Fatalf("modern observer did not receive the detailed mounted line: %s", lastSnapshot)
		}
		withBottomLeader := func(body string) string {
			return strings.TrimSuffix(withPlacedLines(body), "}") + `,"bottomLeaderDisplay":true}`
		}
		placedLeader := func(object string, start int) string {
			return strings.TrimSuffix(object, "}}") + fmt.Sprintf(`,"bottomLeader":[[%d,0,3],[%d,-1.5,3]]}}`, start, start)
		}
		call(http.MethodPost, "https", secondSecret, withPlacedLines(placedPose(publisher, placedLeader(groundFishing, 33))), http.StatusBadRequest)
		call(http.MethodPost, "https", secondSecret,
			withBottomLeader(placedPose(publisher, placedLeader(groundFishing, 33), placedLeader(rackFishing, 35))), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withBottomLeader(observer), http.StatusOK)
		if len(objects) != 2 || objects[0].Fishing == nil || len(objects[0].Fishing.BottomLeader) != 2 ||
			objects[1].Fishing == nil || len(objects[1].Fishing.BottomLeader) != 0 {
			t.Fatalf("placed bottom leader did not follow only the rod with mounted bottom tackle: %s", lastSnapshot)
		}
		checkPlacedLines(observer, 33)
		if len(objects[0].Fishing.BottomLeader) != 0 {
			t.Fatalf("old placed-line observer received bottom leader: %s", lastSnapshot)
		}
		call(http.MethodPost, "https", firstSecret, withAttachments(observer), http.StatusOK)
		if len(objects) != 2 || objects[0].Fishing != nil || objects[1].Fishing != nil {
			t.Fatalf("older observer received placed lines: %s", lastSnapshot)
		}
		call(http.MethodPost, "https", firstSecret, withPlacedLines(placedPose(pose(playerPresenceScene, -65, 0))), http.StatusOK)
		if len(objects) != 2 || objects[0].Fishing != nil || objects[1].Fishing != nil {
			t.Fatalf("distant observer should retain the rods only: %s", lastSnapshot)
		}
		call(http.MethodPost, "https", secondSecret, withPlacedLines(placedPose(publisher, rackFishing)), http.StatusOK)
		call(http.MethodPost, "https", firstSecret, withPlacedLines(observer), http.StatusOK)
		if len(objects) != 1 || objects[0].ID != 52 || objects[0].Fishing == nil {
			t.Fatalf("picking up one rod also removed the other line: %s", lastSnapshot)
		}
		call(http.MethodPost, "https", firstSecret, withSupports(placedPose(valid, groundWithSupports)), http.StatusOK)
		call(http.MethodPost, "https", secondSecret, placedPose(publisher), http.StatusOK)
		if len(objects) != 0 {
			t.Fatalf("another player's rod was accepted: %+v", objects)
		}
		call(http.MethodPost, "https", firstSecret, observer, http.StatusOK)
		if len(objects) != 0 {
			t.Fatalf("picked-up rod remained visible: %+v", objects)
		}
	}
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].Animation != nil {
		t.Fatalf("position-only update retained a previous animation: %+v", peers)
	}
	if _, peers := post(firstSecret, 500, http.StatusOK); len(peers) != 0 {
		t.Fatalf("distant player was visible: %+v", peers)
	}
	{
		const rack = `{"id":1,"kind":"rodPod","model":"rod_pod","position":[5,2,3],"rotation":[0,0,0,1]}`
		const boat = `{"id":2,"kind":"boat","model":"wood_boat_rent","position":[11,2,3],"rotation":[0,0,0,1]}`
		publish := func(x int, entries ...string) {
			t.Helper()
			body := strings.Replace(pose(playerPresenceScene, x, 0), "}", `,"objects":[`+strings.Join(entries, ",")+`]}`, 1)
			call(http.MethodPost, "https", secondSecret, body, http.StatusOK)
			if len(objects) != 0 {
				t.Fatalf("sender received own objects: %+v", objects)
			}
		}
		publish(10, rack, boat)
		post(firstSecret, 0, http.StatusOK)
		if len(objects) != 0 {
			t.Fatalf("unowned objects were visible: %+v", objects)
		}
		if err := db.InsertItem(t.Context(), &store.Item{GUID: "32000000000000000000000000000020", UID: secondUID,
			ItemID: "rod_pod", Container: "backpack", Qty: 1, Durability: 1}); err != nil {
			t.Fatal(err)
		}
		publish(500, rack, strings.Replace(rack, `"id":1`, `"id":3`, 1))
		_, peers := post(firstSecret, 0, http.StatusOK)
		if len(peers) != 0 || len(objects) != 1 || objects[0].OwnerUID != secondUID || objects[0].ID != 1 || objects[0].Position[0] != 5 {
			t.Fatalf("nearby rack was not bound to the owning player's inventory: %+v %+v", peers, objects)
		}
		publish(500)
		post(firstSecret, 0, http.StatusOK)
		if len(objects) != 0 {
			t.Fatalf("removed rack was still visible: %+v", objects)
		}

		permit := wiregen.MustMakeObj("bplepbfgpmk", map[int]*proto.Value{9: proto.U64(uint64(proto.UnixToFiletime(now.Add(time.Minute).Unix())))})
		permitBody, err := proto.EncodeValue(permit, wiregen.Table())
		if err != nil {
			t.Fatal(err)
		}
		second.presenceBoat.request(proto.BuildRequestEnvelope(20, 3, 7, nil))
		second.presenceBoat.response(proto.BuildResponseEnvelope(19, permitBody))
		second.presenceBoat.request(proto.BuildRequestEnvelope(21, 3, 10, []byte{0x0e}))
		publish(10, boat)
		if aboard {
			t.Fatal("recognized boarding without a matching permit response")
		}
		second.presenceBoat.response(proto.BuildResponseEnvelope(20, permitBody))
		publish(10, boat)
		if !aboard {
			t.Fatal("did not acknowledge boarding with a valid permit")
		}
		_, peers = post(firstSecret, 0, http.StatusOK)
		if len(objects) != 1 || objects[0].OwnerUID != secondUID || objects[0].Kind != "boat" || len(peers) != 1 || !peers[0].Aboard {
			t.Fatalf("occupied boat or passenger status was missing: %+v %+v", objects, peers)
		}
		second.presenceBoat.request(proto.BuildRequestEnvelope(22, 3, 10, []byte{0x0f}))
		_, peers = post(firstSecret, 0, http.StatusOK)
		if len(objects) != 0 || len(peers) != 1 || peers[0].Aboard {
			t.Fatalf("boat or passenger status remained after disembarking: %+v %+v", objects, peers)
		}
	}
	const river = "level_002_kirzah_river"
	second.presenceBoat.boarded, second.presenceBoat.until = true, now.Add(time.Minute).Unix()
	setLocation(secondUID, river, "lvl2_01")
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 0 {
		t.Fatalf("player who left was still visible: %+v", peers)
	}
	post(secondSecret, 10, http.StatusConflict)
	if login.playerPresence.rentalStatus(second, playerPresenceLevel, now) {
		t.Fatal("the rental boat was still active after leaving the lake")
	}
	call(http.MethodPost, "https", secondSecret, pose(river, 10, 0), http.StatusOK, river)
	catalog, err := os.ReadFile("../gameserver/assets/map_defs.json")
	if err != nil {
		t.Fatal(err)
	}
	var public struct{ Maps map[string]json.RawMessage }
	if err := json.Unmarshal(catalog, &public); err != nil || len(public.Maps) == 0 {
		t.Fatalf("could not read public map catalog: %v", err)
	}
	for level := range public.Maps {
		if level == store.GiftPondLevel {
			continue // Tested below with per-player paid access.
		}
		setLocation(firstUID, level, "")
		setLocation(secondUID, level, "")
		call(http.MethodPost, "https", secondSecret, pose(level, 10, 0), http.StatusOK, level, "1")
		if _, peers := call(http.MethodPost, "https", firstSecret, pose(level, 0, 0), http.StatusOK, level, "1"); len(peers) != 1 || peers[0].UID != secondUID {
			t.Fatalf("players in %s did not share presence: %+v", level, peers)
		}
	}
	setLocation(firstUID, store.GiftPondLevel, store.GiftPondLevel)
	setLocation(secondUID, store.GiftPondLevel, store.GiftPondLevel)
	pondPose := func(secret string, x int, status int) []presencePeer {
		_, peers := call(http.MethodPost, "https", secret, pose(store.GiftPondLevel, x, 0), status, store.GiftPondLevel)
		return peers
	}
	pondPose(firstSecret, 0, http.StatusConflict)
	for idx, uid := range []int64{firstUID, secondUID} {
		start := now.Add(time.Duration(idx) * time.Minute).Unix()
		if err := db.UpsertTripState(t.Context(), store.TripState{UID: uid, Place: store.GiftPondLevel,
			LastConsumeTS: float64(start), RemainingSec: store.GiftPondDurationSeconds, Purchases: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO place_access(uid,place,kind,ts) VALUES(?,?,'trip',?)`, uid, store.GiftPondLevel, start); err != nil {
			t.Fatal(err)
		}
	}
	pondPose(firstSecret, 0, http.StatusOK)
	if peers := pondPose(secondSecret, 10, http.StatusOK); len(peers) != 1 || peers[0].UID != firstUID {
		t.Fatalf("gift pond players did not share a scene: %+v", peers)
	}
	if _, err := db.SQL.Exec(`UPDATE trip_state SET last_consume_ts=? WHERE uid=? AND place=?`,
		now.Unix()-store.GiftPondDurationSeconds, firstUID, store.GiftPondLevel); err != nil {
		t.Fatal(err)
	}
	pondPose(firstSecret, 0, http.StatusConflict)
	if peers := pondPose(secondSecret, 10, http.StatusOK); len(peers) != 0 {
		t.Fatalf("expired gift pond player was still visible: %+v", peers)
	}
	setLocation(firstUID, playerPresenceNorthSea, "")
	call(http.MethodPost, "https", firstSecret, pose(playerPresenceNorthSea, 0, 0), http.StatusConflict, playerPresenceNorthSea)
	const privateHouse = "level_012_north_sea_house"
	setLocation(firstUID, privateHouse, "")
	call(http.MethodPost, "https", firstSecret, pose(privateHouse, 0, 0), http.StatusConflict, privateHouse, "1")
	setLocation(firstUID, playerPresenceLevel, playerPresenceScene)
	setLocation(secondUID, river, "lvl2_01")
	const lakeWithoutSubscene = "level_003_viiveri_lake"
	login.cfg.PlayerPresenceMaps = []string{playerPresenceLevel, river, lakeWithoutSubscene}
	login.SetPresenceRealtime(realtime, nil)
	login.playerPresence.now = func() time.Time { return now }
	post(firstSecret, 0, http.StatusOK)
	if _, peers := call(http.MethodPost, "https", secondSecret, pose(river, 10, 0), http.StatusOK, river); len(peers) != 0 {
		t.Fatalf("different levels shared world coordinates: %+v", peers)
	}
	setLocation(firstUID, river, "different_river_scene")
	if _, peers := call(http.MethodPost, "https", firstSecret, pose(river, 0, 0), http.StatusOK, river); len(peers) != 0 {
		t.Fatalf("different scenes in a level shared world coordinates: %+v", peers)
	}
	setLocation(firstUID, river, "lvl2_01")
	if _, peers := call(http.MethodPost, "https", firstSecret, pose(river, 0, 0), http.StatusOK, river); len(peers) != 1 || peers[0].UID != secondUID {
		t.Fatalf("same-scene peer on the second level was missing: %+v", peers)
	}
	call(http.MethodPost, "https", firstSecret, pose("loc1_01", 0, 0), http.StatusConflict, playerPresenceLevel)
	setLocation(firstUID, lakeWithoutSubscene, "")
	setLocation(secondUID, lakeWithoutSubscene, "")
	call(http.MethodPost, "https", firstSecret, pose(lakeWithoutSubscene, 0, 0), http.StatusOK, lakeWithoutSubscene)
	if _, peers := call(http.MethodPost, "https", secondSecret, pose(lakeWithoutSubscene, 10, 0), http.StatusOK, lakeWithoutSubscene); len(peers) != 1 || peers[0].UID != firstUID {
		t.Fatalf("same public waterway without a subscene should use its level scope: %+v", peers)
	}
	{
		login.cfg.PlayerPresenceMaps = nil
		login.SetPresenceRealtime(realtime, nil)
		login.playerPresence.now = func() time.Time { return now }
		const carpLake = "level_014_carp_lake"
		const pond = "level_019_american_pond"
		publishVehicle := func(level, model, stance string, x int, want int) {
			t.Helper()
			body := strings.TrimSuffix(pose(level, 10, 0), "}") + `,"vehicleDisplay":true,"objects":[` +
				fmt.Sprintf(`{"id":72,"kind":"vehicle","model":%q,"stance":%q,"position":[%d,2,3],"rotation":[0,0,0,1]}]}`, model, stance, x)
			call(http.MethodPost, "https", secondSecret, body, want, level, "1")
		}
		checkVehicle := func(level, model, stance string, modern bool) {
			t.Helper()
			body := pose(level, 0, 0)
			if modern {
				body = strings.TrimSuffix(body, "}") + `,"vehicleDisplay":true}`
			}
			_, peers := call(http.MethodPost, "https", firstSecret, body, http.StatusOK, level, "1")
			if len(peers) != 1 || peers[0].VehicleStance != stance || peers[0].Aboard != (stance != "") {
				t.Fatalf("wrong rider status in %s: %+v", level, peers)
			}
			if model == "" && len(objects) != 0 || model != "" && (len(objects) != 1 || objects[0].Model != model || objects[0].Stance != stance) {
				t.Fatalf("wrong vehicle in %s: %+v", level, objects)
			}
		}
		for _, tc := range []struct{ level, model, other string }{
			{carpLake, "quad_new", "pickup"}, {pond, "pickup", "quad_new"},
		} {
			setLocation(firstUID, tc.level, "")
			setLocation(secondUID, tc.level, "")
			publishVehicle(tc.level, tc.model, "driving", 10, http.StatusOK)
			checkVehicle(tc.level, tc.model, "driving", true)
			checkVehicle(tc.level, "", "", false)
			publishVehicle(tc.level, tc.other, "driving", 10, http.StatusOK)
			checkVehicle(tc.level, "", "", true)
			publishVehicle(tc.level, tc.model, "driving", 50, http.StatusOK)
			checkVehicle(tc.level, "", "", true)
			publishVehicle(tc.level, tc.model, "wheel", 10, http.StatusBadRequest)
		}
		// f5 is the numeric ticket definition in the original 3/7 reply.
		const norwayTicket = 40001
		login.playerPresence.boatTicketLevels[norwayTicket] = playerPresenceNorthSea
		second.presenceBoat.request(proto.BuildRequestEnvelope(71, 3, 7, nil))
		permit := wiregen.MustMakeObj("bplepbfgpmk", map[int]*proto.Value{5: proto.U32(norwayTicket), 9: proto.U64(uint64(proto.UnixToFiletime(now.Add(time.Minute).Unix())))})
		permitBody, err := proto.EncodeValue(permit, wiregen.Table())
		if err != nil {
			t.Fatal(err)
		}
		second.presenceBoat.response(proto.BuildResponseEnvelope(71, permitBody))
		second.presenceBoat.request(proto.BuildRequestEnvelope(73, 3, 10, []byte{0x0e}))
		setLocation(firstUID, playerPresenceNorthSea, "")
		setLocation(secondUID, playerPresenceNorthSea, "")
		publishVehicle(playerPresenceNorthSea, "sb_tour25_ticket", "wheel", 11, http.StatusOK)
		checkVehicle(playerPresenceNorthSea, "sb_tour25_ticket", "wheel", true)
		const toolFlags = `,"toolDisplay":true,"handGearDisplay":true`
		const seaHull = `,"objects":[{"id":72,"kind":"vehicle","model":"sb_tour25_ticket","stance":"standing","position":[11,2,3],"rotation":[0,0,0,1]}]`
		const unknownGUID = "46000000000000000000000000000079"
		publishRentalTool := func(level, model, guid, objects string, want int) {
			t.Helper()
			body := strings.TrimSuffix(pose(level, 10, 0), "}") + toolFlags + `,"vehicleDisplay":true` +
				fmt.Sprintf(`,"tool":{"model":%q,"guid":%q,"hand":"left","position":[0.07,0,-2.004],"rotation":[0,0,0,1]}`, model, guid) +
				objects + "}"
			call(http.MethodPost, "https", secondSecret, body, want, level, "1")
		}
		checkRentalTool := func(level string, expected bool) {
			t.Helper()
			body := strings.TrimSuffix(pose(level, 0, 0), "}") + toolFlags + `,"vehicleDisplay":true}`
			_, peers := call(http.MethodPost, "https", firstSecret, body, http.StatusOK, level, "1")
			if len(peers) != 1 || (peers[0].Tool != nil) != expected || strings.Contains(lastSnapshot, unknownGUID) {
				t.Fatalf("wrong rental gaff visibility or leaked GUID: %s", lastSnapshot)
			}
			if expected && (peers[0].Tool.Model != presenceSeaGaffModel || peers[0].Tool.Position[2] != -2.004) {
				t.Fatalf("wrong native rental gaff pose: %+v", peers[0].Tool)
			}
		}
		for _, guid := range []string{"", unknownGUID} {
			publishRentalTool(playerPresenceNorthSea, presenceSeaGaffModel, guid, seaHull, http.StatusOK)
			checkRentalTool(playerPresenceNorthSea, true)
		}
		publishRentalTool(playerPresenceNorthSea, "ef_land_net_3m", unknownGUID, seaHull, http.StatusOK)
		checkRentalTool(playerPresenceNorthSea, false)
		publishRentalTool(playerPresenceNorthSea, presenceSeaGaffModel, "", "", http.StatusOK)
		checkRentalTool(playerPresenceNorthSea, false)
		publishRentalTool(playerPresenceNorthSea, presenceSeaGaffModel, "", strings.Replace(seaHull, "[11,2,3]", "[50,2,3]", 1), http.StatusOK)
		checkRentalTool(playerPresenceNorthSea, false)
		publishRentalTool(playerPresenceNorthSea, presenceSeaGaffModel, "", seaHull, http.StatusOK)
		checkRentalTool(playerPresenceNorthSea, true)
		second.presenceBoat.request(proto.BuildRequestEnvelope(74, 3, 10, []byte{0x0f}))
		checkVehicle(playerPresenceNorthSea, "", "", true)
		checkRentalTool(playerPresenceNorthSea, false)
		publishRentalTool(playerPresenceNorthSea, presenceSeaGaffModel, "", seaHull, http.StatusOK)
		checkRentalTool(playerPresenceNorthSea, false)
		second.presenceBoat.request(proto.BuildRequestEnvelope(75, 3, 10, []byte{0x0e}))
		setLocation(firstUID, pond, "")
		setLocation(secondUID, pond, "")
		publishRentalTool(pond, presenceSeaGaffModel, "", seaHull, http.StatusOK)
		checkRentalTool(pond, false)
		publishVehicle(pond, "us_boat_01", "wheel", 10, http.StatusOK)
		checkVehicle(pond, "", "", true)
		if _, err := db.SQL.ExecContext(t.Context(), "UPDATE profile SET name=? WHERE uid=?", "湖畔钓友", secondUID); err != nil {
			t.Fatal(err)
		}
		if _, peers := call(http.MethodPost, "https", firstSecret, pose(pond, 0, 0), http.StatusOK, pond); len(peers) != 1 || peers[0].Name != "湖畔钓友" {
			t.Fatalf("observer did not receive current authenticated nickname: %+v", peers)
		}
	}
	setLocation(firstUID, playerPresenceLevel, playerPresenceScene)
	setLocation(secondUID, playerPresenceLevel, playerPresenceScene)
	post(secondSecret, 10, http.StatusOK)
	second.closed.Store(true)
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 0 {
		t.Fatalf("disconnected player was still visible: %+v", peers)
	}
	post(secondSecret, 10, http.StatusConflict)
	addSocket(12, secondUID, "second-token")
	post(secondSecret, 20, http.StatusOK)
	now = now.Add(playerPresenceTTL)
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 0 {
		t.Fatalf("stale pose was still visible: %+v", peers)
	}
	if err := db.SaveGameStoreSession(t.Context(), strings.Repeat("d", 64), "second-new", "second-new-short", secondUID, now.Unix()); err != nil {
		t.Fatal(err)
	}
	post(secondSecret, 20, http.StatusUnauthorized)
	post(strings.Repeat("d", 64), 20, http.StatusConflict)
	addSocket(13, secondUID, "second-new-short")
	post(strings.Repeat("d", 64), 30, http.StatusOK)
	if _, peers := post(firstSecret, 0, http.StatusOK); len(peers) != 1 || peers[0].UID != secondUID || peers[0].X != 30 {
		t.Fatalf("unexpected reconnect snapshot: %+v", peers)
	}
	// A different connection using the same token takes ownership even before
	// the old socket has been marked closed.
	addSocket(14, firstUID, first.token)
	if _, peers := post(strings.Repeat("d", 64), 30, http.StatusOK); len(peers) != 0 {
		t.Fatalf("old connection's pose survived takeover: %+v", peers)
	}
}

func BenchmarkPlayerPresencePublish(b *testing.B) {
	for _, population := range []int{50, 500, 5000} {
		b.Run(fmt.Sprint(population), func(b *testing.B) {
			realtime := &RealtimeServer{owners: make(map[string]uint64)}
			p := &playerPresence{realtime: realtime, spatial: newPresenceSpatial()}
			now := time.Now()
			scope := presenceScope{playerPresenceLevel, playerPresenceScene}
			var observer *clientSession
			var observerPose presencePeer
			for i := range population {
				uid := int64(i + 1)
				session := &clientSession{id: uint64(uid), userid: uid, token: fmt.Sprint(uid)}
				realtime.sids.Store(session.id, session)
				realtime.claimOwnership(session.token, session.id)
				// Well-distributed outdoor players with one nearby peer per row.
				pose := presencePeer{UID: uid, X: float64((i/2)%40*240 + i%2*20), Z: float64(i / 80 * 240)}
				p.spatial.store(presenceSample{session: session, seen: now, pose: pose, scope: scope})
				if i == 0 {
					observer, observerPose = session, pose
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				candidates, ok := p.publish(observer, scope, observerPose, now)
				if !ok || len(candidates) != 1 {
					b.Fatal("expected one nearby peer")
				}
			}
		})
	}
}

func BenchmarkPlayerPresenceCrowd(b *testing.B) {
	const population = 64
	db, err := store.Open(filepath.Join(b.TempDir(), "presence.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	realtime := &RealtimeServer{cfg: config.Gateway{PlayerPresence: true}, owners: make(map[string]uint64)}
	p := &playerPresence{db: db, realtime: realtime, levels: map[string]bool{playerPresenceLevel: true}, now: func() time.Time { return now }, spatial: newPresenceSpatial()}
	scope := presenceScope{playerPresenceLevel, playerPresenceScene}
	var secrets [population]string
	for i := range population {
		name, token := fmt.Sprintf("crowd_%d", i), fmt.Sprintf("local-token-%d", i)
		account, err := db.CreateAccountWithGameCredential(b.Context(), name, "unused", "unused")
		if err != nil {
			b.Fatal(err)
		}
		uid := account.Userid
		if err := db.SetPlayerLocation(b.Context(), uid, scope.level, scope.scene, 0); err != nil {
			b.Fatal(err)
		}
		secrets[i] = fmt.Sprintf("%064x", uid)
		if err := db.SaveGameStoreSession(b.Context(), secrets[i], token, token+"-short", uid, now.Unix()); err != nil {
			b.Fatal(err)
		}
		session := &clientSession{id: uint64(uid), userid: uid, token: token}
		realtime.sids.Store(session.id, session)
		realtime.claimOwnership(token, session.id)
		p.spatial.store(presenceSample{session: session, seen: now, pose: presencePeer{UID: uid, Name: name, X: float64(i)}, scope: scope})
	}
	const body = `{"scene":"loc1_01","x":10,"y":2,"z":3,"yaw":45}`
	var requests, bytes atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			i := requests.Add(1) % population
			r := httptest.NewRequest(http.MethodPost, "https://api.rf4game.ru"+playerPresencePath, strings.NewReader(body))
			r.Header.Set(store.GameStoreSessionHeader, secrets[i])
			w := httptest.NewRecorder()
			p.serve(w, r)
			if w.Code != http.StatusOK {
				b.Errorf("unexpected HTTP response: %d %s", w.Code, w.Body.String())
				return
			}
			bytes.Add(int64(w.Body.Len()))
		}
	})
	b.ReportMetric(float64(bytes.Load())/float64(requests.Load()), "snapshot-B/op")
}
