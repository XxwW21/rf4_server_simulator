package gameserver

import (
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// Exercise the same encoded request, registered handler, response DTO and
// captured native error used by the workshop. Actual debit is checked in SQLite.
func nativeWorkshopCall(t *testing.T, f enhancementFixture, sub int, callID uint32, request *proto.Value, wantOK bool) *proto.Value {
	t.Helper()
	raw, err := proto.EncodeValue(request, f.Table())
	if err != nil {
		t.Fatal(err)
	}
	parsed, _, err := proto.DecodeValue(raw, 0, f.Table())
	if err != nil {
		t.Fatal(err)
	}
	c := &Ctx{Sess: f.sess, Main: 21, Sub: sub, CallID: callID, Body: raw, Tree: parsed, Log: logging.Discard(),
		DecodeOK: true, ExpectResponse: true, replyCapture: &ctxReplyCapture{}}
	d := NewDispatch(f.Server)
	registerEconMarket(d)
	body, handled := d.lookup(21, uint8(sub))(c)
	if !handled || c.replyCapture.failure == wantOK {
		t.Fatalf("21/%d handled=%v failure=%v, want success=%v", sub, handled, c.replyCapture.failure, wantOK)
	}
	if !wantOK {
		return nil
	}
	out, _, err := proto.DecodeValue(body, 0, f.Table())
	if err != nil {
		t.Fatalf("21/%d response: %v", sub, err)
	}
	for _, fn := range c.afterResponse {
		fn()
	}
	return out
}
