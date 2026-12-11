package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const workshopEquipmentMaxLevel = store.MaxEnhancementLevel

func WorkshopEquipmentBaseIDs() []string              { return store.EnhancementEquipmentBaseIDs() }
func (s *Server) EnableWorkshopEquipmentEnhancement() { s.workshopEquipmentEnhancement = true }

func workshopEquipmentLevel(id string) (string, int, bool) {
	return store.EnhancementEquipmentLevel(id)
}

// The shop and ordinary repair still recognize originals and max-level gear.
// Only existing enhanced items below the maximum enter an enhancement order.
func workshopUpgradeSource(id string) (string, int, bool) {
	base, level, recognized := workshopEquipmentLevel(id)
	return base, level, recognized && level >= 1 && level < workshopEquipmentMaxLevel
}

// A normal repair order may replace a progression part only with the one
// actually sold for this exact model and current level. Whole equipment is
// never itself a replacement part (the native reel body has a repair line).
func equipmentPartFits(host, part string, cat int64) bool {
	if b, n, ok := workshopEquipmentLevel(part); ok && n > 0 {
		return host == part && cat == gearCatReel && (b == "elcon_6003" || b == "spin_5691")
	}
	for _, family := range [...]struct {
		part, host string
		cat        int64
	}{
		{"reef_fb_cnvEG84", "elcon_6003", reelPartCatWasher},
		{"rengine_2", "elcon_6003", reelPartCatMotor},
		{"fricbrake_5836", "spin_5691", reelPartCatWasher},
	} {
		if strings.HasPrefix(part, family.part+"_plus") {
			base, n, ok := workshopEquipmentLevel(host)
			return ok && n > 0 && base == family.host && family.cat == cat && part == family.part+"_plus"+strconv.Itoa(n)
		}
	}
	return true
}

type WorkshopEquipmentQuote struct {
	WorkshopEnhanceQuote
	ItemGUID     string `json:"itemGuid"`
	ItemID       string `json:"itemId"`
	Name         string `json:"name"`
	Category     int64  `json:"category"`
	Level        int    `json:"level"`
	TargetItemID string `json:"targetItemId,omitempty"`
	MaxLevel     int    `json:"maxLevel"`
}

type equipmentSnapshot struct {
	source      *store.Item
	def, target *store.ItemDef
	quote       WorkshopEquipmentQuote
	fields      []proto.Field
}

func (s *Server) equipmentSession(uid int64) (*Session, error) {
	if s == nil || !s.workshopEquipmentEnhancement {
		return nil, errors.New("工坊装备强化未开放")
	}
	return s.singleWorkshopSession(uid)
}

func (s *Server) WorkshopEquipmentQuoteForActivePlayer(ctx context.Context, uid int64, guid string) (WorkshopEquipmentQuote, error) {
	sess, err := s.equipmentSession(uid)
	if err != nil {
		return WorkshopEquipmentQuote{}, err
	}
	return s.workshopEquipmentQuote(ctx, sess, guid)
}

func (s *Server) workshopEquipmentQuote(ctx context.Context, sess *Session, guid string) (WorkshopEquipmentQuote, error) {
	uid := sess.Userid
	sess.workshopMu.Lock()
	defer sess.workshopMu.Unlock()
	if sess.closed.Load() {
		return WorkshopEquipmentQuote{}, errors.New("工坊连接已结束")
	}
	if guid == "" {
		guid = sess.workshopEquipmentGUID
	}
	if guid == "" || guid != sess.workshopEquipmentGUID {
		return WorkshopEquipmentQuote{}, errors.New("请在工坊中选择支持的装备")
	}
	p, err := s.prepareEquipmentQuote(ctx, uid, guid)
	if err != nil {
		return WorkshopEquipmentQuote{}, err
	}
	busy, unlock := s.lockEnhancementRod(uid, guid)
	unlock()
	tx, err := s.DB.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return WorkshopEquipmentQuote{}, err
	}
	defer tx.Rollback()
	q, _, err := equipmentQuoteTx(ctx, tx, p, busy)
	return q, err
}

func (s *Server) prepareEquipmentQuote(ctx context.Context, uid int64, guid string) (*equipmentSnapshot, error) {
	row, err := scanTxItem(s.DB.SQL.QueryRowContext(ctx, `SELECT `+txItemCols+` FROM item WHERE uid=? AND guid=?`, uid, guid))
	if err != nil {
		return nil, err
	}
	base, level, ok := workshopUpgradeSource(row.ItemID)
	if !ok {
		return nil, errors.New("只有指定型号的 +1 至 +9 强化装备可以继续强化")
	}
	def, err := s.DB.GetItemDef(ctx, row.NumericID)
	if err != nil {
		return nil, err
	}
	cls, ok := resolveWireClass(def)
	if !ok || def.ItemID != row.ItemID || (def.Category != gearCatRod && def.Category != gearCatReel) ||
		cls.Class != row.WireClass || cls.TypeID != row.TypeID || row.Qty != 1 {
		return nil, errors.New("装备模板与实例不一致")
	}
	p := &equipmentSnapshot{source: row, def: def, quote: WorkshopEquipmentQuote{ItemGUID: guid, ItemID: row.ItemID, Category: def.Category, Level: level, MaxLevel: workshopEquipmentMaxLevel}}
	if err := s.DB.SQL.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(name_zh,''),name) FROM item_catalog WHERE item_id=? AND numeric_id=?`, row.ItemID, row.NumericID).Scan(&p.quote.Name); err != nil {
		return nil, err
	}
	p.quote.TargetItemID = base + "_plus" + strconv.Itoa(level+1)
	p.target, err = s.DB.GetItemDefByItemID(ctx, p.quote.TargetItemID)
	if err != nil || p.target.Category != def.Category {
		return nil, errors.New("缺少对应等级的装备模板")
	}
	p.fields, err = FieldsFromJSON(row.FieldsJSON)
	if err != nil || len(p.fields) != len(wiregen.ClassOps[row.WireClass]) {
		return nil, errors.New("装备实例数据不完整")
	}

	if row.Container != "backpack" || validRigGUID(row.RigGUID) {
		p.quote.Reason = "请将未装配的装备放入背包"
		return p, nil
	}
	if !(float32(row.Durability) == 1 && row.Durability <= 1) {
		p.quote.Reason = "请先维修装备，将装备和所有零件修至完好（100%）"
		return p, nil
	}
	if def.Category == gearCatRod && (validRigGUID(p.fields[3].Hex) || validRigGUID(p.fields[4].Hex)) {
		p.quote.Reason = "请先卸下鱼线、渔轮及钓组"
		return p, nil
	}
	for _, part := range s.repairPartsOf(ctx, row) {
		if int64(part.Cat) == gearCatReel {
			continue
		}
		intact := part.Cond == 1
		if int64(part.Cat) == reelPartCatWasher {
			intact = part.Cond >= 1-6e-8 && part.Cond <= 1
		}
		if !intact {
			p.quote.Reason = "请先维修装备，将装备和所有零件修至完好（100%）"
			return p, nil
		}
	}
	keys, start := equipmentPartSlots(def.Category)
	for i, key := range keys {
		src, original := rodPartSystemID(def, key)
		dst, next := rodPartSystemID(p.target, key)
		if !original && !next {
			continue
		}
		if !original || !next {
			return nil, errors.New("强化前后零件槽不兼容")
		}
		part := p.fields[start+i].Val
		actual := s.childSystemID(ctx, part)
		if actual == "" {
			p.quote.Reason = "装备缺少必要的零件"
			return p, nil
		}
		if actual != src && src != dst {
			p.quote.Reason = "请先装回本等级的原配强化零件"
			return p, nil
		}
		if di := fieldIdxByCS(part.Class, csDurability); di >= 0 && (di >= part.FieldCount() || part.Fields[di].Num == nil || reelChildDurability(part) != 1) {
			p.quote.Reason = "请先维修装备，将装备和所有零件修至完好（100%）"
			return p, nil
		}
	}
	return p, nil
}

func equipmentPartSlots(cat int64) ([]string, int) {
	if cat == gearCatRod {
		return []string{"ajkflmejnih", "ofpkgghjmmf", "ddbadcmdkcl"}, 0
	}
	return reelPartKeys, 2
}

func equipmentQuoteTx(ctx context.Context, tx *sql.Tx, p *equipmentSnapshot, busy bool) (q WorkshopEquipmentQuote, inv enhanceInventory, err error) {
	q = p.quote
	row := p.source
	if !workshopItemSnapshotCurrent(ctx, tx, row) {
		return q, inv, errors.New("装备状态已变化，请重新查看报价")
	}
	if base, level, ok := workshopUpgradeSource(row.ItemID); !ok || level != q.Level || q.TargetItemID != base+"_plus"+strconv.Itoa(level+1) {
		return q, inv, errors.New("强化必须从现有 +1 至 +9 装备逐级进行")
	}
	q.Terms, err = store.GetEnhancementRuleTx(ctx, tx, q.Level+1)
	if err != nil {
		return q, inv, err
	}
	inv.rod = row
	if err = enhancementResourcesTx(ctx, tx, row.UID, &q.WorkshopEnhanceQuote, &inv); err != nil {
		return q, inv, err
	}
	if q.Reason != "" {
		return q, inv, nil
	}
	if busy {
		q.Reason = "请先收回正在使用的装备"
		return q, inv, nil
	}
	var attached bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM item WHERE rig_guid=?) OR EXISTS(SELECT 1 FROM rig_component WHERE guid=?) OR
		EXISTS(SELECT 1 FROM fishing_state WHERE uid=? AND (rod_guid=? OR gear_guid=?) AND
		(cast_active<>0 OR (hooked<>0 AND resolved=0) OR pending_json IS NOT NULL OR armed_json IS NOT NULL))`,
		row.GUID, row.GUID, row.UID, row.GUID, row.GUID).Scan(&attached)
	if err != nil {
		return q, inv, err
	}
	if attached {
		q.Reason = "请先卸下鱼线、渔轮及钓组"
		return q, inv, nil
	}
	if p.def.Category == gearCatRod {
		// Body health has already been checked at native precision.
		full := *row
		full.Durability = 1
		q.Reason, err = enhancementRodConditionTx(ctx, tx, &full, p.fields)
		if err != nil || q.Reason != "" {
			return q, inv, err
		}
	}
	switch {
	case q.StoneCount < q.Terms.Stones:
		q.Reason = "强化石不足"
	case q.SilverCents < q.Terms.SilverCents:
		q.Reason = "银币不足"
	default:
		q.Eligible = true
	}
	return q, inv, nil
}

func (s *Server) singleWorkshopSession(uid int64) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var active *Session
	for _, sess := range s.sessions {
		if sess == nil || sess.Userid != uid || sess.Closed() {
			continue
		}
		if active != nil {
			return nil, errors.New("该角色有多个活动会话，请只保留一个游戏会话")
		}
		active = sess
	}
	return active, s.validateEnhancementSession(active)
}
