package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestEnhancementRuleTransactionalLevelRead(t *testing.T) {
	ctx := t.Context()
	db, err := Open(filepath.Join(t.TempDir(), "rules.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	rules, err := db.GetEnhancementRules(ctx)
	if err != nil || len(rules) != 10 {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	want := []EnhancementRule{
		{1, 3, 10_000, 70, 5},
		{2, 10, 1_000_000, 90, 5},
		{3, 20, 5_000_000, 80, 5},
		{4, 30, 10_000_000, 70, 5},
		{5, 40, 20_000_000, 60, 5},
		{6, 50, 30_000_000, 50, 5},
		{7, 60, 40_000_000, 40, 5},
		{8, 70, 50_000_000, 30, 5},
		{9, 80, 60_000_000, 20, 5},
		{10, 90, 70_000_000, 10, 5},
	}
	for i, rule := range rules {
		if rule != want[i] {
			t.Fatalf("default rule at +%d = %+v, want %+v", i+1, rule, want[i])
		}
		if err := rule.validate(); err != nil {
			t.Fatalf("default rule at +%d cannot be saved in admin: %v", i+1, err)
		}
	}
	saved := rules[9]
	saved.Stones = 45
	if err := db.SetEnhancementRule(ctx, saved, "tester"); err != nil {
		t.Fatal(err)
	}
	staged := saved
	staged.SuccessPercent = 44
	raw, err := json.Marshal(staged)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE tunables SET value=? WHERE key=?", string(raw), "equipment_enhancement_level_10"); err != nil {
		t.Fatal(err)
	}
	if seen, err := GetEnhancementRuleTx(ctx, tx, 10); err != nil || seen != staged {
		t.Fatalf("transactional +10: %+v, %v", seen, err)
	}
	if seen, err := GetEnhancementRuleTx(ctx, tx, 1); err != nil || seen != rules[0] {
		t.Fatalf("transactional +1: %+v, %v", seen, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if seen, err := db.GetEnhancementRule(ctx, 10); err != nil || seen != saved {
		t.Fatalf("after rollback: %+v, %v", seen, err)
	}
}
