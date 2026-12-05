package gameserver

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"rf4server/internal/config"
	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

var competitionDurations = [...]int64{0, 1800, 3600, 5400, 7200}
var errCompetitionArgs = errors.New("比赛参数无效")

func registerCompetitionHandlers(d *Dispatch) {
	d.Register(6, 1, hCompetitionList)
	d.Register(6, 2, hCompetitionLoad)
	d.Register(6, 3, hCompetitionResults)
	d.Register(6, 4, hCompetitionCreate)
	d.Register(6, 5, hCompetitionChange)
	d.Register(6, 6, hCompetitionKick)
	d.Register(6, 7, hCompetitionJoin)
	d.Register(6, 8, hCompetitionLeave)
	d.Register(6, 9, hCompetitionChangeTeam)
	d.Register(6, 10, hCompetitionReady)
	d.Register(6, 11, hCompetitionMessage)
	d.Register(6, 12, hCompetitionStart)
	d.Register(6, 13, hCompetitionTestCreate)
	d.Register(6, 14, hCompetitionTestJoin)
	d.RegisterResponseContract(6, 1, ResponseContractRule{Kind: proto.KindArgs, ArgCode: "3", ArgItemTypeIDs: []uint32{1}})
	for _, sub := range []uint8{8, 9, 10, 12} {
		d.RegisterResponseContract(6, sub, ResponseContractRule{Kind: proto.KindNull})
	}
}

func encodeCompetitionValue(ctx *Ctx, v *proto.Value) ([]byte, bool) {
	body, err := proto.EncodeValue(v, ctx.Sess.Table())
	if err != nil {
		ctx.Log.Error("比赛响应编码失败", "cmd", ctx.Key(), "err", err)
		ctx.ReplyFailure("System.IO.IOException", "比赛响应编码失败")
		return nil, true
	}
	return body, true
}

func competitionFailure(ctx *Ctx, err error) ([]byte, bool) {
	ctx.Log.Info("比赛请求失败", "cmd", ctx.Key(), "err", err)
	for _, known := range []error{errCompetitionArgs, store.ErrCompetitionNotFound, store.ErrCompetitionFull,
		store.ErrCompetitionForbidden, store.ErrCompetitionState, store.ErrCompetitionNotMember,
		store.ErrCompetitionOwnerCannotGo, store.ErrCompetitionAlreadyEntered, store.ErrCompetitionPassword,
		store.ErrCompetitionPremium, store.ErrCompetitionLevel, store.ErrCompetitionBudget, store.ErrCompetitionFunds,
		store.ErrCompetitionNotReady, store.ErrCompetitionTeam, store.ErrCompetitionTermsLocked} {
		if errors.Is(err, known) {
			ctx.ReplyFailure("System.InvalidOperationException", known.Error())
			return nil, true
		}
	}
	ctx.ReplyFailure("System.IO.IOException", "比赛服务暂不可用")
	return nil, true
}

func competitionPreset(seconds int64) uint32 {
	for i, duration := range competitionDurations {
		if seconds == duration {
			return uint32(i)
		}
	}
	return 2
}

func competitionPrizePool(fees, currency int64) int64 {
	if currency == store.CompetitionSilver {
		return fees * 85 / 100
	}
	return fees
}

func buildCompetitionObject(c *store.Competition) *proto.Value {
	r := c.Rules()
	state := c.State
	if state == store.CompetitionRegistration && r.Version > 0 && r.CheckStart(c.Members) == nil {
		// 客户端只在状态 5 时向房主显示开始按钮。
		state = store.CompetitionCreated
	}
	started := uint64(0)
	if c.StartedTS > 0 {
		started = unixToFiletime100ns(c.StartedTS)
	}
	fish := make([]string, 0, len(r.Species))
	for _, key := range r.Species {
		fish = append(fish, hex.EncodeToString([]byte(key)))
	}
	members := proto.Args(proto.S("5"))
	for _, m := range c.Members {
		state := uint32(1)
		if m.Ready || c.State == store.CompetitionRunning || c.State == store.CompetitionFinished {
			state = 2
		}
		members.Items = append(members.Items, wiregen.MustMakeObj("khkhngaihbk", map[int]*proto.Value{
			0: proto.U32(uint32(m.UID)), 1: proto.U32(uint32(m.Team)), 2: proto.U32(state),
		}))
	}
	var commission float32
	if r.Fee > 0 && r.Currency == store.CompetitionSilver {
		commission = .15
	}
	return wiregen.MustMakeObj("idmlhhjaepi", map[int]*proto.Value{
		0: proto.StrVal(c.ID), 1: proto.U32(uint32(c.Owner)), 2: proto.StrVal(c.Name),
		3: proto.U32(uint32(state)), 4: proto.U64(started), 5: proto.U32(uint32(r.Format)),
		6: proto.U32(competitionPreset(c.DurationSec)), 7: proto.U32(uint32(c.MaxMembers)), 8: proto.StrVal(c.MapKey),
		9: proto.U32(boolU32(r.PasswordHash != "")), 10: proto.U64(uint64(r.Fee)),
		11: proto.U32(boolU32(r.Currency == store.CompetitionGold)), 12: proto.U32(1),
		13: proto.U32(uint32(r.MinLevel)), 14: proto.U32(uint32(r.MaxLevel)),
		15: proto.U32(boolU32(r.Tackle != 0)), 16: proto.U32(uint32(r.Tackle)),
		17: proto.U32(boolU32(r.Rig != 0)), 18: proto.U32(uint32(r.Rig)),
		19: proto.U32(boolU32(r.Rod != 0)), 20: proto.U32(uint32(r.Rod)), 21: proto.U32(uint32(r.WinCond)),
		22: proto.ArrayOf(fish), 23: members,
		24: proto.U64(uint64(competitionPrizePool(r.Fee*int64(len(c.Members)), r.Currency))),
		25: proto.F32(commission), 26: proto.StrVal(config.PlayerRegion),
		29: proto.U32(boolU32(r.Power != 0)), 30: proto.U32(uint32(r.Power)),
	})
}

func competitionFilter(tree *proto.Value) (store.CompetitionFilter, bool) {
	var f store.CompetitionFilter
	v := tree.ArgItem(0)
	if v == nil || v.Kind == proto.KindNull {
		return f, true
	}
	if v.Kind != proto.KindObj || v.TypeID != 2 || v.FieldCount() != 9 {
		return f, false
	}
	f.Name = strings.TrimSpace(v.Fields[0].StrOr())
	f.Map = v.Fields[1].StrOr()
	region := v.Fields[8].StrOr()
	if len(f.Name) > 128 || len(f.Map) > 64 || (region != "" && region != "GL" && region != config.PlayerRegion) {
		return f, false
	}
	values := func(field int, max uint64) []int64 {
		var out []int64
		items := v.Fields[field].Val
		if items != nil {
			for _, item := range items.Items {
				if item.Num <= max && (item.Kind == proto.KindU32 || item.Kind == proto.KindU64) {
					out = append(out, int64(item.Num))
				}
			}
		}
		return out
	}
	f.Formats = values(4, 4)
	f.Conditions = values(5, 11)
	for _, i := range values(6, 4) {
		if i > 0 {
			f.Durations = append(f.Durations, competitionDurations[i])
		}
	}
	f.Fees = values(7, 2)
	return f, true
}

func hCompetitionList(ctx *Ctx) ([]byte, bool) {
	f, enabled := competitionFilter(ctx.Tree)
	out := proto.Args(proto.S("3"))
	if enabled {
		rows, err := ctx.Sess.Srv.DB.CompetitionLobby(ctx.Sess.pushCtx(), f)
		if err != nil {
			return competitionFailure(ctx, err)
		}
		for _, c := range rows {
			out.Items = append(out.Items, buildCompetitionObject(c))
		}
	}
	return encodeCompetitionValue(ctx, out)
}

func hCompetitionLoad(ctx *Ctx) ([]byte, bool) {
	c, err := ctx.Sess.Srv.DB.CompetitionForUser(ctx.Sess.pushCtx(), ctx.Sess.Userid)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	if c == nil {
		return encodeCompetitionValue(ctx, proto.Null())
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func competitionRoom(v *proto.Value) (*store.Competition, store.CompetitionRules, error) {
	r := store.CompetitionRules{Version: 1}
	if !v.IsKind(proto.KindObj) || v.TypeID != 1 || v.FieldCount() != 31 {
		return nil, r, errCompetitionArgs
	}
	f := v.Fields
	c := &store.Competition{ID: f[0].StrOr(), Name: strings.TrimSpace(f[2].StrOr()), MapKey: f[8].StrOr(),
		MaxMembers: int64(f[7].U32()), State: store.CompetitionCreated}
	preset := int(f[6].U32())
	r.Format = int64(f[5].U32())
	r.WinCond = int64(f[21].U32())
	r.MinLevel, r.MaxLevel = int64(f[13].U32()), int64(f[14].U32())
	if c.Name == "" || len(c.Name) > 120 || utf8.RuneCountInString(c.Name) > 48 || strings.ContainsAny(c.Name, "\r\n\x00[]") ||
		(c.MapKey != "" && !validLevelKey(c.MapKey)) || c.MaxMembers < 2 || c.MaxMembers > 100 ||
		preset < 1 || preset >= len(competitionDurations) || r.Format < 1 || r.Format > 4 || r.WinCond < 1 || r.WinCond > 11 ||
		r.MinLevel < 1 || r.MaxLevel < r.MinLevel || r.MaxLevel > 100 || f[10].U64() > 1_000_000 {
		return nil, r, errCompetitionArgs
	}
	c.DurationSec = competitionDurations[preset]
	r.Fee = int64(f[10].U64())
	if r.Fee > 0 {
		r.Currency = store.CompetitionSilver
		if f[11].U32() != 0 {
			r.Currency = store.CompetitionGold
		}
	}
	if f[15].U32() != 0 {
		r.Tackle = int64(f[16].U32())
	}
	if f[17].U32() != 0 {
		r.Rig = int64(f[18].U32())
	}
	if f[19].U32() != 0 {
		r.Rod = int64(f[20].U32())
	}
	if f[29].U32() != 0 {
		r.Power = int64(f[30].U32())
	}
	if (r.Tackle > 5 && r.Tackle != 11) || r.Rig > 64 || r.Rod > 14 || r.Power > 7 {
		return nil, r, errCompetitionArgs
	}
	if entries := f[22].Val; entries != nil {
		seen := map[string]bool{}
		for _, item := range entries.Items {
			key := item.StrOr()
			if item.Kind == proto.KindBytes {
				raw, err := hex.DecodeString(item.Hex)
				if err != nil {
					return nil, r, errCompetitionArgs
				}
				key = string(raw)
			}
			if key == "" || len(key) > 64 || strings.ContainsAny(key, "\r\n\x00") || !utf8.ValidString(key) || seen[key] {
				return nil, r, errCompetitionArgs
			}
			seen[key] = true
			r.Species = append(r.Species, key)
		}
	}
	if len(r.Species) > 3 || (r.WinCond == 3 && len(r.Species) != 0 && len(r.Species) != 3) ||
		(r.WinCond == 9 && len(r.Species) != 0 && len(r.Species) != 2) {
		return nil, r, errCompetitionArgs
	}
	return c, r, nil
}

func storeCompetitionRules(c *store.Competition, r store.CompetitionRules) {
	raw, _ := json.Marshal(r)
	c.CondJSON = string(raw)
}

func createCompetitionRoom(ctx *Ctx, c *store.Competition, r store.CompetitionRules, password string) ([]byte, bool) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return competitionFailure(ctx, err)
	}
	c.ID = hex.EncodeToString(id[:])
	c.Owner = ctx.Sess.Userid
	if password != "" {
		r.PasswordHash = store.CompetitionPasswordHash(c.ID, password)
	}
	storeCompetitionRules(c, r)
	if err := ctx.Sess.Srv.DB.CreateCompetition(ctx.Sess.pushCtx(), c, true); err != nil {
		return competitionFailure(ctx, err)
	}
	if r.Fee > 0 {
		ctx.AfterResponse(ctx.Sess.Push2_1)
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionCreate(ctx *Ctx) ([]byte, bool) {
	v := ctx.Tree.ArgItem(0)
	p := ctx.Tree.ArgItem(1)
	c, r, err := competitionRoom(v)
	password := p.StrOr()
	if err != nil || !ctx.Tree.IsKind(proto.KindArgs) || ctx.Tree.ArgCount() != 2 ||
		(!p.IsKind(proto.KindStr) && !p.IsKind(proto.KindNull)) || len(password) > 128 ||
		(v.Fields[9].U32() != 0) != (password != "") {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	return createCompetitionRoom(ctx, c, r, password)
}

func hCompetitionTestCreate(ctx *Ctx) ([]byte, bool) {
	c := &store.Competition{Name: "测试比赛", State: store.CompetitionCreated, MaxMembers: 4, DurationSec: 1800}
	return createCompetitionRoom(ctx, c, store.CompetitionRules{Version: 1, Format: 1, WinCond: 2, MinLevel: 1, MaxLevel: 80}, "")
}

func joinCompetitionRoom(ctx *Ctx, id, password string) ([]byte, bool) {
	s := ctx.Sess.Srv
	c, joined, err := s.DB.JoinCompetition(ctx.Sess.pushCtx(), id, ctx.Sess.Userid, 0, password)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	if joined {
		queueCompetitionUpdate(ctx, c)
		if c.Rules().Fee > 0 {
			ctx.AfterResponse(ctx.Sess.Push2_1)
		}
	}
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionJoin(ctx *Ctx) ([]byte, bool) {
	p := ctx.Tree.ArgItem(1)
	id, password := ctx.Tree.ArgItem(0).StrOr(), p.StrOr()
	if id == "" || len(id) > 64 || len(password) > 128 || ctx.Tree.ArgCount() != 2 ||
		(!p.IsKind(proto.KindStr) && !p.IsKind(proto.KindNull)) {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	return joinCompetitionRoom(ctx, id, password)
}

func hCompetitionTestJoin(ctx *Ctx) ([]byte, bool) {
	db := ctx.Sess.Srv.DB
	c, err := db.CompetitionForUser(ctx.Sess.pushCtx(), ctx.Sess.Userid)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	if c != nil {
		return encodeCompetitionValue(ctx, buildCompetitionObject(c))
	}
	rooms, err := db.CompetitionLobby(ctx.Sess.pushCtx(), store.CompetitionFilter{Name: "测试比赛", Fees: []int64{0}})
	if err != nil {
		return competitionFailure(ctx, err)
	}
	for _, room := range rooms {
		if room.Name == "测试比赛" && room.Rules().PasswordHash == "" && int64(len(room.Members)) < room.MaxMembers {
			return joinCompetitionRoom(ctx, room.ID, "")
		}
	}
	return competitionFailure(ctx, store.ErrCompetitionNotFound)
}

func ownCompetition(ctx *Ctx) (*store.Competition, error) {
	if ctx.Sess.Srv.DB == nil {
		return nil, fmt.Errorf("比赛数据库未初始化")
	}
	c, err := ctx.Sess.Srv.DB.CompetitionForUser(ctx.Sess.pushCtx(), ctx.Sess.Userid)
	if err == nil && c == nil {
		err = store.ErrCompetitionNotMember
	}
	return c, err
}

func queueCompetitionUpdate(ctx *Ctx, c *store.Competition) {
	if c != nil {
		ctx.AfterResponse(func() { ctx.Sess.Srv.sendCompetitionRoom(c.ID) })
	}
}

func (s *Server) sendCompetitionRoom(id string) {
	s.competitionRoomMu.Lock()
	defer s.competitionRoomMu.Unlock()
	// 其他会话可能已更新或取消房间，推送以发送时的数据库状态为准。
	c, err := s.DB.GetCompetition(s.dbCtx(), id)
	if err != nil || c.State == store.CompetitionAborted {
		return
	}
	room := buildCompetitionObject(c)
	for _, m := range c.Members {
		if session := s.liveSessionByUID(m.UID); session != nil {
			session.Push(6, 16, proto.Args524(room))
		}
	}
}

func (s *Server) sendCompetitionRemoval(members []store.CompetitionMember, requester int64, refund bool) {
	s.competitionRoomMu.Lock()
	defer s.competitionRoomMu.Unlock()
	for _, m := range members {
		session := s.liveSessionByUID(m.UID)
		if session == nil {
			continue
		}
		if m.UID != requester {
			// 退出推送不携带房间 ID，选手已加入其他比赛时不清理客户端。
			current, err := s.DB.CompetitionForUser(session.pushCtx(), m.UID)
			if err == nil && current == nil {
				session.Push(6, 6, proto.Args524())
			}
		}
		if refund {
			session.Push2_1()
		}
	}
}

func hCompetitionChange(ctx *Ctx) ([]byte, bool) {
	current, err := ownCompetition(ctx)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	v := ctx.Tree.ArgItem(0)
	c, r, err := competitionRoom(v)
	if err != nil || ctx.Tree.ArgCount() != 1 || (c.ID != "" && c.ID != current.ID) {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	old := current.Rules()
	if (v.Fields[9].U32() != 0) != (old.PasswordHash != "") {
		return competitionFailure(ctx, store.ErrCompetitionTermsLocked)
	}
	r.PasswordHash = old.PasswordHash
	storeCompetitionRules(c, r)
	c, err = ctx.Sess.Srv.DB.UpdateCompetition(ctx.Sess.pushCtx(), current.ID, ctx.Sess.Userid, store.CompetitionPatch{
		Name: &c.Name, MapKey: &c.MapKey, MaxMembers: &c.MaxMembers, CondJSON: &c.CondJSON, DurationSec: &c.DurationSec,
	})
	if err != nil {
		return competitionFailure(ctx, err)
	}
	queueCompetitionUpdate(ctx, c)
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionReady(ctx *Ctx) ([]byte, bool) {
	arg := ctx.Tree.ArgItem(0)
	if ctx.Tree.ArgCount() != 1 || !arg.IsKind(proto.KindBool) {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	c, err := ownCompetition(ctx)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	c, changed, err := ctx.Sess.Srv.DB.SetCompetitionReady(ctx.Sess.pushCtx(), c.ID, ctx.Sess.Userid, arg.Bool)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	if changed {
		queueCompetitionUpdate(ctx, c)
	}
	return encodeCompetitionValue(ctx, proto.Null())
}

func hCompetitionChangeTeam(ctx *Ctx) ([]byte, bool) {
	team, ok := ctx.ArgInt(0)
	if !ok || ctx.Tree.ArgCount() != 1 || team < 1 || team > 2 {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	c, err := ownCompetition(ctx)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	c, changed, err := ctx.Sess.Srv.DB.SetCompetitionTeam(ctx.Sess.pushCtx(), c.ID, ctx.Sess.Userid, int64(team))
	if err != nil {
		return competitionFailure(ctx, err)
	}
	if changed {
		queueCompetitionUpdate(ctx, c)
	}
	return encodeCompetitionValue(ctx, proto.Null())
}

func hCompetitionKick(ctx *Ctx) ([]byte, bool) {
	target, ok := ctx.ArgInt(0)
	if !ok || ctx.Tree.ArgCount() != 1 || target == 0 || target > 2147483647 {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	c, err := ownCompetition(ctx)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	c, err = ctx.Sess.Srv.DB.KickCompetitionMember(ctx.Sess.pushCtx(), c.ID, ctx.Sess.Userid, int64(target))
	if err != nil {
		return competitionFailure(ctx, err)
	}
	queueCompetitionUpdate(ctx, c)
	ctx.AfterResponse(func() {
		ctx.Sess.Srv.sendCompetitionRemoval([]store.CompetitionMember{{UID: int64(target)}}, ctx.Sess.Userid, c.Rules().Fee > 0)
	})
	return encodeCompetitionValue(ctx, buildCompetitionObject(c))
}

func hCompetitionLeave(ctx *Ctx) ([]byte, bool) {
	if ctx.Tree.ArgCount() != 0 {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	c, err := ownCompetition(ctx)
	if errors.Is(err, store.ErrCompetitionNotMember) {
		return encodeCompetitionValue(ctx, proto.Null())
	}
	if err != nil {
		return competitionFailure(ctx, err)
	}
	updated, err := ctx.Sess.Srv.DB.LeaveCompetition(ctx.Sess.pushCtx(), c.ID, ctx.Sess.Userid)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	if updated != nil && updated.State == store.CompetitionAborted {
		ctx.AfterResponse(func() {
			// 房主通过 6/8 回执清理房间。6/17 会先切换到成绩状态，
			// 开赛前取消时用 6/6 让其他选手退出报名。
			ctx.Sess.Srv.sendCompetitionRemoval(updated.Members, ctx.Sess.Userid, c.Rules().Fee > 0)
		})
	} else {
		queueCompetitionUpdate(ctx, updated)
		if c.State != store.CompetitionFinished && c.Rules().Fee > 0 {
			ctx.AfterResponse(ctx.Sess.Push2_1)
		}
	}
	return encodeCompetitionValue(ctx, proto.Null())
}

func hCompetitionStart(ctx *Ctx) ([]byte, bool) {
	if ctx.Tree.ArgCount() != 0 {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	c, err := ownCompetition(ctx)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	c, err = ctx.Sess.Srv.DB.StartCompetition(ctx.Sess.pushCtx(), c.ID, ctx.Sess.Userid)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	queueCompetitionUpdate(ctx, c)
	return encodeCompetitionValue(ctx, proto.Null())
}

func hCompetitionMessage(ctx *Ctx) ([]byte, bool) {
	text := strings.TrimSpace(ctx.Tree.ArgItem(0).StrOr())
	_, option := ctx.ArgInt(1)
	if !option || ctx.Tree.ArgCount() != 2 || text == "" || len(text) > 512 || !utf8.ValidString(text) || strings.ContainsAny(text, "\x00\r\n") {
		return competitionFailure(ctx, errCompetitionArgs)
	}
	c, err := ownCompetition(ctx)
	if err != nil {
		return competitionFailure(ctx, err)
	}
	ctx.Sess.Srv.sendCompetitionChat(c, ctx.Sess.Userid, text)
	return nil, true
}

func (s *Server) sendCompetitionChat(c *store.Competition, uid int64, text string) {
	msg := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(0), 1: proto.StrVal(text), 2: proto.U32(uint32(uid)),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())), 4: proto.Null(),
	})
	for _, m := range c.Members {
		if session := s.liveSessionByUID(m.UID); session != nil {
			session.Push(6, 15, proto.Args524(msg))
		}
	}
}

func competitionNow() float64 { return float64(time.Now().UnixNano()) / 1e9 }
