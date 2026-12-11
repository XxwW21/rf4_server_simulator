package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strings"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

type equipmentOutcome struct {
	row  *store.Item
	perf *store.ReelPerformance
}

// Create both possible outcomes before taking SQLite's single connection.
// The transaction checks the complete original row again before using either.
func (s *Server) equipmentOutcome(ctx context.Context, p *equipmentSnapshot, terms WorkshopEnhanceTerms, success bool) (equipmentOutcome, error) {
	row := *p.source
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return equipmentOutcome{}, err
	}
	if success {
		row.GUID, row.ItemID, row.NumericID = NewItemGUID(), p.target.ItemID, p.target.NumericID
		fields[fieldIdxByCS(row.WireClass, csGUID)].Hex = row.GUID
		fields[fieldIdxByCS(row.WireClass, csNumericID)].Num = ptrU64(uint64(row.NumericID))
		keys, start := equipmentPartSlots(p.def.Category)
		var changes map[string]*proto.Value
		for i, key := range keys {
			child := fields[start+i].Val
			if child == nil || child.Kind != proto.KindObj {
				continue
			}
			a, _ := rodPartSystemID(p.def, key)
			b, _ := rodPartSystemID(p.target, key)
			if a != b {
				if changes == nil {
					changes = s.materializeSubObjects(ctx, defAttrs(p.target), keys, row.GUID, row.Workmanship, 1)
				}
				next := changes[key]
				if next == nil || s.childSystemID(ctx, next) != b || next.Class != child.Class {
					return equipmentOutcome{}, errors.New("无法生成下一级原配部件")
				}
				// The installed instance owns its marks and inventory identity.
				// Physical fields, including washer drag and motor specifications,
				// must come from the new child definition and embedded config.
				for _, cs := range []string{csGUID, csCreated, csItemMarks, csCustomName, csOrigin} {
					if j := fieldIdxByCS(child.Class, cs); j >= 0 {
						next.Fields[j] = child.Fields[j]
					}
				}
				child = next
				fields[start+i].Val = next
			}
			if j := fieldIdxByCS(child.Class, csParent); j >= 0 {
				child.Fields[j].Hex = row.GUID
			}
			bumpCreatedTicks(child.Fields, child.Class)
		}
		row.Durability = 1
	} else {
		// Wear exactly one real component that the normal workshop can repair.
		part := fields[0].Val
		if p.def.Category == gearCatReel {
			var ok bool
			part, _, _, ok = s.selectedReelPart(ctx, fields, reelPartCatGear)
			if !ok {
				return equipmentOutcome{}, errors.New("渔轮缺少可维修的传动装置")
			}
		}
		life := float64(100-terms.FailureWearPercent) / 100
		if !setReelChildDurability(part, life) {
			return equipmentOutcome{}, errors.New("无法保存强化失败后的零件磨损")
		}
		bumpCreatedTicks(part.Fields, part.Class)
		row.Durability = life
		if p.def.Category == gearCatReel {
			body, ok := s.reelBodyDurabilityInFields(ctx, &row, fields)
			if !ok {
				return equipmentOutcome{}, errors.New("无法计算渔轮磨损")
			}
			row.Durability = body
		}
	}
	row.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		return equipmentOutcome{}, err
	}
	s.canonicalizeItemPhysicalFields(ctx, &row, fields)
	bumpCreatedTicks(fields, row.WireClass)
	row.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		return equipmentOutcome{}, err
	}
	out := equipmentOutcome{row: &row}
	if p.def.Category == gearCatReel {
		out.perf, err = s.buildReelPerformance(ctx, &row)
	}
	return out, err
}

func (s *Server) WorkshopEquipmentConfirmForActivePlayer(ctx context.Context, uid int64, guid, requestID string, quoted WorkshopEnhanceTerms) (WorkshopEnhanceResult, error) {
	sess, err := s.equipmentSession(uid)
	if err != nil {
		return WorkshopEnhanceResult{}, err
	}
	return s.workshopEquipmentConfirm(ctx, sess, guid, requestID, quoted)
}

func (s *Server) workshopEquipmentConfirm(ctx context.Context, sess *Session, guid, requestID string, quoted WorkshopEnhanceTerms) (WorkshopEnhanceResult, error) {
	if strings.TrimSpace(requestID) == "" || len(requestID) > 128 {
		return WorkshopEnhanceResult{}, errors.New("强化请求编号无效")
	}
	// The prefix isolates this public progression from the legacy rod trial.
	key := "equipment/" + requestID
	sess.workshopMu.Lock()
	result, err := s.confirmEquipmentLocked(ctx, sess, guid, requestID, key, quoted)
	if err == nil && result.Status == "success" && sess.workshopEquipmentGUID == guid {
		sess.workshopEquipmentGUID = ""
	}
	sess.workshopMu.Unlock()
	if err == nil {
		sess.PushWorkshopEnhance(result)
	}
	return result, err
}

func matchingEquipmentReceipt(prior WorkshopEnhanceResult, guid string, quoted WorkshopEnhanceTerms) (WorkshopEnhanceResult, error) {
	if prior.OldGUID != guid || prior.Terms != quoted {
		return WorkshopEnhanceResult{}, errors.New("请求编号已用于另一笔强化")
	}
	return prior, nil
}

func (s *Server) confirmEquipmentLocked(ctx context.Context, sess *Session, guid, requestID, key string, quoted WorkshopEnhanceTerms) (WorkshopEnhanceResult, error) {
	var empty WorkshopEnhanceResult
	uid := sess.Userid
	if prior, err := readEnhancementAttempt(ctx, s.DB.SQL, uid, key); err == nil {
		return matchingEquipmentReceipt(prior, guid, quoted)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	if guid == "" || sess.workshopEquipmentGUID != guid {
		return empty, errors.New("工坊当前选择的装备已改变，请重新查看报价")
	}
	p, err := s.prepareEquipmentQuote(ctx, uid, guid)
	if err != nil {
		return empty, err
	}
	if p.quote.Reason != "" {
		return empty, errors.New(p.quote.Reason)
	}
	// Read the real rule once before preparing wire snapshots and again under
	// lock. Never use client-provided wear or odds to prepare an outcome.
	rule, err := s.DB.GetEnhancementRule(ctx, p.quote.Level+1)
	if err != nil {
		return empty, err
	}
	if rule != quoted {
		return empty, errors.New("强化规则已更新，请重新确认报价")
	}
	var win, lose equipmentOutcome
	if rule.SuccessPercent > 0 {
		if win, err = s.equipmentOutcome(ctx, p, rule, true); err != nil {
			return empty, err
		}
	}
	if rule.SuccessPercent < 100 {
		if lose, err = s.equipmentOutcome(ctx, p, rule, false); err != nil {
			return empty, err
		}
	}
	busy, unlock := s.lockEnhancementRod(uid, guid)
	defer unlock()
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if err := ensureProfileTx(ctx, tx, uid); err != nil {
		return empty, err
	}
	if prior, err := readEnhancementAttempt(ctx, tx, uid, key); err == nil {
		return matchingEquipmentReceipt(prior, guid, quoted)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	q, inv, err := equipmentQuoteTx(ctx, tx, p, busy)
	if err != nil {
		return empty, err
	}
	if q.Terms != quoted {
		return empty, errors.New("强化规则已更新，请重新确认报价")
	}
	if !q.Eligible {
		return empty, errors.New(q.Reason)
	}
	if sess.Closed() {
		return empty, errors.New("游戏会话已断开，请重新登录")
	}
	result := WorkshopEnhanceResult{RequestID: requestID, OldGUID: guid, Terms: rule, ChangedStones: []string{}}
	out := lose
	if rand.IntN(100) < rule.SuccessPercent {
		out = win
		result.Status, result.NewGUID = "success", out.row.GUID
		if err := spendEnhancementTx(ctx, tx, inv, p.target.ItemID, &result); err != nil {
			return empty, err
		}
		if err := replaceEnhancementItemTx(ctx, tx, p.source, out.row); err != nil {
			return empty, err
		}
	} else {
		result.Status = "failed"
		r := out.row
		if err := s.DB.UpdateItemFieldsTx(ctx, tx, guid, r.FieldsJSON, r.Qty, r.Durability, r.Workmanship, r.RigGUID); err != nil {
			return empty, err
		}
	}
	result.Durability = out.row.Durability
	if out.perf != nil {
		// Preserve the old reel's fractional wear progression across GUIDs.
		var progress float64
		if err := tx.QueryRowContext(ctx, "SELECT wear_progress FROM reel_performance WHERE reel_guid=?", guid).Scan(&progress); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return empty, err
		}
		out.perf.WearProgress = progress
		if result.Status == "success" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM reel_performance WHERE reel_guid=?", guid); err != nil {
				return empty, err
			}
		}
		if err := s.DB.UpsertReelPerformanceTx(ctx, tx, *out.perf); err != nil {
			return empty, err
		}
	}
	data, err := json.Marshal(result)
	if err != nil {
		return empty, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO workshop_enhance_attempt(uid,request_id,result_json) VALUES(?,?,?)", uid, key, string(data)); err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	s.moveEnhancedFishingStateLocked(uid, guid, result)
	return result, nil
}
