package gameserver

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

type equipmentTest struct {
	*Server
	sess *Session
}

func equipTest(t *testing.T) equipmentTest {
	t.Helper()
	s, db := newStaticRigTestServer(t)
	sess := newProbeSess(s)
	s.sessions[sess.ID] = sess
	s.EnableWorkshopEquipmentEnhancement()
	ctx := t.Context()
	if _, err := db.EnsureProfile(ctx, sess.Userid); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, sess.Userid, 1000000, 0, 0); err != nil {
		t.Fatal(err)
	}
	st, err := s.prepareNewItemWithCount(ctx, sess.Userid, enhanceStone, "backpack", 500, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertItem(ctx, st); err != nil {
		t.Fatal(err)
	}
	return equipmentTest{s, sess}
}
func (e equipmentTest) diag(t *testing.T, guid string) *proto.Value {
	t.Helper()
	return nativeWorkshopCall(t, enhancementFixture{Server: e.Server, sess: e.sess}, 2, 30, proto.Args524(proto.Guid(guid)), true)
}
func (e equipmentTest) q(t *testing.T, guid string) WorkshopEquipmentQuote {
	t.Helper()
	q, err := e.WorkshopEquipmentQuoteForActivePlayer(t.Context(), e.sess.Userid, guid)
	if err != nil {
		t.Fatal(err)
	}
	return q
}
func (e equipmentTest) rule(t *testing.T, n, chance int) WorkshopEnhanceTerms {
	t.Helper()
	r := WorkshopEnhanceTerms{TargetLevel: n, Stones: int64(n), SilverCents: int64(n) * 100, SuccessPercent: chance, FailureWearPercent: 5}
	if err := e.DB.SetEnhancementRule(t.Context(), r, "test"); err != nil {
		t.Fatal(err)
	}
	return r
}
func (e equipmentTest) item(t *testing.T, id string) *store.Item {
	t.Helper()
	r, err := e.CreateItem(t.Context(), e.sess.Userid, id, "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func TestEquipmentProgressionAllModelsAndLevels(t *testing.T) {
	e := equipTest(t)
	ctx := t.Context()
	uid := e.sess.Userid
	const startingSilver = 1_200_000_000
	if err := e.DB.UpdateBalance(ctx, uid, startingSilver, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.CreateItem(ctx, uid, enhanceStone, "backpack", 1500); err != nil {
		t.Fatal(err)
	}
	for n := 2; n <= 10; n++ {
		terms, err := e.DB.GetEnhancementRule(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		terms.SuccessPercent = 100
		if err := e.DB.SetEnhancementRule(ctx, terms, "test"); err != nil {
			t.Fatal(err)
		}
	}
	for _, base := range WorkshopEquipmentBaseIDs() {
		t.Run(base, func(t *testing.T) {
			row := e.item(t, base+"_plus1")
			if err := e.DB.BindShortcut(ctx, uid, 2, row.GUID); err != nil {
				t.Fatal(err)
			}
			var previousSpec, previousDrag, previousMotor float64
			for n := 2; n <= 10; n++ {
				e.diag(t, row.GUID)
				q := e.q(t, "")
				if !q.Eligible || q.Terms.TargetLevel != n || q.Level != n-1 || q.Name == "" {
					t.Fatalf("level %d: %+v", n, q)
				}
				before := row
				res, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, fmt.Sprintf("%s-%d", base, n), q.Terms)
				if err != nil || res.Status != "success" || res.NewGUID == row.GUID {
					t.Fatalf("step %d: %+v %v", n, res, err)
				}
				if _, err := e.DB.GetItemByGUID(ctx, row.GUID); !errors.Is(err, sql.ErrNoRows) {
					t.Fatal("old item remains")
				}
				row = mustItem(t, e.DB, res.NewGUID)
				binds, err := e.DB.ListShortcuts(ctx, uid)
				if err != nil || len(binds) != 1 || binds[0].GUID != row.GUID {
					t.Fatal("lost shortcut")
				}
				if row.ItemID != q.TargetItemID || row.ItemID != fmt.Sprintf("%s_plus%d", base, n) || row.Durability != 1 {
					t.Fatalf("actual item %+v", row)
				}
				tree, err := e.ItemToTree(ctx, row)
				if err != nil {
					t.Fatal(err)
				}
				stored := snapshotFields(t, row.FieldsJSON)
				spec := snapshotFloat(tree.Fields, row.WireClass, csStrength)
				if spec <= previousSpec || math.Abs(spec-snapshotFloat(stored, row.WireClass, csStrength)) > 0.001 {
					t.Fatalf("level %d stale root strength %g / %g", n, previousSpec, spec)
				}
				previousSpec = spec
				if q.Category == gearCatReel {
					brake, d := snapshotPart(t, e.Server, stored, reelPartCatWasher)
					v, ok, _ := frictionWasherDrag(brake)
					if !ok || !strings.HasSuffix(d.ItemID, fmt.Sprintf("_plus%d", n)) || v <= previousDrag || math.Abs(v-itemDefF32(d, gearAttrDragMax)*row.Workmanship) > 0.001 {
						t.Fatalf("level %d wrong new brake %s %g", n, d.ItemID, v)
					}
					previousDrag = v
					perf, err := e.DB.GetReelPerformance(ctx, row.GUID)
					if err != nil || math.Abs(perf.BaseDragKg-v) > 0.01 {
						t.Fatalf("performance %v err %v, physical drag %v", perf, err, v)
					}
					if _, err := e.DB.GetReelPerformance(ctx, before.GUID); !errors.Is(err, sql.ErrNoRows) {
						t.Fatal("stale old reel performance")
					}
					if base == "elcon_6003" {
						_, motorDef := snapshotPart(t, e.Server, stored, reelPartCatMotor)
						capacity, _, ok := e.reelMotorCapacityInFields(ctx, row, stored, 1, 1)
						if !ok || capacity <= previousMotor || motorDef.ItemID != fmt.Sprintf("rengine_2_plus%d", n) {
							t.Fatalf("level %d motor %s, capacity %g prev %g", n, motorDef.ItemID, capacity, previousMotor)
						}
						previousMotor = capacity
					}
				}
				e.diag(t, row.GUID)
				if n < 10 {
					next := e.q(t, "")
					if next.StoneCount != q.StoneCount-q.Terms.Stones || next.SilverCents != q.SilverCents-q.Terms.SilverCents {
						t.Fatal("wrong currency or stone debit")
					}
				} else if _, err := e.WorkshopEquipmentQuoteForActivePlayer(ctx, uid, ""); err == nil {
					t.Fatal("max-level item remained selected after diagnosis")
				}
			}
		})
	}
	var receipts int
	if err := e.DB.SQL.QueryRow("SELECT COUNT(*) FROM workshop_enhance_attempt").Scan(&receipts); err != nil || receipts != 36 {
		t.Fatalf("receipts %d err %v", receipts, err)
	}
	var stones, silver int64
	if err := e.DB.SQL.QueryRow("SELECT (SELECT SUM(qty) FROM item WHERE uid=? AND item_id=?),silver FROM profile WHERE uid=?", uid, enhanceStone, uid).Scan(&stones, &silver); err != nil || stones != 2000-4*450 || silver != startingSilver-4*286_000_000 {
		t.Fatalf("aggregate cost for four nine-step paths: stones=%d silver=%d err=%v", stones, silver, err)
	}
}

func TestEquipmentOriginalAndMaxLevelStayRepairOnly(t *testing.T) {
	e := equipTest(t)
	ctx, uid := t.Context(), e.sess.Userid
	for _, base := range WorkshopEquipmentBaseIDs() {
		t.Run(base, func(t *testing.T) {
			allowed := e.item(t, base+"_plus1")
			for _, id := range []string{base, base + "_plus10"} {
				row := e.item(t, id)
				e.diag(t, allowed.GUID)
				if q := e.q(t, ""); q.Level != 1 || !q.Eligible {
					t.Fatalf("expected +1 selection, got %+v", q)
				}
				diag := e.diag(t, row.GUID)
				if len(diag.Fields[1].Val.Items) == 0 {
					t.Fatalf("%s lost native repair diagnostics", id)
				}
				if _, err := e.WorkshopEquipmentQuoteForActivePlayer(ctx, uid, ""); err == nil || e.sess.workshopEquipmentGUID != "" {
					t.Fatalf("%s kept an enhancement selection", id)
				}
				// Independently reject a stale selection retained from a previous
				// build. An old trial can have a configured +1 target rule.
				e.sess.workshopEquipmentGUID = row.GUID
				target := 1
				if id != base {
					target = 10
				}
				rule, err := e.DB.GetEnhancementRule(ctx, target)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := e.WorkshopEquipmentQuoteForActivePlayer(ctx, uid, row.GUID); err == nil {
					t.Fatalf("%s offered a stale selection", id)
				}
				if _, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "blocked-"+id, rule); err == nil {
					t.Fatalf("%s accepted a new order", id)
				}
				if after := mustItem(t, e.DB, row.GUID); *after != *row {
					t.Fatalf("%s changed after refusal", id)
				}
			}
		})
	}
	var receipts, stones, silver int64
	if err := e.DB.SQL.QueryRow("SELECT (SELECT count(*) FROM workshop_enhance_attempt),(SELECT sum(qty) FROM item WHERE uid=? AND item_id=?),silver FROM profile WHERE uid=?", uid, enhanceStone, uid).Scan(&receipts, &stones, &silver); err != nil || receipts != 0 || stones != 500 || silver != 1000000 {
		t.Fatalf("blocked orders changed account: %d %d %d %v", receipts, stones, silver, err)
	}
}

func TestEquipmentFailureNativeRepairReplayAndSelect(t *testing.T) {
	for _, base := range WorkshopEquipmentBaseIDs() {
		t.Run(base, func(t *testing.T) {
			e := equipTest(t)
			ctx := t.Context()
			uid := e.sess.Userid
			rule := e.rule(t, 2, 0)
			row := e.item(t, base+"_plus1")
			e.diag(t, row.GUID)
			orig := e.q(t, "")
			if !orig.Eligible {
				t.Fatalf("+1 not eligible %+v", orig)
			}
			fail, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "attempt-1", rule)
			if err != nil || fail.Status != "failed" || fail.NewGUID != "" {
				t.Fatalf("fail %+v %v", fail, err)
			}
			diag := e.diag(t, row.GUID)
			worn := e.q(t, "")
			if worn.Eligible || !strings.Contains(worn.Reason, "维修") || orig.StoneCount != worn.StoneCount || orig.SilverCents != worn.SilverCents {
				t.Fatalf("failed attempt charged or stayed eligible %+v", worn)
			}
			cat := int64(rodBlankCategory)
			if orig.Category == gearCatReel {
				cat = reelPartCatGear
			}
			child, def := snapshotPart(t, e.Server, snapshotFields(t, mustItem(t, e.DB, row.GUID).FieldsJSON), cat)
			childGUID := child.Fields[fieldIdxByCS(child.Class, csGUID)].Hex
			var price uint64
			for _, p := range diag.Fields[1].Val.Items {
				if p.Fields[0].Hex == childGUID {
					price = p.Fields[3].Val.Fields[0].U64()
				}
			}
			if price == 0 {
				t.Fatal("no paid native repair")
			}
			if _, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "too-soon", rule); err == nil {
				t.Fatal("unrepaired attempt accepted")
			}
			ok, cost := runWorkshopOrderViaDispatch(t, e.Server, workshopOrderRequestQuoted(row.GUID, price, workshopOrderLine(cat, def.ItemID)))
			if !ok || uint64(cost) != price {
				t.Fatalf("repair cost %d expected %d", cost, price)
			}
			e.diag(t, row.GUID)
			q := e.q(t, "")
			if !q.Eligible || q.StoneCount != orig.StoneCount || q.SilverCents != orig.SilverCents-cost {
				t.Fatalf("normal repair did not restore eligibility %+v", q)
			}
			rule = e.rule(t, 2, 100)
			if _, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "stale", q.Terms); err == nil {
				t.Fatal("accepted changed terms")
			}
			win, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "attempt-2", rule)
			if err != nil || win.Status != "success" {
				t.Fatalf("success %+v %v", win, err)
			}
			replay, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "attempt-2", rule)
			if err != nil || !reflect.DeepEqual(win, replay) {
				t.Fatalf("replay %+v %v", replay, err)
			}
			e.sess.closed.Store(true)
			fresh := newProbeSess(e.Server)
			e.sessions[fresh.ID] = fresh
			replay, err = e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "attempt-1", q.Terms)
			if err != nil || !reflect.DeepEqual(fail, replay) {
				t.Fatalf("relogin failure replay %+v %v", replay, err)
			}
			if _, err := e.WorkshopEquipmentQuoteForActivePlayer(ctx, uid, ""); err == nil {
				t.Fatal("relogin kept old workshop selection")
			}
		})
	}
}

func TestEquipmentSelectionAtomicRollbackAndConcurrentRetry(t *testing.T) {
	e := equipTest(t)
	ctx := t.Context()
	uid := e.sess.Userid
	r := e.rule(t, 2, 100)
	row := e.item(t, "spin_5691_plus1")
	other := e.item(t, "tele_10174_5")
	refuseQuote := func(uid int64, guid string) {
		t.Helper()
		if _, err := e.WorkshopEquipmentQuoteForActivePlayer(ctx, uid, guid); err == nil {
			t.Fatal("unselected item offered")
		}
	}
	refuseQuote(uid, row.GUID)
	e.diag(t, row.GUID)
	e.diag(t, other.GUID)
	refuseQuote(uid, row.GUID)
	e.diag(t, row.GUID)
	nativeWorkshopCall(t, enhancementFixture{Server: e.Server, sess: e.sess}, 1, 8, proto.Args524(proto.StrVal("workshop_01")), true)
	refuseQuote(uid, "")
	e.diag(t, row.GUID)
	refuseQuote(uid+1, row.GUID)
	original := e.q(t, "")
	if _, err := e.DB.SQL.Exec("UPDATE item SET rig_guid=? WHERE guid=?", other.GUID, row.GUID); err != nil {
		t.Fatal(err)
	}
	if q := e.q(t, ""); q.Eligible {
		t.Fatal("mounted item eligible")
	}
	if _, err := e.DB.SQL.Exec("UPDATE item SET rig_guid=NULL WHERE guid=?", row.GUID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.SQL.Exec("UPDATE profile SET silver=0 WHERE uid=?", uid); err != nil {
		t.Fatal(err)
	}
	if q := e.q(t, ""); q.Eligible || q.Reason != "银币不足" {
		t.Fatal("wallet not checked", q)
	}
	if _, err := e.DB.SQL.Exec("UPDATE profile SET silver=? WHERE uid=?", original.SilverCents, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.SQL.Exec("UPDATE item SET container='house' WHERE item_id=? AND uid=?", enhanceStone, uid); err != nil {
		t.Fatal(err)
	}
	if q := e.q(t, ""); q.Eligible || q.Reason != "强化石不足" {
		t.Fatal("unavailable stones offered", q)
	}
	if _, err := e.DB.SQL.Exec("UPDATE item SET container='backpack' WHERE item_id=? AND uid=?", enhanceStone, uid); err != nil {
		t.Fatal(err)
	}
	// Force an error after both the wallet debit and instance swap.
	if _, err := e.DB.SQL.Exec("CREATE TRIGGER deny_equipment_receipt BEFORE INSERT ON workshop_enhance_attempt BEGIN SELECT RAISE(ABORT,'testing rollback'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "rollback", r); err == nil {
		t.Fatal("forced failure committed")
	}
	if got := e.q(t, ""); got != original {
		t.Fatalf("partial mutation after rollback: %+v", got)
	}
	if _, err := e.DB.SQL.Exec("DROP TRIGGER deny_equipment_receipt"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var got [4]WorkshopEnhanceResult
	var errs [4]error
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, row.GUID, "same-attempt", r)
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i].Status != "success" || !reflect.DeepEqual(got[i], got[0]) {
			t.Fatalf("concurrent retries: %+v %v", got, errs)
		}
	}
	var n int
	if err := e.DB.SQL.QueryRow("SELECT COUNT(*) FROM workshop_enhance_attempt WHERE uid=?", uid).Scan(&n); err != nil || n != 1 {
		t.Fatalf("receipt count %d %v", n, err)
	}
	e.diag(t, got[0].NewGUID)
	after := e.q(t, "")
	if after.StoneCount != original.StoneCount-r.Stones || after.SilverCents != original.SilverCents-r.SilverCents {
		t.Fatal("charged more than once")
	}
}

func TestEquipmentWorkshopKeepsInstalledPartsWithinModelAndTier(t *testing.T) {
	e := equipTest(t)
	ctx := t.Context()
	uid := e.sess.Userid
	if err := e.DB.UpdateBalance(ctx, uid, 10_000_000, 0, 0); err != nil {
		t.Fatal(err)
	}
	base := e.item(t, "elcon_6003")
	f := enhancementFixture{Server: e.Server, sess: e.sess}
	early := workshopOrderRequest(base.GUID, workshopOrderLine(9, "reef_fb_cnvEG84_plus1"))
	nativeWorkshopCall(t, f, 3, 1, early, false)
	nativeWorkshopCall(t, f, 4, 2, early, false)
	diag := e.diag(t, base.GUID)
	for _, p := range diag.Fields[1].Val.Items {
		for _, j := range p.Fields[5].Val.Items {
			if v := j.Fields[0].Str; v != nil && strings.Contains(*v, "_plus") {
				t.Fatal("normal base workshop offered a progression part", *v)
			}
		}
	}
	base = e.item(t, "elcon_6003_plus1")
	r := e.rule(t, 2, 100)
	// A non-upgraded slot keeps its customer's installed oil, GUID, marks,
	// while replaced stock brake/motor slots use the next template.
	oil := "tama_reel_oil"
	ok, _ := runWorkshopOrderViaDispatch(t, e.Server, workshopOrderRequest(base.GUID, workshopOrderLine(10, oil)))
	if !ok {
		t.Fatal("oil change failed")
	}
	before := mustItem(t, e.DB, base.GUID)
	fields := snapshotFields(t, before.FieldsJSON)
	oi, _ := snapshotPart(t, e.Server, fields, 10)
	og := oi.Fields[fieldIdxByCS(oi.Class, csGUID)].Hex
	marks := fieldIdxByCS(before.WireClass, csItemMarks)
	fields[marks].Num = ptrU64(17)
	if err := e.DB.UpdateItemFields(ctx, before.GUID, snapshotJSON(t, fields), before.Qty, before.Durability, before.Workmanship, before.RigGUID); err != nil {
		t.Fatal(err)
	}
	e.diag(t, base.GUID)
	res, err := e.WorkshopEquipmentConfirmForActivePlayer(ctx, uid, base.GUID, "model", r)
	if err != nil {
		t.Fatal(err)
	}
	up := mustItem(t, e.DB, res.NewGUID)
	fs := snapshotFields(t, up.FieldsJSON)
	newOil, d := snapshotPart(t, e.Server, fs, 10)
	if d.ItemID != oil || newOil.Fields[fieldIdxByCS(newOil.Class, csGUID)].Hex != og || fs[marks].U64() != 17 {
		t.Fatal("lost user oil or marks")
	}
	for _, wrong := range []string{"reef_fb_cnvEG84_plus3", "fricbrake_5836_plus2"} {
		nativeWorkshopCall(t, f, 3, 4, workshopOrderRequest(up.GUID, workshopOrderLine(9, wrong)), false)
	}
	// Installing the original non-upgraded brake is a legal normal service,
	// but +3 must never silently remove it. Restoring the current-tier brake
	// through the normal workshop restores eligibility.
	body := workshopOrderRequest(up.GUID, workshopOrderLine(9, "reef_fb_cnvEG84"))
	if ok, _ = runWorkshopOrderViaDispatch(t, e.Server, body); !ok {
		t.Fatal("standard brake replacement failed")
	}
	e.diag(t, up.GUID)
	if q := e.q(t, ""); q.Eligible || !strings.Contains(q.Reason, "原配") {
		t.Fatalf("aftermarket brake silently replaced %+v", q)
	}
	body = workshopOrderRequest(up.GUID, workshopOrderLine(9, "reef_fb_cnvEG84_plus2"))
	if ok, _ = runWorkshopOrderViaDispatch(t, e.Server, body); !ok {
		t.Fatal("cannot restore upgraded brake")
	}
	e.diag(t, up.GUID)
	if q := e.q(t, ""); !q.Eligible {
		t.Fatalf("current-tier factory repair not accepted %+v", q)
	}
}
