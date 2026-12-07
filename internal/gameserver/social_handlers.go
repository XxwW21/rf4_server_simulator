package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const chinaRegionCode = 4                 // 客户端 ihgipolinci 枚举中的 CN。
const publicPlayerSearchArrayCode = "183" // ifbfdldbana[] / 2002[]

func registerSocialHandlers(d *Dispatch) {
	d.Register(24, 4, hSocialMembers)
	d.RegisterResponseContract(24, 4, ResponseContractRule{Kind: proto.KindU32Arr})
	d.Register(24, 11, hSocialUserSearch)
	d.RegisterResponseContract(24, 11, ResponseContractRule{
		Kind: proto.KindArgs, ArgCode: publicPlayerSearchArrayCode, ArgItemTypeIDs: []uint32{2002},
	})
	d.Register(24, 18, hSocialUserProfile)
	d.RegisterResponseContract(24, 18, ResponseContractRule{Kind: proto.KindBytes})
	d.Register(24, 19, hSocialUserCard)
	for _, sub := range []uint8{21, 23, 25} {
		d.Register(24, sub, hFishLeaderboard)
		d.RegisterResponseContract(24, sub, ResponseContractRule{Kind: proto.KindBytes})
	}
	d.Register(24, 22, hSocialRecordFish)
	d.Register(24, 24, hSocialNamedFish)
	d.RegisterResponseContract(24, 24, ResponseContractRule{Kind: proto.KindBytes})
}

func encodeSocialTree(ctx *Ctx, v *proto.Value) ([]byte, bool) {
	body, err := proto.EncodeValue(v, ctx.Sess.Table())
	if err != nil {
		ctx.Log.Error("24/x 响应编码失败", "cmd", ctx.Key(), "err", err)
		return nil, false
	}
	return body, true
}

func bytesWrappedObject(inner *proto.Value, table *proto.OpsTable) (*proto.Value, error) {
	raw, err := proto.EncodeValue(inner, table)
	if err != nil {
		return nil, err
	}
	return proto.BytesOf(raw), nil
}

func hSocialUserProfile(ctx *Ctx) ([]byte, bool) {
	srv, p := publicProfileTarget(ctx)
	if p == nil {
		return nil, true
	}
	inner, err := srv.buildPublicProfile(ctx.Sess.pushCtx(), p.UID)
	if err != nil {
		return publicProfileError(ctx, p.UID, err)
	}
	outer, err := bytesWrappedObject(inner, ctx.Sess.Table())
	if err != nil {
		return publicProfileError(ctx, p.UID, err)
	}
	return encodeSocialTree(ctx, outer)
}

func publicProfileTarget(ctx *Ctx) (*Server, *store.Profile) {
	uid, ok := ctx.ArgInt(0)
	if !ok || uid == 0 || uid > math.MaxInt32 {
		ctx.ReplyFailure("System.ArgumentException", "无效的玩家编号")
		return nil, nil
	}
	s := ctx.Sess.Srv
	if s == nil || s.DB == nil {
		ctx.ReplyFailure("System.IO.IOException", "玩家档案暂不可用")
		return nil, nil
	}
	p, err := s.DB.GetProfile(ctx.Sess.pushCtx(), int64(uid))
	if err == sql.ErrNoRows || (p != nil && p.Banned) {
		ctx.ReplyFailure("System.ArgumentException", "玩家档案不可用")
		return nil, nil
	}
	if err != nil {
		publicProfileError(ctx, int64(uid), err)
		return nil, nil
	}
	return s, p
}

func publicProfileError(ctx *Ctx, uid int64, err error) ([]byte, bool) {
	ctx.Log.Error("公开档案加载失败", "cmd", ctx.Key(), "uid", uid, "err", err)
	ctx.ReplyFailure("System.IO.IOException", ctx.Sess.Srv.chatText(msgPublicProfileReadFailed))
	return nil, true
}

func hSocialUserCard(ctx *Ctx) ([]byte, bool) {
	rawUID, _ := ctx.ArgInt(0)
	uid := int64(rawUID)
	if isVirtualContact(uid) {
		s := ctx.Sess.Srv
		if (uid == fishQueryContactUID && !s.fishQueryContactEnabled()) ||
			(uid == gearAssistantUID && !s.gearAssistantEnabled()) {
			return encodeSocialTree(ctx, proto.Null())
		}
		name := fishQueryContactName
		if uid == gearAssistantUID {
			name = ctx.Sess.Srv.chatText(msgGearAssistantName)
		}
		outer, err := bytesWrappedObject(virtualContactCard(uid, name), ctx.Sess.Table())
		if err != nil {
			return nil, false
		}
		return encodeSocialTree(ctx, outer)
	}
	srv, p := publicProfileTarget(ctx)
	if p == nil {
		return nil, true
	}
	inner, err := srv.buildPublicUserCard(ctx.Sess.pushCtx(), p)
	if err != nil {
		return publicProfileError(ctx, uid, err)
	}
	outer, err := bytesWrappedObject(inner, ctx.Sess.Table())
	if err != nil {
		return publicProfileError(ctx, uid, err)
	}
	return encodeSocialTree(ctx, outer)
}

func (s *Server) buildPublicUserCard(ctx context.Context, p *store.Profile) (*proto.Value, error) {
	trophies, err := s.DB.PublicProfileTrophySpecies(ctx, p.UID)
	if err != nil {
		return nil, err
	}
	_, qualification, err := s.publicProfileQualifications(ctx, p.UID)
	if err != nil {
		return nil, err
	}
	return wiregen.MakeObj("dgbmlekfpbg", map[int]*proto.Value{
		0: proto.U32(uint32(p.UID)),
		1: proto.StrVal(p.Name),
		2: proto.Str(nil, 0x15),
		3: proto.U32(uint32(p.Role)),
		4: publicProfileCount(p.Level),
		5: publicProfileCount(trophies),
		6: proto.U32(boolU32(s.liveSessionByUID(p.UID) != nil)),
		7: proto.U32(chinaRegionCode),
		8: proto.U32(qualification),
	})
}

func hSocialUserSearch(ctx *Ctx) ([]byte, bool) {
	out := proto.Args(proto.S(publicPlayerSearchArrayCode))
	query := strings.TrimSpace(argFirstStr(ctx.Tree))
	if query == "" {
		return encodeSocialTree(ctx, out)
	}
	s := ctx.Sess.Srv
	if s == nil || s.DB == nil {
		ctx.ReplyFailure("System.IO.IOException", "玩家搜索暂不可用")
		return nil, true
	}
	c := ctx.Sess.pushCtx()
	uid, err := strconv.ParseUint(query, 10, 31)
	if err != nil {
		uid = 0
	}
	users, err := s.DB.FindPublicProfiles(c, query, int64(uid), gearAssistantUID-1)
	if err != nil {
		return publicProfileError(ctx, 0, err)
	}
	for _, p := range users {
		card, err := s.buildPublicUserCard(c, &p)
		if err != nil {
			return publicProfileError(ctx, p.UID, err)
		}
		out.Items = append(out.Items, card)
	}
	return encodeSocialTree(ctx, out)
}

func hSocialRecordFish(ctx *Ctx) ([]byte, bool) {
	water := argFirstStr(ctx.Tree)
	if ctx.Sess.Srv == nil || ctx.Sess.Srv.DB == nil {
		return encodeSocialTree(ctx, proto.Null())
	}
	row, err := ctx.Sess.Srv.DB.BestCatchByWater(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid, water)
	if err != nil {
		ctx.Log.Error("24/22 纪录鱼查询失败", "water", water, "err", err)
		return encodeSocialTree(ctx, proto.Null())
	}
	if row == nil {
		return encodeSocialTree(ctx, proto.Null())
	}
	angler := ""
	if p, err := ctx.Sess.Srv.DB.GetProfile(ctx.Sess.Srv.dbCtx(), ctx.Sess.Userid); err == nil {
		angler = p.Name
	}
	loc := row.LocLevel
	if loc == "" {
		loc = row.Loc
	}
	// f11（oajeeklppia）同样是模型族参数：留空就退回鱼种默认族（老模型），
	// 纪录页的预览会跟渔护/溜鱼对不上。这里用 catch_guid 推导同一个族名。
	modelKey := ctx.Sess.Srv.fishModelVariantForFish(row.FishKey, row.WeightG, row.LengthM,
		row.Grade, row.GUID)
	v := wiregen.MustMakeObj("kijhfkcpngc", map[int]*proto.Value{
		0:  proto.StrVal(row.FishKey),
		1:  proto.U32(uint32(row.WeightG)),
		2:  proto.F32(float32(row.LengthM)),
		3:  proto.U32(uint32(maxInt64(row.Grade, 1))),
		4:  proto.U32(uint32(row.XP)),
		5:  proto.U64(unixToFiletime100ns(row.TS)),
		6:  proto.U32(0),
		7:  proto.StrVal(angler),
		8:  proto.StrVal(""),
		9:  proto.StrVal(loc),
		10: proto.ArrayOf(nil),
		11: proto.StrVal(modelKey),
	})
	return encodeSocialTree(ctx, v)
}

func hSocialNamedFish(ctx *Ctx) ([]byte, bool) {
	key := argFirstStr(ctx.Tree)
	level, patched := strings.CutSuffix(key, bountyPlaceSuffix)
	payload := struct {
		Success   bool             `json:"success"`
		Modified  int64            `json:"modified"`
		PlaceID   string           `json:"placeid"`
		NamedFish []bountyPageFish `json:"namedfish"`
	}{Success: true, PlaceID: key, NamedFish: []bountyPageFish{}}
	s := ctx.Sess.Srv
	if patched && s != nil && s.DB != nil && len(level) <= 80 {
		c := s.dbCtx()
		now := time.Now()
		week := leaderboardWeekStart(now).Unix()
		if err := s.ensureBountyWeek(c, week, level, now.Unix()); err != nil {
			ctx.Log.Error("读取奖赏鱼名单失败", "level", level, "err", err)
			payload.Success = false
		} else if fish, err := s.DB.BountyFishList(c, week, level); err != nil {
			ctx.Log.Error("读取奖赏鱼历史失败", "level", level, "err", err)
			payload.Success = false
		} else {
			payload.NamedFish = bountyPageRows(fish, week, ctx.Sess.Userid)
			payload.Modified = week
			for _, f := range fish {
				payload.Modified = max(payload.Modified, f.CaughtAt)
			}
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		ctx.Log.Error("24/24 JSON 编码失败", "err", err)
		return []byte{0x00}, true
	}
	return encodeSocialTree(ctx, proto.BytesOf(raw))
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
