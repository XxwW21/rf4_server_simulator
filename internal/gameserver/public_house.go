package gameserver

import (
	"context"
	"errors"
	"math"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const (
	houseRod    = 3
	houseReel   = 6
	houseMount  = 71
	houseReward = 72
)

type houseSlotRange struct {
	first, last, category int64
}

func houseSlots(ranges ...houseSlotRange) map[int64]int64 {
	slots := make(map[int64]int64)
	for _, r := range ranges {
		for i := r.first; i <= r.last; i++ {
			slots[i] = r.category
		}
	}
	return slots
}

// StandItemSlot indices and m_itemTypes from the four 4.0.25034 house scenes.
var publicHouseSlots = map[string]map[int64]int64{
	store.LakeHouse: houseSlots(
		houseSlotRange{40, 46, houseRod}, houseSlotRange{60, 62, houseReel},
		houseSlotRange{70, 75, houseMount}, houseSlotRange{50, 58, houseReward}, houseSlotRange{80, 83, houseReward},
	),
	"level_003_viiveri_lake_house": houseSlots(
		houseSlotRange{90, 97, houseRod}, houseSlotRange{100, 103, houseReel},
		houseSlotRange{130, 145, houseMount}, houseSlotRange{110, 125, houseReward},
	),
	"level_012_north_sea_house": houseSlots(
		houseSlotRange{150, 161, houseRod}, houseSlotRange{170, 199, houseReel},
		houseSlotRange{250, 275, houseMount}, houseSlotRange{200, 241, houseReward},
	),
	store.AmericanPondHouse: houseSlots(
		houseSlotRange{300, 306, houseRod}, houseSlotRange{310, 312, houseReel},
		houseSlotRange{340, 345, houseMount}, houseSlotRange{320, 332, houseReward},
	),
}

func registerHouseHandlers(d *Dispatch) {
	d.Register(3, 29, hHousePresence)
	d.Register(3, 35, hSetPublicHouse)
	d.RegisterResponseContract(3, 35, ResponseContractRule{Kind: proto.KindNull})
}

// The client emits this notification only when entering or leaving its own local scene.
func hHousePresence(ctx *Ctx) ([]byte, bool) {
	house := ctx.Tree.ArgItem(0).StrOr()
	entered := ctx.Tree.ArgItem(1)
	if ctx.Tree.IsKind(proto.KindArgs) && ctx.Tree.ArgCount() == 2 && entered.IsKind(proto.KindBool) && publicHouseSlots[house] != nil {
		ctx.Log.Debug("房主场景通知", "house", house, "entered", entered.Bool)
	}
	return nil, true
}

func hSetPublicHouse(ctx *Ctx) ([]byte, bool) {
	house := ctx.Tree.ArgItem(0).StrOr()
	if !ctx.Tree.IsKind(proto.KindArgs) || ctx.Tree.ArgCount() != 1 || publicHouseSlots[house] == nil {
		ctx.ReplyFailure("System.ArgumentException", "公开房屋参数无效")
		return nil, true
	}
	sess := ctx.Sess
	if sess == nil || sess.Srv == nil || sess.Srv.DB == nil {
		ctx.ReplyFailure("System.IO.IOException", "公开房屋暂不可用")
		return nil, true
	}
	if err := sess.Srv.DB.SetPublicHouse(sess.pushCtx(), sess.Userid, house); err != nil {
		if errors.Is(err, store.ErrHouseNotOwned) {
			ctx.ReplyFailure("System.InvalidOperationException", "未拥有该房屋")
		} else {
			ctx.Log.Error("公开房屋保存失败", "house", house, "err", err)
			ctx.ReplyFailure("System.IO.IOException", "公开房屋保存失败")
		}
		return nil, true
	}
	ctx.AfterResponse(sess.Push2_1)
	return []byte{0x00}, true
}

func (s *Server) publicHouseSelection(ctx context.Context, uid int64) (string, error) {
	house, err := s.DB.PublicHouse(ctx, uid)
	if publicHouseSlots[house] == nil {
		return "", err
	}
	return house, err
}

func (s *Server) publicHouseDisplays(ctx context.Context, uid int64, house string) (*proto.Value, error) {
	if house == "" {
		house = store.LakeHouse
	}
	slots := publicHouseSlots[house]
	displays, err := s.DB.HouseDisplays(ctx, uid, slots)
	if err != nil {
		return nil, err
	}
	out := proto.Args(proto.S("186"))
	for _, display := range displays {
		category := slots[display.Slot]
		row := display.Item
		wire := categoryWireClass[category]
		if row.WireClass != wire.Class || row.TypeID != wire.TypeID {
			continue
		}
		var detail *proto.Value
		switch category {
		case houseReward:
			fields, err := FieldsFromJSON(row.FieldsJSON)
			if err != nil || rewardVisibilityFromFields(fields) != 0 {
				continue
			}
			detail, err = makeRewardEntry(row)
			if err != nil {
				return nil, err
			}
		case houseMount:
			detail = publicMountedFish(row)
			if detail == nil {
				continue
			}
		}
		out.Items = append(out.Items, wiregen.MustMakeObj("bpcpaojnpda", map[int]*proto.Value{
			0: proto.U32(uint32(display.Slot)), 1: proto.StrVal(row.ItemID), 2: detail,
		}))
	}
	return out, nil
}

// A visitor's StandStuffedSlot reconstructs its model from a 320 fish card. The
// mounted fish is already stored as the board's embedded 25 snapshot.
func publicMountedFish(board *store.Item) *proto.Value {
	fields, err := FieldsFromJSON(board.FieldsJSON)
	if err != nil || len(fields) < 2 {
		return nil
	}
	fish := fields[1].Val
	if !fish.IsKind(proto.KindObj) || fish.TypeID != 25 || fish.FieldCount() < 15 {
		return nil
	}
	f := fish.Fields
	length := math.Float32frombits(f[2].U32())
	if f[0].StrOr() == "" || f[1].U32() == 0 || !(length > 0) || math.IsInf(float64(length), 0) {
		return nil
	}
	return wiregen.MustMakeObj("ippcfiphgfl", map[int]*proto.Value{
		0: proto.Str(f[0].Str), 1: proto.U32(f[3].U32()), 2: proto.U32(f[1].U32()),
		3: proto.U32(f[2].U32()), 4: proto.U64(f[14].U64()), 5: proto.U32(f[9].U32()),
		6: proto.Str(f[8].Str), 7: proto.Str(f[10].Str), 8: proto.U64(f[5].U64()),
		13: proto.Str(f[11].Str),
	})
}
