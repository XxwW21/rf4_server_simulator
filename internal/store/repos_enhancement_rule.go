package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	MaxEnhancementLevel    = 10
	enhancementRulePrefix  = "equipment_enhancement_level_"
	EnhancementRuleTunable = enhancementRulePrefix + "1" // Original +1 setting.
)

var enhancementEquipmentBases = [...]string{"elcon_6003", "boatr_10222_SBH80_100", "spin_5691", "carp_10140_13_4_50"}
var defaultEnhancementSilver = [MaxEnhancementLevel - 1]int64{
	10_000, 50_000, 100_000, 200_000, 300_000, 400_000, 500_000, 600_000, 700_000,
}

func EnhancementEquipmentBaseIDs() []string {
	return append([]string(nil), enhancementEquipmentBases[:]...)
}

func EnhancementEquipmentLevel(id string) (base string, level int, ok bool) {
	for _, base := range enhancementEquipmentBases {
		if id == base {
			return base, 0, true
		}
		if suffix, ok := strings.CutPrefix(id, base+"_plus"); ok {
			level, err := strconv.Atoi(suffix)
			if err == nil && level > 0 && level <= MaxEnhancementLevel && strconv.Itoa(level) == suffix {
				return base, level, true
			}
		}
	}
	return "", 0, false
}

func enhancementKey(level int) string { return enhancementRulePrefix + strconv.Itoa(level) }

// IsEnhancementRuleTunable identifies settings managed by the validated rule editor.
func IsEnhancementRuleTunable(key string) bool { return strings.HasPrefix(key, enhancementRulePrefix) }

func validateEnhancementLevel(level int) error {
	if level < 1 || level > MaxEnhancementLevel {
		return validationError("enhancement_level", "目标强化等级须为 +1 至 +10")
	}
	return nil
}

type EnhancementRule struct {
	TargetLevel        int   `json:"targetLevel"`
	Stones             int64 `json:"stones"`
	SilverCents        int64 `json:"silverCents"`
	SuccessPercent     int   `json:"successPercent"`
	FailureWearPercent int   `json:"failureWearPercent"`
}

func (rule EnhancementRule) validate() error {
	if err := validateEnhancementLevel(rule.TargetLevel); err != nil {
		return err
	}
	switch {
	case rule.Stones < 1 || rule.Stones > math.MaxInt32:
		return validationError("enhancement_stones", "强化石数量须在 1 至 2147483647 之间")
	case rule.SilverCents < 1 || rule.SilverCents > MaxGameStorePrice:
		return validationError("enhancement_silver", "银币费用须在 0.01 至 1000000 之间，最多两位小数")
	case rule.SuccessPercent < 0 || rule.SuccessPercent > 100:
		return validationError("enhancement_chance", "成功率须为 0 至 100 的整数")
	case rule.FailureWearPercent < 0 || rule.FailureWearPercent > 99 || (rule.SuccessPercent < 100 && rule.FailureWearPercent == 0):
		return validationError("enhancement_wear", "失败磨损须为 1 至 99 个百分点的整数，成功率 100% 时可填 0")
	}
	return nil
}

// UnmarshalJSON distinguishes an explicit zero from a missing or null percentage.
func (rule *EnhancementRule) UnmarshalJSON(data []byte) error {
	type fields EnhancementRule
	decoded := fields{SuccessPercent: -1, FailureWearPercent: -1}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*rule = EnhancementRule(decoded)
	return nil
}

func (d *DB) GetEnhancementRule(ctx context.Context, level int) (EnhancementRule, error) {
	return GetEnhancementRuleTx(ctx, d.SQL, level)
}

// GetEnhancementRules reads the shared schedule for the admin editor in one snapshot.
func (d *DB) GetEnhancementRules(ctx context.Context) ([]EnhancementRule, error) {
	tx, err := d.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rules := make([]EnhancementRule, MaxEnhancementLevel)
	for i := range rules {
		rules[i], err = GetEnhancementRuleTx(ctx, tx, i+1)
		if err != nil {
			return nil, err
		}
	}
	return rules, tx.Commit()
}

// GetEnhancementRuleTx reads one complete rule on the caller's transaction or connection.
func GetEnhancementRuleTx(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, level int) (EnhancementRule, error) {
	if err := validateEnhancementLevel(level); err != nil {
		return EnhancementRule{}, err
	}
	var raw string
	err := db.QueryRowContext(ctx, "SELECT value FROM tunables WHERE key=?", enhancementKey(level)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		if level == 1 {
			// The original single-rod test still uses its own +1 rule.
			return EnhancementRule{TargetLevel: 1, Stones: 3, SilverCents: 10_000, SuccessPercent: 70, FailureWearPercent: 5}, nil
		}
		return EnhancementRule{
			TargetLevel:        level,
			Stones:             10 * int64(level-1),
			SilverCents:        100 * defaultEnhancementSilver[level-2],
			SuccessPercent:     100 - 10*(level-1),
			FailureWearPercent: 5,
		}, nil
	}
	if err != nil {
		return EnhancementRule{}, err
	}
	var rule EnhancementRule
	if err := json.Unmarshal([]byte(raw), &rule); err != nil {
		return EnhancementRule{}, err
	}
	if rule.TargetLevel != level {
		return EnhancementRule{}, errors.New("强化规则中的目标等级与配置键不一致")
	}
	return rule, rule.validate()
}

func (d *DB) SetEnhancementRule(ctx context.Context, rule EnhancementRule, admin string) error {
	if err := rule.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(rule)
	if err != nil {
		return err
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key := enhancementKey(rule.TargetLevel)
	if _, err := tx.ExecContext(ctx, `INSERT INTO tunables(key,value,updated_by,updated_ts) VALUES(?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_by=excluded.updated_by, updated_ts=excluded.updated_ts`,
		key, string(data), admin, time.Now().Unix()); err != nil {
		return err
	}
	if err := d.AuditLogWriteTx(ctx, tx, admin, "enhancement_rule", key, string(data)); err != nil {
		return err
	}
	return tx.Commit()
}
