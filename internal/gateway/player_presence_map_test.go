package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/store"
)

func TestPlayerPresenceMapMarkers(t *testing.T) {
	db := openGateTestDB(t)
	login, _ := newLoginGateTestServerWithNative(t, db, true, true)
	login.cfg.PlayerPresence = true
	realtime := &RealtimeServer{cfg: config.Gateway{PlayerPresence: true}, owners: make(map[string]uint64)}
	login.SetPresenceRealtime(realtime, nil)
	now := time.Now()
	login.playerPresence.now = func() time.Time { return now }
	setLocation := func(uid int64, scope presenceScope) {
		t.Helper()
		if err := db.SetPlayerLocation(t.Context(), uid, scope.level, scope.scene, 0); err != nil {
			t.Fatal(err)
		}
	}
	addSocket := func(sid uint64, uid int64, token string) *clientSession {
		session := &clientSession{id: sid, userid: uid, token: token}
		realtime.sids.Store(sid, session)
		realtime.claimOwnership(token, sid)
		return session
	}
	addPlayer := func(sid uint64, name string, scope presenceScope) (string, *clientSession) {
		t.Helper()
		account, err := db.CreateAccountWithGameCredential(t.Context(), name, "unused", "unused")
		if err != nil {
			t.Fatal(err)
		}
		uid := account.Userid
		setLocation(uid, scope)
		if _, err := db.SQL.ExecContext(t.Context(), "UPDATE profile SET name=? WHERE uid=?", name, uid); err != nil {
			t.Fatal(err)
		}
		secret, token := fmt.Sprintf("%064x", uid), fmt.Sprintf("map-token-%d", uid)
		if err := db.SaveGameStoreSession(t.Context(), secret, token, token+"-short", uid, now.Unix()); err != nil {
			t.Fatal(err)
		}
		return secret, addSocket(sid, uid, token)
	}
	type responseBody struct {
		MapMarkers bool                `json:"mapMarkers"`
		Markers    []presenceMapMarker `json:"markers"`
		Peers      []presencePeer      `json:"peers"`
	}
	post := func(secret string, scope presenceScope, x, z float64, markers bool) responseBody {
		t.Helper()
		body := fmt.Sprintf(`{"scene":%q,"x":%g,"y":2,"z":%g,"yaw":0}`, scope.scene, x, z)
		if markers {
			body = strings.TrimSuffix(body, "}") + `,"mapMarkers":true}`
		}
		r := httptest.NewRequest(http.MethodPost, "https://api.rf4game.ru"+playerPresencePath, strings.NewReader(body))
		r.Header.Set(store.GameStoreSessionHeader, secret)
		r.Header.Set(playerPresenceLevelHeader, scope.level)
		w := httptest.NewRecorder()
		login.handler.ServeHTTP(w, r)
		var response responseBody
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK || !response.MapMarkers {
			t.Fatalf("invalid marker response status %d body %s (%v)", w.Code, w.Body, err)
		}
		return response
	}
	checkEmpty := func(response responseBody) {
		t.Helper()
		if response.Markers == nil || len(response.Markers) != 0 {
			t.Fatalf("expected an explicit empty marker refresh: %+v", response)
		}
	}
	checkOne := func(response responseBody, want presenceMapMarker) {
		t.Helper()
		if !slices.Equal(response.Markers, []presenceMapMarker{want}) || len(response.Peers) != 0 {
			t.Fatalf("expected independent long-range marker %+v: %+v", want, response)
		}
	}
	scope := presenceScope{playerPresenceLevel, playerPresenceScene}
	otherScene := presenceScope{playerPresenceLevel, "loc1_02"}
	otherWater := presenceScope{"level_019_american_pond", playerPresenceScene}
	observerSecret, observer := addPlayer(11, "observer", scope)
	farSecret, far := addPlayer(12, "remote", scope)
	sceneSecret, _ := addPlayer(13, "other_scene", otherScene)
	waterSecret, _ := addPlayer(14, "other_water", otherWater)
	post(farSecret, scope, 700, -500, false)
	post(sceneSecret, otherScene, 0, 0, false)
	post(waterSecret, otherWater, 0, 0, false)
	if got := post(observerSecret, scope, 0, 0, false); got.Markers != nil || len(got.Peers) != 0 {
		t.Fatalf("legacy request received a marker snapshot or distant avatar: %+v", got)
	}
	if _, err := db.SQL.ExecContext(t.Context(), "UPDATE profile SET name=? WHERE uid=?", "湖畔钓友", far.userid); err != nil {
		t.Fatal(err)
	}
	checkOne(post(observerSecret, scope, 0, 0, true), presenceMapMarker{UID: far.userid, Name: "湖畔钓友", X: 700, Z: -500})
	if got := post(observerSecret, scope, 200, 0, true); got.Markers != nil {
		t.Fatalf("rate-limited request emitted markers after crossing a cell: %+v", got)
	}
	setLocation(far.userid, otherScene)
	now = now.Add(playerPresenceMapInterval)
	checkEmpty(post(observerSecret, scope, 0, 0, true))
	post(farSecret, otherScene, 700, -500, false)
	setLocation(far.userid, scope)
	post(farSecret, scope, 720, -500, false)
	now = now.Add(playerPresenceMapInterval)
	checkOne(post(observerSecret, scope, 0, 0, true), presenceMapMarker{UID: far.userid, Name: "湖畔钓友", X: 720, Z: -500})
	// Token ownership changes before the old connection is marked closed.
	far = addSocket(15, far.userid, far.token)
	now = now.Add(playerPresenceMapInterval)
	checkEmpty(post(observerSecret, scope, 0, 0, true))
	post(farSecret, scope, 740, -500, false)
	addSocket(16, observer.userid, observer.token)
	checkOne(post(observerSecret, scope, 0, 0, true), presenceMapMarker{UID: far.userid, Name: "湖畔钓友", X: 740, Z: -500})
	far.closed.Store(true)
	now = now.Add(playerPresenceMapInterval)
	checkEmpty(post(observerSecret, scope, 0, 0, true))
	addSocket(17, far.userid, far.token)
	post(farSecret, scope, 760, -500, false)
	now = now.Add(playerPresenceTTL)
	checkEmpty(post(observerSecret, scope, 0, 0, true))

	// Every extra candidate is outside the avatar range. Rejected nearby
	// candidates leave enough valid records to fill the marker cap.
	for i := range playerPresenceMaxMarkerCandidates + 6 {
		secret, peer := addPlayer(uint64(100+i), fmt.Sprintf("map_peer_%d", i), scope)
		post(secret, scope, 1000+float64(i), 0, false)
		if i < 2 {
			setLocation(peer.userid, otherScene)
		}
	}
	now = now.Add(playerPresenceMapInterval)
	got := post(observerSecret, scope, 0, 0, true)
	if len(got.Peers) != 0 || len(got.Markers) != playerPresenceMaxMarkers ||
		got.Markers[0].X != 1002 || got.Markers[len(got.Markers)-1].X != 1049 {
		t.Fatalf("invalid bounded marker snapshot: %+v", got)
	}
}
