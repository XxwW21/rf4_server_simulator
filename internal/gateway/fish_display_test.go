package gateway

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

func TestFishDisplayStaminaIsNotSharedBetweenHooks(t *testing.T) {
	var state presenceFishState
	rod := proto.Guid(presenceTestRod)
	for _, guid := range []string{presenceTestFish, presenceTestOtherFish} {
		presenceFishTestPush(t, &state, presenceTestRod, guid, "a.sleeper", "", .7)
		state.request(presenceFishTestRequest(t, 3, 14, 11, 1, rod, proto.Guid(guid), wiregen.MustMakeObj("ogcmpcbkgep", nil)))
	}
	read := func(value float32) {
		load := wiregen.MustMakeObj("cdhlhfejmai", map[int]*proto.Value{4: proto.F32(value)})
		state.request(presenceFishTestRequest(t, 4, 14, 8, 1, rod, load, proto.U32(0)))
	}
	read(.42)
	read(float32(math.NaN()))
	if main, extra := state.fish[presenceTestFish], state.fish[presenceTestOtherFish]; main.stamina != 42 ||
		main.staminaAt.IsZero() || !extra.staminaAt.IsZero() {
		t.Fatalf("stamina came from an invalid frame or was copied across hooks: %+v, %+v", main, extra)
	}
	state.response(presenceFishTestRequest(t, 5, 14, 15, 1, rod, proto.Guid(presenceTestFish)))
	read(.25)
	if extra := state.fish[presenceTestOtherFish]; !extra.staminaAt.IsZero() {
		t.Fatalf("leftover hook inherited the former main fish's stamina: %+v", extra)
	}
}

func TestFishDisplayMembershipAndMultipleRods(t *testing.T) {
	db := openGateTestDB(t)
	login, _ := newLoginGateTestServerWithNative(t, db, true, true)
	rt := &RealtimeServer{cfg: config.Gateway{NativeGameLogin: true}, owners: make(map[string]uint64)}
	login.SetPresenceRealtime(rt, nil)
	now := time.Now().Unix()
	add := func(sid uint64, player, secret, token string) *clientSession {
		t.Helper()
		account, err := db.CreateAccountWithGameCredential(t.Context(), player, "unused", "unused")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SaveGameStoreSession(t.Context(), secret, token, token+"-short", account.Userid, now); err != nil {
			t.Fatal(err)
		}
		session := &clientSession{id: sid, userid: account.Userid, token: token + "-short"}
		rt.sids.Store(sid, session)
		rt.claimOwnership(session.token, sid)
		return session
	}
	secret, otherSecret := strings.Repeat("a", 64), strings.Repeat("b", 64)
	self := add(1, "fishdisplayfirst", secret, "fish-display-first")
	other := add(2, "fishdisplaysecond", otherSecret, "fish-display-second")
	foreignRod := strings.Repeat("8", 32)
	if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO item(guid,uid,item_id,wire_class) VALUES(?,?,?,'cnolibojkao')`, foreignRod, other.userid, "其他玩家的竿"); err != nil {
		t.Fatal(err)
	}
	self.presenceRod.guid = presenceTestRod
	for index, rod := range []string{presenceTestRod, presenceTestOtherRod} {
		name := []string{"海钓竿", "底钓竿"}[index]
		if _, err := db.SQL.ExecContext(t.Context(), `INSERT INTO item(guid,uid,item_id,wire_class) VALUES(?,?,?,'cnolibojkao')`, rod, self.userid, name); err != nil {
			t.Fatal(err)
		}
		if err := db.BindShortcut(t.Context(), self.userid, int64(index+1), rod); err != nil {
			t.Fatal(err)
		}
	}
	membership := func(uid, kind, expires int64) {
		t.Helper()
		if _, err := db.SQL.ExecContext(t.Context(), `UPDATE profile SET membership=?,membership_exp=? WHERE uid=?`, kind, expires, uid); err != nil {
			t.Fatal(err)
		}
	}
	fetch := func(scheme, method, key string, status int, deployed ...string) []fishDisplayRod {
		t.Helper()
		req := httptest.NewRequest(method, scheme+"://rf4.test"+fishDisplayPath+"?uid=1", nil)
		query := req.URL.Query()
		for _, sample := range deployed {
			query.Add("deployed", sample)
		}
		req.URL.RawQuery = query.Encode()
		req.Header.Set(store.GameStoreSessionHeader, key)
		w := httptest.NewRecorder()
		login.handler.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body.String())
		}
		if status != http.StatusOK {
			if strings.Contains(w.Body.String(), "weightG") || strings.Contains(w.Body.String(), "rods") {
				t.Fatalf("failed authorization leaked fish: %s", w.Body.String())
			}
			return nil
		}
		if strings.Contains(w.Body.String(), "海钓竿") || strings.Contains(w.Body.String(), "底钓竿") {
			t.Fatalf("fish display returned equipment names: %s", w.Body.String())
		}
		var body struct{ Rods []fishDisplayRod }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Rods == nil {
			t.Fatalf("invalid snapshot: %s (%v)", w.Body.String(), err)
		}
		return body.Rods
	}
	get := func(key string, status int) []fishDisplayRod { return fetch("https", http.MethodGet, key, status) }
	fetch("https", http.MethodPost, secret, http.StatusMethodNotAllowed)
	fetch("http", http.MethodGet, secret, http.StatusUnauthorized)
	get(strings.Repeat("c", 64), http.StatusUnauthorized)
	get(secret, http.StatusForbidden)
	membership(self.userid, 1, now+3600)
	membership(other.userid, 2, 0)
	if rods := get(secret, http.StatusOK); len(rods) != 1 || rods[0].State != "idle" || rods[0].Slot != 1 {
		t.Fatalf("only the held rod should show before casting: %+v", rods)
	}
	getDeployed := func(guids ...string) []fishDisplayRod {
		return fetch("https", http.MethodGet, secret, http.StatusOK, strings.Join(guids, ","))
	}
	if rods := getDeployed(presenceTestRod, presenceTestOtherRod, presenceTestRod, foreignRod); len(rods) != 2 ||
		rods[0].Slot != 1 || !rods[0].Held || rods[0].State != "idle" ||
		rods[1].Slot != 2 || rods[1].Held || rods[1].State != "idle" {
		t.Fatalf("all deployed owned rods should show once, including uncast placed rods: %+v", rods)
	}
	fetch("https", http.MethodGet, secret, http.StatusBadRequest, "not-a-guid")
	fetch("https", http.MethodGet, secret, http.StatusBadRequest, presenceTestRod, presenceTestOtherRod)
	fetch("https", http.MethodGet, secret, http.StatusBadRequest, strings.Repeat(presenceTestRod+",", fishDisplayMaxDeployed)+presenceTestOtherRod)
	cast := func(call uint32, rod string) {
		t.Helper()
		self.presenceFish.request(presenceFishTestRequest(t, call, 14, 2, 0, proto.Guid(rod)))
		self.presenceFish.response(proto.BuildResponseEnvelope(call, presenceFishTestBody(t, wiregen.MustMakeObj("dlbahppbdad", nil))))
	}
	cast(1, presenceTestRod)
	if rods := get(secret, http.StatusOK); len(rods) != 1 || rods[0].State != "waiting" || rods[0].Slot != 1 {
		t.Fatalf("unused shortcut rod should stay hidden: %+v", rods)
	}
	cast(2, presenceTestOtherRod)
	if rods := get(secret, http.StatusOK); rods[0].State != "waiting" || rods[1].State != "waiting" {
		t.Fatalf("both casts should be waiting: %+v", rods)
	}
	push := func(rod, guid, species string, grams, grade uint32) {
		t.Helper()
		value := wiregen.MustMakeObj("fgogccpglhb", map[int]*proto.Value{
			0: proto.Guid(guid), 1: proto.StrVal(species), 2: proto.U32(grade), 3: proto.F32(0.75), 4: proto.U32(grams), 23: proto.Guid(guid),
		})
		self.presenceFish.response(presenceFishTestRequest(t, 3, 14, 14, 1, proto.Guid(rod), value))
	}
	push(presenceTestRod, presenceTestFish, "a.sleeper", 1234, 3)
	push(presenceTestOtherRod, presenceTestOtherFish, "c.roach", 567, 4)
	presenceFishTestReport(t, &self.presenceFish, presenceTestRod, presenceTestFish, 6)
	if rods := get(secret, http.StatusOK); rods[0].Fish[0] != (fishDisplayCatch{State: "bite"}) {
		t.Fatalf("accepting the fish entity revealed an unhooked fish: %+v", rods)
	}
	seaHook := wiregen.MustMakeObj("agedjipcnpe", map[int]*proto.Value{
		1: proto.Guid(presenceTestFish), 9: proto.U32(22016),
	})
	mounted := presenceFishTestBody(t, proto.Args(proto.S("61"), seaHook))
	self.presenceFish.response(proto.BuildRequestEnvelope(3, 4, 22, append(mounted, 1)))
	rods := get(secret, http.StatusOK)
	if len(rods) != 2 || len(rods[0].Fish) != 1 || len(rods[1].Fish) != 1 ||
		rods[0].Fish[0] != (fishDisplayCatch{State: "hooked", Name: "葛氏鲈塘鳢", WeightG: 1234, Grade: 3}) ||
		rods[1].Fish[0] != (fishDisplayCatch{State: "bite"}) {
		t.Fatalf("wrong per-rod snapshot: %+v", rods)
	}
	load := wiregen.MustMakeObj("cdhlhfejmai", map[int]*proto.Value{4: proto.F32(.624), 5: proto.F32(3.5)})
	for _, rod := range []string{presenceTestRod, presenceTestOtherRod} {
		self.presenceFish.request(presenceFishTestRequest(t, 4, 14, 8, 1, proto.Guid(rod), load, proto.U32(0)))
	}
	if rods := get(secret, http.StatusOK); rods[0].Fish[0].Stamina == nil || *rods[0].Fish[0].Stamina != 62 || rods[1].Fish[0].Stamina != nil {
		t.Fatalf("stamina did not match the hooked rod: %+v", rods)
	}
	if rods := getDeployed(presenceTestOtherRod); len(rods) != 1 || rods[0].Slot != 2 || rods[0].State != "waiting" {
		t.Fatalf("stowing one rod should remove its row despite its active fight: %+v", rods)
	}
	if rods := getDeployed(); len(rods) != 0 {
		t.Fatalf("no rows should remain after stowing all rods: %+v", rods)
	}
	stale, err := fishDisplayRods(t.Context(), db, self, time.Now().Add(7*time.Second), nil)
	if err != nil || stale[0].Fish[0].Stamina != nil {
		t.Fatalf("stale telemetry still displayed: %+v, %v", stale, err)
	}
	if rods := get(otherSecret, http.StatusOK); len(rods) != 0 {
		t.Fatalf("other account saw another player's rods: %+v", rods)
	}
	self.presenceFish.response(presenceFishTestRequest(t, 4, 14, 15, 1, proto.Guid(presenceTestRod), proto.Guid(presenceTestFish)))
	if rods := get(secret, http.StatusOK); len(rods[0].Fish) != 0 || len(rods[1].Fish) != 1 {
		t.Fatalf("veto cleared the wrong rod: %+v", rods)
	}
	strike := wiregen.MustMakeObj("ogcmpcbkgep", nil)
	self.presenceFish.request(presenceFishTestRequest(t, 5, 14, 11, 1, proto.Guid(presenceTestOtherRod), proto.Guid(presenceTestOtherFish), strike))
	if rods := get(secret, http.StatusOK); rods[1].Fish[0].State != "hooked" || rods[1].Fish[0].WeightG != 567 || rods[1].Fish[0].Grade != 4 {
		t.Fatalf("strike did not update its rod: %+v", rods)
	}
	caught := wiregen.MustMakeObj("ecknbkpeeji", map[int]*proto.Value{16: proto.Guid(presenceTestOtherFish)})
	stats := wiregen.MustMakeObj("ndiejnnioni", map[int]*proto.Value{9: caught})
	landed := wiregen.MustMakeObj("caagocpofin", map[int]*proto.Value{0: proto.Args(proto.S("174"), stats)})
	self.presenceFish.request(presenceFishTestRequest(t, 5, 14, 4, 0, proto.Guid(presenceTestOtherRod)))
	self.presenceFish.response(proto.BuildResponseEnvelope(5, presenceFishTestBody(t, landed)))
	if rods := get(secret, http.StatusOK); rods[0].State != "waiting" || rods[1].Fish[0].State != "landed" {
		t.Fatalf("landing one rod lost another cast: %+v", rods)
	}
	self.presenceFish.request(presenceFishTestRequest(t, 6, 14, 6, 0, proto.Guid(presenceTestOtherRod), proto.Guid(presenceTestOtherFish)))
	self.presenceFish.response(proto.BuildResponseEnvelope(6, presenceFishTestBody(t, wiregen.MustMakeObj("gnilpafigmn", nil))))
	if rods := get(secret, http.StatusOK); len(rods) != 1 || rods[0].Slot != 1 || rods[0].State != "waiting" {
		t.Fatalf("released fish still shown: %+v", rods)
	}
	push(presenceTestRod, presenceTestFish, "a.sleeper", 340, 2)
	self.presenceFish.request(presenceFishTestRequest(t, 7, 14, 11, 1, proto.Guid(presenceTestRod), proto.Guid(presenceTestFish), strike))
	if rods := get(secret, http.StatusOK); len(rods) != 1 || len(rods[0].Fish) != 1 || rods[0].Fish[0].Grade != 2 {
		t.Fatalf("qualified fish grade missing: %+v", rods)
	}
	membership(self.userid, 1, now-1)
	get(secret, http.StatusForbidden)
	membership(self.userid, 2, 0)
	get(secret, http.StatusOK)
	rt.releaseOwnership(self.token, self.id)
	get(secret, http.StatusUnauthorized)
}
