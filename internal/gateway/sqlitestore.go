package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"rf4server/internal/limitedgear"
	"rf4server/internal/store"
)

// SQLiteStore 会话凭据与重连接管的本地存储实现（共享 SQLite 文件，WAL 并发）。
// 生产与本地单机同用；MemStore 仅供测试。
type SQLiteStore struct {
	DB  *store.DB
	log *slog.Logger
}

// NewSQLiteStore 构建本地存储。
func NewSQLiteStore(db *store.DB, log *slog.Logger) *SQLiteStore {
	return &SQLiteStore{DB: db, log: log}
}

func (s *SQLiteStore) requiresEquipmentPack(ctx context.Context, info TokenInfo) (bool, error) {
	var required bool
	err := s.DB.SQL.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM item WHERE uid=? AND (
			(NOT ? AND item_id=?) OR
			(NOT ? AND item_id=?) OR
			(NOT ? AND item_id IN (?,?,?,?,?))
		)
	)`, info.Userid, info.BraidPack, limitedgear.Braid, info.BloodyHookPack, limitedgear.BloodyHook,
		info.EquipmentPack, limitedgear.Rod, limitedgear.Reel, limitedgear.Guide, limitedgear.Drag, limitedgear.Motor).Scan(&required)
	return required, err
}

func (s *SQLiteStore) SaveToken(ctx context.Context, token string, info TokenInfo, ttl time.Duration) error {
	b, err := json.Marshal(info)
	if err != nil {
		return err
	}
	_, err = s.DB.SQL.ExecContext(ctx, `
		INSERT INTO gw_token(token, info_json, expires) VALUES(?,?,?)
		ON CONFLICT (token) DO UPDATE SET info_json=?, expires=?`,
		token, string(b), time.Now().Add(ttl).Unix(),
		string(b), time.Now().Add(ttl).Unix())
	return err
}

func (s *SQLiteStore) LookupToken(ctx context.Context, token string) (TokenInfo, bool, error) {
	var infoJSON string
	var expiresF float64 // gw_token.expires 列是 REAL，SQLite 读回 float64
	err := s.DB.SQL.QueryRowContext(ctx,
		`SELECT info_json, expires FROM gw_token WHERE token=?`, token).Scan(&infoJSON, &expiresF)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// 客户端可能回传 logintoken（登录 XML 里的 token 前 64 字符）——
			// 前缀映射回完整 token 再取
			return s.lookupByPrefix(ctx, token)
		}
		return TokenInfo{}, false, err
	}
	return decodeTokenInfo(infoJSON, expiresF)
}

// lookupByPrefix 前缀匹配（token 以 logintoken 开头）。
//
// 入口先拒绝客户端输入里的 LIKE 通配符；查询层再用 substr 做字面前缀比较。
// 两层独立防线各自都有测试：LIKE 会把 % 和 _ 当成通配符，于是 %|%|1000001|%
// 这类伪造串能命中任意已签发记录、冒用他人 uid。
func (s *SQLiteStore) lookupByPrefix(ctx context.Context, prefix string) (TokenInfo, bool, error) {
	if len(prefix) < 8 || hasTokenWildcard(prefix) {
		return TokenInfo{}, false, nil
	}
	return s.lookupByLiteralPrefix(ctx, prefix)
}

// lookupByLiteralPrefix 执行前缀查询本身，调用方负责先做入口校验。
// 单独拆出查询层是为了让测试能在入口 guard 开启时直接锁定 SQL 语义：
// 若这里退回 LIKE ?||'%'，含 % 或 _ 的伪造前缀会重新命中任意已签发记录。
func (s *SQLiteStore) lookupByLiteralPrefix(ctx context.Context, prefix string) (TokenInfo, bool, error) {
	var infoJSON string
	var expiresF float64
	err := s.DB.SQL.QueryRowContext(ctx,
		`SELECT info_json, expires FROM gw_token WHERE substr(token,1,?)=? AND length(token)>? ORDER BY expires DESC LIMIT 1`,
		len(prefix), prefix, len(prefix)).Scan(&infoJSON, &expiresF)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return TokenInfo{}, false, nil // 无前缀命中
		}
		// 读库真出错必须报出去：realtime 靠 err 区分「查询异常」与「未登记」。
		return TokenInfo{}, false, err
	}
	return decodeTokenInfo(infoJSON, expiresF)
}

// hasTokenWildcard 报告凭据里是否含 LIKE 通配符 % _ 或转义符 \。
//
// 真实凭据的字符集只有 hex 的 0-9a-f、base64 的 A-Za-z0-9+/ 与分隔符 '|'，
// 不含这三个字符，因此拒绝它们不会挡住任何合法客户端。
func hasTokenWildcard(token string) bool {
	return strings.ContainsAny(token, "%_\\")
}

func decodeTokenInfo(infoJSON string, expires float64) (TokenInfo, bool, error) {
	if float64(time.Now().Unix()) > expires {
		return TokenInfo{}, false, nil
	}
	var info TokenInfo
	if err := json.Unmarshal([]byte(infoJSON), &info); err != nil {
		return TokenInfo{}, false, err
	}
	return info, true, nil
}

func (s *SQLiteStore) SaveHandoff(ctx context.Context, token string, h Handoff, ttl time.Duration) error {
	h.SavedAt = time.Now().Unix()
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	_, err = s.DB.SQL.ExecContext(ctx, `
		INSERT INTO gw_handoff(token, state_json, saved_at) VALUES(?,?,?)
		ON CONFLICT (token) DO UPDATE SET state_json=?, saved_at=?`,
		token, string(b), h.SavedAt, string(b), h.SavedAt)
	return err
}

func (s *SQLiteStore) LoadHandoff(ctx context.Context, token string) (*Handoff, error) {
	var stateJSON string
	err := s.DB.SQL.QueryRowContext(ctx,
		`SELECT state_json FROM gw_handoff WHERE token=?`, token).Scan(&stateJSON)
	if errors.Is(err, sql.ErrNoRows) {
		// 「没有可承接状态」是正常分支，用 nil, nil 表达。
		return nil, nil
	}
	if err != nil {
		// 读库真出错（库已关闭、锁冲突）必须报出去：把它当成「没有 handoff」
		// 会让重连静默退回新密码流，日志里只留下满屏「信封解析失败」。
		return nil, err
	}
	var h Handoff
	if err := json.Unmarshal([]byte(stateJSON), &h); err != nil {
		return nil, err
	}
	return &h, nil
}

func (s *SQLiteStore) DeleteHandoff(ctx context.Context, token string) error {
	_, err := s.DB.SQL.ExecContext(ctx, `DELETE FROM gw_handoff WHERE token=?`, token)
	return err
}

// NextUserid 分配下一个全局 userid（登录签发用）。
// 实现收拢在 store.DB.NextUserid：共享计数器只允许一份实现，
// 否则管理后台建号与登录签发会各走各的序号而撞号。
func (s *SQLiteStore) NextUserid(ctx context.Context) (int64, error) {
	return s.DB.NextUserid(ctx)
}
