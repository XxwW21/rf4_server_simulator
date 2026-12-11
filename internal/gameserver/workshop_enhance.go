package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const enhanceStone = "enhance_stone"

type WorkshopEnhanceTerms = store.EnhancementRule

func readEnhancementAttempt(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, uid int64, requestID string) (result WorkshopEnhanceResult, err error) {
	var data []byte
	if err = db.QueryRowContext(ctx, "SELECT result_json FROM workshop_enhance_attempt WHERE uid=? AND request_id=?", uid, requestID).Scan(&data); err != nil {
		return result, err
	}
	err = json.Unmarshal(data, &result)
	return result, err
}

// A repair prepares the wire snapshot before acquiring the economy write lock.
// An intervening order or enhancement invalidates that snapshot and its price.
func workshopItemSnapshotCurrent(ctx context.Context, tx *sql.Tx, expected *store.Item) bool {
	stored, err := getOwnedItemTx(ctx, tx, expected.UID, expected.GUID)
	return err == nil && *stored == *expected
}

type WorkshopEnhanceQuote struct {
	Terms       WorkshopEnhanceTerms `json:"terms"`
	StoneCount  int64                `json:"stoneCount"`
	SilverCents int64                `json:"silverCents"`
	Eligible    bool                 `json:"eligible"`
	Reason      string               `json:"reason,omitempty"`
}

type WorkshopEnhanceResult struct {
	Status        string               `json:"status"`
	RequestID     string               `json:"requestId"`
	OldGUID       string               `json:"oldGuid"`
	NewGUID       string               `json:"newGuid,omitempty"`
	Terms         WorkshopEnhanceTerms `json:"terms"`
	Durability    float64              `json:"durability"`
	ChangedStones []string             `json:"changedStones"`
}

func (s *Server) validateEnhancementSession(sess *Session) error {
	if s == nil || s.DB == nil || sess == nil || sess.Srv != s || sess.Closed() || sess.Userid <= 0 {
		return errors.New("请先登录游戏")
	}
	return nil
}

// Selecting a different rod is protected by fishMu. A rod already in the water
// can still have its own pending encounter after the player switches hands.
func (s *Server) lockEnhancementRod(uid int64, guid string) (bool, func()) {
	for {
		s.fishMu.Lock()
		st := s.fishStates[uid][guid]
		if st == nil {
			return false, s.fishMu.Unlock
		}
		s.fishMu.Unlock()
		st.mu.Mutex.Lock()
		s.fishMu.Lock()
		if s.fishStates[uid][guid] == st {
			busy := st.CastActive || st.InWater ||
				st.Pending != nil || st.Armed != nil || (st.Hooked && !st.Resolved)
			return busy, func() {
				s.fishMu.Unlock()
				st.mu.Mutex.Unlock()
			}
		}
		s.fishMu.Unlock()
		st.mu.Mutex.Unlock()
	}
}

type enhanceInventory struct {
	rod    *store.Item
	fields []proto.Field
	stones []*store.Item
}

func enhancementResourcesTx(ctx context.Context, tx *sql.Tx, uid int64, q *WorkshopEnhanceQuote, inv *enhanceInventory) error {
	var err error
	err = tx.QueryRowContext(ctx, "SELECT silver FROM profile WHERE uid=?", uid).Scan(&q.SilverCents)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+txItemCols+` FROM item
		WHERE uid=? AND item_id=? AND container='backpack' AND COALESCE(rig_guid,'')='' ORDER BY created_ts,guid`, uid, enhanceStone)
	if err != nil {
		return err
	}
	for rows.Next() {
		stack, scanErr := scanTxItem(rows)
		if scanErr != nil {
			rows.Close()
			return scanErr
		}
		inv.stones = append(inv.stones, stack)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, stack := range inv.stones {
		q.StoneCount += stackCountTx(ctx, tx, stack)
	}
	return nil
}

func (s *Server) moveEnhancedFishingStateLocked(uid int64, guid string, result WorkshopEnhanceResult) {
	if old := s.fishStates[uid][guid]; result.Status == "success" && old != nil {
		snapshot := fishingStateSnapshot(old)
		snapshot.RodGUID = result.NewGUID
		if snapshot.GearGUID == guid {
			snapshot.GearGUID = result.NewGUID
		}
		s.fishStates[uid][result.NewGUID] = s.newFishState(uid, snapshot)
		if s.heldFishingRods[uid] == guid {
			s.heldFishingRods[uid] = result.NewGUID
		}
		delete(s.fishStates[uid], guid)
	}
}

func spendEnhancementTx(ctx context.Context, tx *sql.Tx, inv enhanceInventory, targetID string, result *WorkshopEnhanceResult) error {
	rod := inv.rod
	if err := applyWalletTx(ctx, tx, rod.UID, -result.Terms.SilverCents, 0, "workshop_enhance", targetID, result.NewGUID, result.RequestID); err != nil {
		return err
	}
	need := result.Terms.Stones
	for _, stack := range inv.stones {
		got, err := consumeItemQtyTx(ctx, tx, stack, need)
		if err != nil {
			return err
		}
		result.ChangedStones = append(result.ChangedStones, stack.GUID)
		need -= got
		if need == 0 {
			break
		}
	}
	if need != 0 {
		return errors.New("强化石不足")
	}
	return nil
}

func replaceEnhancementItemTx(ctx context.Context, tx *sql.Tx, rod, next *store.Item) error {
	if err := insertItemTx(ctx, tx, next); err != nil {
		return err
	}
	if err := store.ReplaceShortcutItemTx(ctx, tx, rod.UID, rod.GUID, next.GUID); err != nil {
		return err
	}
	for _, link := range []struct {
		query string
		args  []any
	}{
		{"UPDATE rig SET guid=? WHERE uid=? AND guid=?", []any{next.GUID, rod.UID, rod.GUID}},
		{"UPDATE rig_component SET rig_guid=? WHERE rig_guid=?", []any{next.GUID, rod.GUID}},
		{"UPDATE rod_setting SET guid=? WHERE guid=?", []any{next.GUID, rod.GUID}},
		{"UPDATE owned_items SET guid=?,item_id=? WHERE uid=? AND guid=?", []any{next.GUID, next.ItemID, rod.UID, rod.GUID}},
		{`UPDATE fishing_state SET rod_guid=CASE WHEN rod_guid IN ('',?) THEN ? ELSE rod_guid END,
			gear_guid=CASE WHEN gear_guid=? THEN ? ELSE gear_guid END
			WHERE uid=? AND (rod_guid=? OR gear_guid=?)`, []any{rod.GUID, next.GUID, rod.GUID, next.GUID, rod.UID, rod.GUID, rod.GUID}},
		{"DELETE FROM item WHERE uid=? AND guid=?", []any{rod.UID, rod.GUID}},
	} {
		if _, err := tx.ExecContext(ctx, link.query, link.args...); err != nil {
			return err
		}
	}
	return nil
}

// PushWorkshopEnhance refreshes current inventory, including partially consumed
// stacks. A replay after a repair/relogin must never push an old snapshot.
func (sess *Session) PushWorkshopEnhance(result WorkshopEnhanceResult) {
	if result.Status == "success" {
		sess.Push4_21(append([]string{result.OldGUID}, result.ChangedStones...))
		sess.pushInventoryGUIDs(append([]string{result.NewGUID}, result.ChangedStones...), true)
		sess.Push2_1()
	} else {
		sess.pushInventoryGUIDs([]string{result.OldGUID}, true)
	}
}

func enhancementRodConditionTx(ctx context.Context, tx *sql.Tx, rod *store.Item, fields []proto.Field) (string, error) {
	const mounted = "请收回鱼竿并卸下鱼线、钓组及其他已装配物品"
	if len(fields) != len(wiregen.ClassOps[rod.WireClass]) || fields[0].Val == nil || fields[0].Val.Kind != proto.KindObj {
		return "竿坯数据缺失，无法执行强化", nil
	}
	factory := map[string]bool{}
	worn := rod.Durability < 1
	for _, f := range fields[:3] {
		part := f.Val
		if part == nil || part.Kind != proto.KindObj {
			continue
		}
		fi := fieldIdxByCS(part.Class, csGUID)
		if fi < 0 || fi >= part.FieldCount() {
			return "竿件数据缺失，无法执行强化", nil
		}
		factory[part.Fields[fi].Hex] = true
		worn = worn || reelChildDurability(part) < 1
	}
	for _, comp := range rigProjection(rod.WireClass, fields, fields[5].Val) {
		if !factory[comp.GUID] {
			return mounted, nil
		}
	}
	var blocked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM item WHERE rig_guid=?) OR
		EXISTS(SELECT 1 FROM rig_component WHERE guid=?) OR
		EXISTS(SELECT 1 FROM fishing_state WHERE uid=? AND (rod_guid=? OR gear_guid=?)
		  AND (cast_active<>0 OR (hooked<>0 AND resolved=0) OR pending_json IS NOT NULL OR armed_json IS NOT NULL))`,
		rod.GUID, rod.GUID, rod.UID, rod.GUID, rod.GUID).Scan(&blocked); err != nil {
		return "", err
	}
	if blocked {
		return mounted, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT guid FROM rig_component WHERE rig_guid=? AND COALESCE(guid,'')<>''", rod.GUID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return "", err
		}
		if !factory[g] {
			return mounted, nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if worn {
		return "请先在工坊把鱼竿和零件修至完好", nil
	}
	return "", nil
}
