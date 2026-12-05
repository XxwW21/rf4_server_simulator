package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

const (
	CompetitionSilver = 1
	CompetitionGold   = 2
)

var (
	ErrCompetitionAlreadyEntered = errors.New("请先退出或确认当前比赛")
	ErrCompetitionPassword       = errors.New("比赛密码错误")
	ErrCompetitionPremium        = errors.New("只有高级订阅玩家可以创建密码比赛")
	ErrCompetitionLevel          = errors.New("玩家等级不符合比赛要求")
	ErrCompetitionBudget         = errors.New("超过今日参赛费上限")
	ErrCompetitionFunds          = errors.New("余额不足，无法支付参赛费")
	ErrCompetitionNotReady       = errors.New("至少两人参赛，且其他选手必须准备完毕")
	ErrCompetitionTeam           = errors.New("该比赛需要两支非空队伍")
	ErrCompetitionTermsLocked    = errors.New("报名费、币种及密码设置在创建后锁定")
)

type CompetitionRules struct {
	Version      int      `json:"version,omitempty"`
	Format       int64    `json:"format,omitempty"`
	WinCond      int64    `json:"win_cond"`
	MinLevel     int64    `json:"min_level,omitempty"`
	MaxLevel     int64    `json:"max_level,omitempty"`
	Currency     int64    `json:"currency,omitempty"`
	Fee          int64    `json:"fee,omitempty"`
	PasswordHash string   `json:"password_hash,omitempty"`
	Species      []string `json:"species,omitempty"`
	Tackle       int64    `json:"tackle,omitempty"`
	Rig          int64    `json:"rig,omitempty"`
	Rod          int64    `json:"rod,omitempty"`
	Power        int64    `json:"power,omitempty"`
}

func (c *Competition) Rules() CompetitionRules {
	r := CompetitionRules{Format: 1, WinCond: 2, MinLevel: 1, MaxLevel: 80}
	_ = json.Unmarshal([]byte(c.CondJSON), &r)
	return r
}

func (r CompetitionRules) Teams() bool { return r.Format == 2 || r.Format == 3 }

// CheckStart checks the roster requirements during registration.
func (r CompetitionRules) CheckStart(members []CompetitionMember) error {
	if len(members) < 2 {
		return ErrCompetitionNotReady
	}
	var first, second int
	for _, m := range members {
		if !m.Ready {
			return ErrCompetitionNotReady
		}
		switch m.Team {
		case 1:
			first++
		case 2:
			second++
		}
	}
	if r.Teams() && (first == 0 || second == 0 || len(members) != first+second) {
		return ErrCompetitionTeam
	}
	return nil
}

// The random room ID salts the password verifier. Passwords never enter room DTOs.
func CompetitionPasswordHash(room, password string) string {
	sum := sha256.Sum256([]byte(room + "\x00" + password))
	return hex.EncodeToString(sum[:])
}

func competitionHasPassword(c *Competition, r CompetitionRules, password string) bool {
	return r.PasswordHash == "" || subtle.ConstantTimeCompare([]byte(r.PasswordHash),
		[]byte(CompetitionPasswordHash(c.ID, password))) == 1
}

func ensureNoOtherCompetition(ctx context.Context, tx *sql.Tx, compID string, uid int64) error {
	var exists bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM competition_member m JOIN competition c ON c.id=m.comp_id
		WHERE m.uid=? AND c.id<>? AND (c.state IN (1,2,5) OR (c.state=3
		AND NOT EXISTS (SELECT 1 FROM competition_ack a WHERE a.uid=m.uid AND a.comp_id=c.id))))`, uid, compID).Scan(&exists)
	if err == nil && exists {
		return ErrCompetitionAlreadyEntered
	}
	return err
}

func authorizeCompetitionEntry(ctx context.Context, tx *sql.Tx, c *Competition, r CompetitionRules, uid int64, now time.Time, creating bool) error {
	if err := ensureNoOtherCompetition(ctx, tx, c.ID, uid); err != nil {
		return err
	}
	var level, membership, expires int64
	if err := tx.QueryRowContext(ctx, `SELECT level,membership,membership_exp FROM profile WHERE uid=? AND banned=0`, uid).
		Scan(&level, &membership, &expires); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrCompetitionLevel
		}
		return err
	}
	premium := MembershipAt(membership, expires, now.Unix()).Active
	if creating && r.PasswordHash != "" && !premium {
		return ErrCompetitionPremium
	}
	if level < r.MinLevel || level > r.MaxLevel || (r.Fee > 0 && level < 10) {
		return ErrCompetitionLevel
	}
	if r.Fee == 0 {
		return nil
	}
	if r.Currency == CompetitionSilver {
		remaining, err := competitionSilverBudget(ctx, tx, uid, premium, now)
		if err != nil {
			return err
		}
		if r.Fee > remaining {
			return ErrCompetitionBudget
		}
	}
	if err := CompetitionWalletTx(ctx, tx, uid, r.Currency, -r.Fee, c.ID, "competition_entry"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO competition_ticket(comp_id,uid,currency,amount,paid_ts)
		VALUES(?,?,?,?,?) ON CONFLICT(comp_id,uid) DO UPDATE SET currency=excluded.currency,amount=excluded.amount,
		paid_ts=excluded.paid_ts,refunded_ts=0`, c.ID, uid, r.Currency, r.Fee, unixCompetitionTime(now))
	return err
}

func unixCompetitionTime(now time.Time) float64 { return float64(now.UnixNano()) / 1e9 }

type competitionBudgetReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func competitionSilverBudget(ctx context.Context, reader competitionBudgetReader, uid int64, premium bool, now time.Time) (int64, error) {
	var paid int64
	err := reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM competition_ticket
		WHERE uid=? AND currency=1 AND paid_ts>=? AND refunded_ts=0`, uid,
		now.UTC().Truncate(24*time.Hour).Unix()).Scan(&paid)
	limit := int64(5000)
	if premium {
		limit = 30000
	}
	return max(0, limit-paid), err
}

func (d *DB) CompetitionSilverBudget(ctx context.Context, uid int64, premium bool, now time.Time) (int64, error) {
	return competitionSilverBudget(ctx, d.SQL, uid, premium, now)
}

// CompetitionWalletTx applies a strictly scoped wallet delta and its ledger row in the caller's transaction.
func CompetitionWalletTx(ctx context.Context, tx *sql.Tx, uid, currency, amount int64, compID, kind string) error {
	var silver, gold int64
	switch currency {
	case CompetitionSilver:
		silver = amount
	case CompetitionGold:
		gold = amount
	default:
		return ErrCompetitionTermsLocked
	}
	now := unixCompetitionTime(time.Now())
	res, err := tx.ExecContext(ctx, `UPDATE profile SET silver=silver+?,gold=gold+?,updated_ts=?
		WHERE uid=? AND silver+?>=0 AND gold+?>=0`, silver, gold, now, uid, silver, gold)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCompetitionFunds
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO txn(uid,ts,kind,silver_delta,gold_delta,note) VALUES(?,?,?,?,?,?)`,
		uid, now, kind, silver, gold, compID)
	return err
}

func refundCompetitionTickets(ctx context.Context, tx *sql.Tx, compID string, uid int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT uid,currency,amount FROM competition_ticket
		WHERE comp_id=? AND (?=0 OR uid=?) AND refunded_ts=0`, compID, uid, uid)
	if err != nil {
		return err
	}
	var tickets [][3]int64
	for rows.Next() {
		var t [3]int64
		if err := rows.Scan(&t[0], &t[1], &t[2]); err != nil {
			rows.Close()
			return err
		}
		tickets = append(tickets, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, t := range tickets {
		if err := CompetitionWalletTx(ctx, tx, t[0], t[1], t[2], compID, "competition_refund"); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE competition_ticket SET refunded_ts=?
		WHERE comp_id=? AND (?=0 OR uid=?) AND refunded_ts=0`, unixCompetitionTime(time.Now()), compID, uid, uid)
	return err
}
