package gateway

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"testing"

	"rf4server/internal/limitedgear"
)

func TestPikachuBraidPackLoginCompatibility(t *testing.T) {
	db := openGateTestDB(t)
	server, tokens := newLoginGateTestServer(t, db, false)
	ctx := t.Context()
	grant := func(id string) {
		t.Helper()
		if _, err := db.SQL.ExecContext(ctx, "INSERT INTO item(guid,uid,item_id,container) VALUES(?,1000001,?,'backpack')", id, id); err != nil {
			t.Fatal(err)
		}
	}
	login := func(legacy, braid bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://api.rf4game.ru/login.php", nil)
		req.RemoteAddr = "127.0.0.1:5000"
		if legacy {
			req.Header.Set(limitedgear.Header, limitedgear.Version)
		}
		if braid {
			req.Header.Set(limitedgear.BraidHeader, limitedgear.BraidVersion)
		}
		reply := httptest.NewRecorder()
		server.handleLogin(reply, req)
		return reply
	}

	grant(limitedgear.Rod)
	if reply := login(true, false); reply.Code != http.StatusOK {
		t.Fatalf("previous launcher should open existing rod inventory: %d", reply.Code)
	}
	grant(limitedgear.Braid)
	for _, headers := range [][2]bool{{true, false}, {false, true}} {
		if reply := login(headers[0], headers[1]); reply.Code != http.StatusConflict {
			t.Fatalf("launcher missing a resource header opened braid inventory: %+v (%d)", headers, reply.Code)
		}
	}
	reply := login(true, true)
	if reply.Code != http.StatusOK {
		t.Fatalf("upgraded launcher should open braid inventory: %d", reply.Code)
	}
	var body struct {
		Token string `xml:"token"`
	}
	if err := xml.Unmarshal(reply.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	info, found, err := tokens.LookupToken(ctx, body.Token)
	if err != nil || !found || !info.EquipmentPack || !info.BraidPack {
		t.Fatalf("expected both capabilities in issued token: %+v (%v)", info, err)
	}
}
