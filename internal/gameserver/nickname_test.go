package gameserver

import (
	"bytes"
	"errors"
	"testing"

	"rf4server/internal/proto"
)

func nicknameRequest(t *testing.T, sess *Session, id uint32, name string, quote uint64) *Ctx {
	t.Helper()
	tree := proto.Args524(proto.StrVal(name), proto.U64(quote))
	body, err := proto.EncodeValue(tree, sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	ctx := miscCtx(sess, 3, 20, tree)
	ctx.CallID, ctx.Body, ctx.ExpectResponse = id, body, true
	return ctx
}

func TestNicknameBilling(t *testing.T) {
	srv, _, ctx := newMiscProbe(t)
	conn := newReceiptTestSession(t, srv, 1, "nickname-game-session")
	sess := conn.sess
	uid := sess.Userid
	if _, err := srv.DB.SQL.ExecContext(ctx,
		`UPDATE profile SET name='原来昵称', gold=1000 WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}

	request := func(id uint32, name string, quote uint64) *proto.Envelope {
		t.Helper()
		request := nicknameRequest(t, sess, id, name, quote)
		conn.send(3, 20, id, request.Body, 0)
		return waitReceiptResponse(t, conn)
	}
	checkProfile := func(profile *proto.Value, name string, gold uint64, free bool) {
		t.Helper()
		if profile.TypeID != 307 || profile.Fields[1].StrOr() != name || profile.Fields[8].U64() != gold {
			t.Fatalf("昵称或金币余额不符: name=%q gold=%d", profile.Fields[1].StrOr(), profile.Fields[8].U64())
		}
		if flags := profile.Fields[15].U64(); (flags&0x10 != 0) != free || flags&0x101 != 0x101 {
			t.Fatalf("档案改名报价或其余标志不符: flags=%#x free=%v", flags, free)
		}
	}
	checkSuccess := func(resp *proto.Envelope, name string, gold uint64, free bool) {
		t.Helper()
		profile, _, err := proto.DecodeValue(resp.Body, 0, srv.Table())
		if err != nil || resp.Marker != -2 {
			t.Fatalf("应返回完整档案: marker=%d err=%v", resp.Marker, err)
		}
		checkProfile(profile, name, gold, free)
	}
	checkFailure := func(resp *proto.Envelope, message string) {
		t.Helper()
		if resp.Marker != -3 || !bytes.Contains(resp.Body, []byte(message)) {
			t.Fatalf("应返回改名失败 %q: marker=%d body=%x", message, resp.Marker, resp.Body)
		}
	}

	checkFailure(request(7, "   ", 0), "请输入游戏昵称")
	checkSuccess(request(1, "原来昵称", 0), "原来昵称", 1000, true)
	checkSuccess(request(2, "湖畔钓友", 0), "湖畔钓友", 1000, false)
	checkFailure(request(3, "清晨的鱼", 0), "改名报价已变更")
	second := request(4, "清晨的鱼", 500)
	checkSuccess(second, "清晨的鱼", 500, false)
	if replay := request(4, "清晨的鱼", 500); !bytes.Equal(replay.Body, second.Body) {
		t.Fatal("重放应返回同一份回执")
	}
	checkSuccess(request(5, "江边钓客", 500), "江边钓客", 0, false)
	checkFailure(request(6, "晚霞垂钓", 500), "金币不足")

	// 模拟交易已提交且外层回执未能落定。持久流水仍能识别该请求。
	if _, err := srv.DB.SQL.ExecContext(ctx, `DELETE FROM request_receipts WHERE main=3 AND sub=20 AND call_id=4`); err != nil {
		t.Fatal(err)
	}
	checkSuccess(request(4, "清晨的鱼", 500), "江边钓客", 0, false)

	profile, err := srv.BuildProfile307(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	checkProfile(profile, "江边钓客", 0, false)
	var count, total int64
	if err := srv.DB.SQL.QueryRowContext(ctx,
		`SELECT count(*),sum(gold_delta) FROM txn WHERE uid=? AND kind='nickname_change'`, uid).Scan(&count, &total); err != nil || count != 3 || total != -1000 {
		t.Fatalf("流水应记录免费一次和付费两次: count=%d total=%d err=%v", count, total, err)
	}

	const otherUID = 1000002
	if err := srv.EnsurePlayer(ctx, otherUID); err != nil {
		t.Fatal(err)
	}
	profile, err = srv.BuildProfile307(ctx, otherUID)
	if err != nil || profile.Fields[15].U64()&0x10 == 0 {
		t.Fatalf("另一账号应保有免费资格: %v", err)
	}
}

func TestNicknameBillingRollback(t *testing.T) {
	srv, sess, ctx := newMiscProbe(t)
	if _, err := srv.DB.SQL.ExecContext(ctx, `
		UPDATE profile SET gold=500 WHERE uid=?;
		CREATE TRIGGER fail_nickname_update BEFORE UPDATE OF name ON profile
		WHEN NEW.name='需要回滚' BEGIN SELECT RAISE(ABORT, 'nickname test'); END;`, sess.Userid); err != nil {
		t.Fatal(err)
	}
	first := nicknameRequest(t, sess, 1, "第一次改名", 0)
	if err := changeNickname(first, "第一次改名"); err != nil {
		t.Fatal(err)
	}

	failed := nicknameRequest(t, sess, 2, "需要回滚", 500)
	if err := changeNickname(failed, "需要回滚"); err == nil {
		t.Fatal("改名写入失败时应回滚")
	}
	p, err := srv.DB.GetProfile(ctx, sess.Userid)
	if err != nil || p.Name != "第一次改名" || p.Gold != 500 {
		t.Fatalf("回滚后应保留昵称和余额: %+v, %v", p, err)
	}
	var count int
	if err := srv.DB.SQL.QueryRowContext(ctx,
		`SELECT count(*) FROM txn WHERE uid=? AND kind='nickname_change'`, sess.Userid).Scan(&count); err != nil || count != 1 {
		t.Fatalf("失败改名不得产生收费流水: count=%d err=%v", count, err)
	}
	retry := nicknameRequest(t, sess, 2, "重新改名", 500)
	if err := changeNickname(retry, "重新改名"); err != nil {
		t.Fatal(err)
	}
}

func TestNicknameBillingConcurrentFreeQuotes(t *testing.T) {
	_, sess, _ := newMiscProbe(t)
	first := nicknameRequest(t, sess, 11, "并发改名甲", 0)
	second := nicknameRequest(t, sess, 12, "并发改名乙", 0)
	result := make(chan error, 2)
	go func() { result <- changeNickname(first, "并发改名甲") }()
	go func() { result <- changeNickname(second, "并发改名乙") }()
	a, b := <-result, <-result
	if !(a == nil && errors.Is(b, errNicknamePriceChanged) || b == nil && errors.Is(a, errNicknamePriceChanged)) {
		t.Fatalf("只有一笔免费报价能成交: %v, %v", a, b)
	}
}
