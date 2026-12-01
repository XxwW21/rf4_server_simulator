package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/proto"
)

// 全局开关关闭时，钓具助手必须从联系人列表消失、卡片不再返回、私信不响应，
// 并且已有的个人功能开关也不能继续产生播报或保护效果。
func TestGearAssistantGlobalSwitchHidesAndBlocks(t *testing.T) {
	env := newDLineTestEnv(t, 1000001)
	if err := env.db.TunableSet(t.Context(), gearAssistantEnabledKey, "0", "test"); err != nil {
		t.Fatal(err)
	}
	env.srv.invalidateTunables()

	members := env.invoke(t, 24, 4, proto.Args524(proto.U32(0), proto.StrVal("")))
	if members.Kind != proto.KindU32Arr {
		t.Fatalf("members kind=%v", members.Kind)
	}
	for _, item := range members.Items {
		if item.Num == uint64(gearAssistantUID) {
			t.Fatal("disabled gear assistant still appears in member list")
		}
	}

	card := env.invoke(t, 24, 19, proto.Args524(proto.U32(uint32(gearAssistantUID))))
	if card.Kind != proto.KindNull {
		t.Fatalf("disabled gear assistant card kind=%v", card.Kind)
	}

	ctx := env.ctx(19, 1, rigRequestTree(t, proto.U32(uint32(gearAssistantUID)), proto.StrVal("帮助")))
	body, handled := hMailSendMessage(ctx)
	if !handled || len(body) != 1 || body[0] != 0 {
		t.Fatalf("disabled assistant message handled=%v body=%x", handled, body)
	}
	if mails, err := env.db.MailList(t.Context(), env.sess.Userid, false); err != nil || len(mails) != 0 {
		t.Fatalf("disabled assistant wrote mail: %+v err=%v", mails, err)
	}

	if err := env.db.KVSet(t.Context(), drinkReportKey(env.sess.Userid), "1"); err != nil {
		t.Fatal(err)
	}
	if env.srv.maybePushDrinkReport(env.sess, time.Now()) {
		t.Fatal("disabled gear assistant still emitted drink report")
	}
}
