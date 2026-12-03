package gameserver

import (
	"slices"
	"testing"

	"rf4server/internal/proto"
)

func TestSocialUserCardTracksLiveSessions(t *testing.T) {
	env := newDLineTestEnv(t, 3101)
	const uid = 3102
	if _, err := env.db.EnsureProfile(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	check := func(want uint32) {
		t.Helper()
		v := env.invoke(t, 24, 19, proto.Args524(proto.U32(uid)))
		card := decodeWrappedBytes(t, v)
		if got := card.Fields[6].U32(); got != want {
			t.Fatalf("24/19 online=%d, want %d", got, want)
		}
	}
	open := func(id uint64) *Session {
		sess := newProbeSess(env.srv)
		sess.Userid = uid
		registerProbeSession(env.srv, sess, id)
		return sess
	}
	check(0)
	first := open(51)
	check(1)
	second := open(52)
	first.Close("test")
	check(1)
	second.Close("test")
	check(0)
	open(53)
	check(1)
	assistant := decodeWrappedBytes(t, env.invoke(t, 24, 19, proto.Args524(proto.U32(uint32(fishQueryContactUID)))))
	if got := assistant.Fields[6].U32(); got != 1 {
		t.Fatalf("virtual contact online=%d, want 1", got)
	}
}

func TestPublicChatUsesCurrentChannel(t *testing.T) {
	srv, _ := newRigTestServer(t)
	sender, senderPeer := newTunnelProbe(t, srv)
	same, samePeer := newTunnelProbe(t, srv)
	other, otherPeer := newTunnelProbe(t, srv)
	sender.Userid, same.Userid, other.Userid = 3101, 3102, 3103
	registerProbeSession(srv, sender, 91)
	registerProbeSession(srv, same, 92)
	registerProbeSession(srv, other, 93)
	duplicate, duplicatePeer := newTunnelProbe(t, srv)
	duplicate.Userid = same.Userid
	registerProbeSession(srv, duplicate, 94)
	env := &dlineTestEnv{srv: srv, sess: sender}
	move := func(sess *Session, channel string) {
		t.Helper()
		peerEnv := &dlineTestEnv{srv: srv, sess: sess}
		v := peerEnv.invoke(t, 24, 1, proto.Args524(proto.StrVal(channel)))
		if v.Kind != proto.KindNull {
			t.Fatalf("24/1 returned %s, want null", v.Kind)
		}
	}
	checkRoster := func(channel string, want []uint32) {
		t.Helper()
		for _, sub := range []uint8{2, 3} {
			room := env.invoke(t, 24, sub, proto.Args524())
			if room.Fields[0].StrOr() != channel || room.Fields[3].U32() != uint32(len(want)) {
				t.Fatalf("24/%d gave room %q with %d players, want %q with %d", sub, room.Fields[0].StrOr(), room.Fields[3].U32(), channel, len(want))
			}
		}
		v := env.invoke(t, 24, 4, proto.Args524(proto.U32(0), proto.StrVal(channel)))
		if v.Kind != proto.KindU32Arr {
			t.Fatalf("24/4 returned %s, want u32 array", v.Kind)
		}
		var got []uint32
		for _, item := range v.Items {
			if !isVirtualContact(int64(item.Num)) {
				got = append(got, uint32(item.Num))
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("24/4 gave players %v, want %v", got, want)
		}
	}
	move(other, "nav2_01")
	checkRoster("nav1_03", []uint32{3101, 3102})
	senderChat := collectHookedChat(senderPeer)
	sameChat := collectHookedChat(samePeer)
	otherChat := collectHookedChat(otherPeer)
	duplicateChat := collectHookedChat(duplicatePeer)
	const message = "频道聊天测试"
	if body, ok := srv.dispatch.lookup(24, 10)(env.ctx(24, 10, proto.Args524(proto.StrVal(message), proto.U32(0)))); !ok || body != nil {
		t.Fatalf("24/10 must be handled without a response: handled=%v, body=%x", ok, body)
	}
	for _, recipient := range []struct {
		sess *Session
		chat <-chan *proto.Envelope
	}{{sender, senderChat}, {same, sameChat}, {duplicate, duplicateChat}} {
		if got := finishHookedChat(t, recipient.sess, recipient.chat); !slices.Equal(got, []string{message}) {
			t.Fatalf("same-channel session %d received %v", recipient.sess.ID, got)
		}
	}
	if got := finishHookedChat(t, other, otherChat); len(got) != 0 {
		t.Fatalf("other channel received %v", got)
	}
	move(sender, "nav2_01")
	checkRoster("nav2_01", []uint32{3101, 3103})
}
