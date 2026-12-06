package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	registrationUIDStart = 100000
	registrationUIDCount = 900000
	registrationSilver   = 100000 // 银币百分位，1000 银币。
)

var (
	ErrRegistrationCode = errors.New("注册码无效或已使用")
	ErrUsernameTaken    = errors.New("用户名已存在")
	ErrRegistrationFull = errors.New("六位 UID 已用尽")
)

func registrationCodeHash(code string) string {
	hash := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(code))))
	return hex.EncodeToString(hash[:])
}

// CreateRegistrationCode returns the plaintext once and saves only its hash.
func (d *DB) CreateRegistrationCode(ctx context.Context, admin string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:])
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var id int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO registration_code(code_hash,created_ts) VALUES(?,?) RETURNING id`,
		registrationCodeHash(code), time.Now().Unix()).Scan(&id); err != nil {
		return "", err
	}
	if err := d.AuditLogWriteTx(ctx, tx, admin, "registration_code_create", fmt.Sprint(id), ""); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return code, nil
}

// RegistrationCodeAvailable rejects invalid codes before expensive password hashing.
func (d *DB) RegistrationCodeAvailable(ctx context.Context, code string) (bool, error) {
	var available bool
	err := d.SQL.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM registration_code WHERE code_hash=? AND redeemed_uid IS NULL)`,
		registrationCodeHash(code)).Scan(&available)
	return available, err
}

// RegisterAccount claims the code, creates both account records and credits the starting balance atomically.
func (d *DB) RegisterAccount(ctx context.Context, code, username, passwordHash, gamePasswordHash string) (int64, error) {
	start, err := rand.Int(rand.Reader, big.NewInt(registrationUIDCount))
	if err != nil {
		return 0, err
	}

	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	// This write locks the code before reading the UID pool. The claim only persists at commit.
	var codeID int64
	err = tx.QueryRowContext(ctx, `
		UPDATE registration_code SET created_ts=created_ts
		WHERE code_hash=? AND redeemed_uid IS NULL
		RETURNING id`, registrationCodeHash(code)).Scan(&codeID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrRegistrationCode
	}
	if err != nil {
		return 0, err
	}

	uid, err := availableRegistrationUID(ctx, tx, registrationUIDStart+start.Int64())
	if err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO profile(uid,name,silver,created_ts,updated_ts) VALUES(?,?,?,?,?)`,
		uid, username, registrationSilver, now, now); err != nil {
		return 0, err
	}

	var accountID int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO account(username,password_hash,game_password_hash,userid,created_ts,updated_ts)
		VALUES(?,?,?,?,?,?) ON CONFLICT(username) DO NOTHING RETURNING id`,
		username, passwordHash, gamePasswordHash, uid, now, now).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrUsernameTaken
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO txn(uid,ts,kind,silver_delta,note) VALUES(?,?,?,?,?)`,
		uid, now, "registration_credit", registrationSilver, "注册初始银币"); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE registration_code SET redeemed_uid=?, redeemed_ts=? WHERE id=?`,
		uid, now, codeID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return uid, nil
}

// Start at a random number and wrap once through the six-digit space on collision.
func availableRegistrationUID(ctx context.Context, tx *sql.Tx, start int64) (int64, error) {
	var uid int64
	err := tx.QueryRowContext(ctx, `
		WITH RECURSIVE candidates(uid, checked) AS (
			VALUES(?1, 1)
			UNION ALL
			SELECT ?2 + (uid - ?2 + 1) % ?3, checked + 1 FROM candidates WHERE checked < ?3
		)
		SELECT candidate.uid FROM candidates candidate
		WHERE NOT EXISTS (SELECT 1 FROM profile WHERE uid=candidate.uid)
		  AND NOT EXISTS (SELECT 1 FROM account WHERE userid=candidate.uid)
		  AND NOT EXISTS (SELECT 1 FROM registration_code WHERE redeemed_uid=candidate.uid)
		  AND NOT EXISTS (SELECT 1 FROM kv WHERE k='player-deleted/' || candidate.uid)
		LIMIT 1`, start, registrationUIDStart, registrationUIDCount).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrRegistrationFull
	}
	return uid, err
}
