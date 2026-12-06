package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Account 游戏账号：管理后台创建，username+password_hash 认证，userid 关联玩家档案。
type Account struct {
	ID               int64
	Userid           int64
	Username         string
	PasswordHash     string
	GamePasswordHash string
	Status           string
	CreatedTS        int64
	UpdatedTS        int64
}

// useridSeqKey 共享 userid 计数器在 kv 表中的键（与 gateway 登录签发同源）。
const useridSeqKey = "userid_seq"

// Keep the legacy sequence clear of UIDs reserved by web registration.
const nextUseridSQL = `
		INSERT INTO kv(k, v) VALUES(?, '1')
		ON CONFLICT (k) DO UPDATE SET v = CAST((
			WITH RECURSIVE candidates(uid) AS (
				VALUES(CAST(kv.v AS INTEGER) + 1)
				UNION ALL
				SELECT uid + 1 FROM candidates
				WHERE EXISTS (SELECT 1 FROM registration_code WHERE redeemed_uid=uid)
			)
			SELECT max(uid) FROM candidates
		) AS TEXT)
		WHERE v GLOB '[0-9]*' AND v NOT GLOB '*[^0-9]*'
		RETURNING CAST(v AS INTEGER)`

// NextUserid 分配下一个全局 userid。取当前值与写回新值必须是同一条语句，
// 否则并发调用会读到同一个旧值；用 UPSERT 自增，由 SQLite 写事务串行化。
func (d *DB) NextUserid(ctx context.Context) (int64, error) {
	var next int64
	err := d.SQL.QueryRowContext(ctx, nextUseridSQL, useridSeqKey).Scan(&next)
	if errors.Is(err, sql.ErrNoRows) {
		// 既有值不是十进制整数时不执行自增：CAST 会把异常值当成 0，写回即把
		// 计数器重置回 1，新账号会与既有玩家撞号。这种情况报错并保留原值。
		if v, ok, gerr := d.KVGet(ctx, useridSeqKey); gerr == nil && ok {
			return 0, fmt.Errorf("userid 计数器 %q 不是十进制整数，拒绝重置", v)
		}
	}
	if err != nil {
		return 0, fmt.Errorf("分配 userid 序号: %w", err)
	}
	if next <= 0 {
		return 0, fmt.Errorf("分配 userid 序号: 得到非法值 %d", next)
	}
	return next, nil
}

// CreateAccount 在一个 IMMEDIATE 事务中分配 uid、建档并写入账号，避免半截账号。
func (d *DB) CreateAccount(ctx context.Context, username, passwordHash string) (*Account, error) {
	return d.CreateAccountWithGameCredential(ctx, username, passwordHash, "")
}

// CreateAccountWithGameCredential writes both password formats in the account transaction.
func (d *DB) CreateAccountWithGameCredential(ctx context.Context, username, passwordHash, gamePasswordHash string) (*Account, error) {
	conn, err := d.SQL.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取建号事务连接: %w", err)
	}
	defer conn.Close()
	committed := false
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return nil, fmt.Errorf("开始建号事务: %w", err)
	}
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	var uid int64
	if err := conn.QueryRowContext(ctx, nextUseridSQL, useridSeqKey).Scan(&uid); err != nil {
		return nil, fmt.Errorf("分配 userid 序号: %w", err)
	}
	now := time.Now().Unix()
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO profile(uid, name, created_ts, updated_ts)
		VALUES(?, '', ?, ?)
		ON CONFLICT(uid) DO NOTHING`, uid, now, now); err != nil {
		return nil, fmt.Errorf("建立玩家档案: %w", err)
	}
	var id int64
	if err := conn.QueryRowContext(ctx, `
		INSERT INTO account(username, password_hash, game_password_hash, userid, status, created_ts, updated_ts)
		VALUES(?, ?, ?, ?, 'active', ?, ?)
		RETURNING id`, username, passwordHash, gamePasswordHash, uid, now, now).Scan(&id); err != nil {
		return nil, fmt.Errorf("写入账号 %q: %w", username, err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return nil, fmt.Errorf("提交建号事务: %w", err)
	}
	committed = true
	return &Account{ID: id, Userid: uid, Username: username, PasswordHash: passwordHash, GamePasswordHash: gamePasswordHash,
		Status: "active", CreatedTS: now, UpdatedTS: now}, nil
}

// AccountByUsername 按用户名取账号；不存在返回 sql.ErrNoRows。
func (d *DB) AccountByUsername(ctx context.Context, username string) (*Account, error) {
	a := &Account{}
	err := d.SQL.QueryRowContext(ctx, `
		SELECT id, userid, username, password_hash, game_password_hash, status, created_ts, updated_ts
		FROM account WHERE username=?`, username).
		Scan(&a.ID, &a.Userid, &a.Username, &a.PasswordHash, &a.GamePasswordHash, &a.Status, &a.CreatedTS, &a.UpdatedTS)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// AccountByID 按主键取账号；不存在返回 sql.ErrNoRows。
func (d *DB) AccountByID(ctx context.Context, id int64) (*Account, error) {
	a := &Account{}
	err := d.SQL.QueryRowContext(ctx, `
		SELECT id, userid, username, password_hash, game_password_hash, status, created_ts, updated_ts
		FROM account WHERE id=?`, id).
		Scan(&a.ID, &a.Userid, &a.Username, &a.PasswordHash, &a.GamePasswordHash, &a.Status, &a.CreatedTS, &a.UpdatedTS)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// ListAccounts 列出全部账号（管理后台用），按创建顺序。
func (d *DB) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT id, userid, username, password_hash, game_password_hash, status, created_ts, updated_ts
		FROM account ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Userid, &a.Username, &a.PasswordHash, &a.GamePasswordHash,
			&a.Status, &a.CreatedTS, &a.UpdatedTS); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAccountStatus 启用/禁用账号；禁用后其 IP 绑定立即失效（BoundUserid 联查 status）。
func (d *DB) SetAccountStatus(ctx context.Context, id int64, status string) error {
	if status != "active" && status != "disabled" {
		return fmt.Errorf("非法账号状态 %q", status)
	}
	res, err := d.SQL.ExecContext(ctx,
		`UPDATE account SET status=?, updated_ts=? WHERE id=?`, status, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetAccountPassword 重置账号密码哈希。
func (d *DB) SetAccountPassword(ctx context.Context, id int64, passwordHash string) error {
	return d.SetAccountPasswordHashes(ctx, id, passwordHash, "")
}

// SetAccountPasswordHashes changes both verifiers atomically.
func (d *DB) SetAccountPasswordHashes(ctx context.Context, id int64, passwordHash, gamePasswordHash string) error {
	res, err := d.SQL.ExecContext(ctx,
		`UPDATE account SET password_hash=?, game_password_hash=?, updated_ts=? WHERE id=?`, passwordHash, gamePasswordHash, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// EnrollGameCredential fills the missing verifier only if the verified password is still current.
func (d *DB) EnrollGameCredential(ctx context.Context, id int64, verifiedHash, gamePasswordHash string) error {
	_, err := d.SQL.ExecContext(ctx, `
		UPDATE account SET game_password_hash=?, updated_ts=?
		WHERE id=? AND status='active' AND password_hash=? AND game_password_hash=''`,
		gamePasswordHash, time.Now().Unix(), id, verifiedHash)
	return err
}

// BindAccountIP 把来源 IP 绑定到账号（滑动过期）。同一 IP 被第二个账号绑定时
// 后绑定者胜出——熟人圈共用出口 IP 的取舍见 spec Further Notes。
func (d *DB) BindAccountIP(ctx context.Context, accountID int64, ip string, ttl time.Duration) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO account_binding(ip, account_id, expires_ts) VALUES(?, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET account_id=excluded.account_id, expires_ts=excluded.expires_ts`,
		ip, accountID, time.Now().Add(ttl).Unix())
	return err
}

// BoundUserid 查来源 IP 当前绑定到的可用账号 uid；未绑定、已过期或账号禁用均不命中。
func (d *DB) BoundUserid(ctx context.Context, ip string, now time.Time) (int64, bool, error) {
	var uid int64
	err := d.SQL.QueryRowContext(ctx, `
		SELECT a.userid FROM account_binding b
		JOIN account a ON a.id=b.account_id
		WHERE b.ip=? AND b.expires_ts>? AND a.status='active'`,
		ip, now.Unix()).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return uid, true, nil
}
