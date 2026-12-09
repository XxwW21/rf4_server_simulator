package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const LuckyJunctionTunable = "lucky_junction_wheel"
const LuckyJunctionLevel = "level_012_north_sea"
const luckyJunctionMaxSilverMinor = 100_000_000
const luckyJunctionMaxPrizes = 24

type LuckyJunctionPrize struct {
	Label       string `json:"label"`
	SilverMinor int64  `json:"silverMinor"`
}

type LuckyJunctionConfig struct {
	Enabled   bool                 `json:"enabled"`
	CostMinor int64                `json:"costMinor"`
	Prizes    []LuckyJunctionPrize `json:"prizes"`
}

type LuckyJunctionView struct {
	LuckyJunctionConfig
	Revision     string `json:"revision"`
	BalanceMinor int64  `json:"balanceMinor,string"`
}

type LuckyJunctionRequest struct {
	CallID   uint32 `json:"callId"`
	Revision string `json:"revision"`
}

type LuckyJunctionResult struct {
	Index        int                `json:"index"`
	Prize        LuckyJunctionPrize `json:"prize"`
	CostMinor    int64              `json:"costMinor"`
	BalanceMinor int64              `json:"balanceMinor,string"`
}

func DefaultLuckyJunctionConfig() LuckyJunctionConfig {
	return LuckyJunctionConfig{
		CostMinor: 500,
		Prizes: slices.Repeat([]LuckyJunctionPrize{
			{"大奖", 1200}, {"小礼", 100}, {"铜奖", 300},
			{"银奖", 500}, {"金奖", 800}, {"空奖", 0},
		}, 4),
	}
}

func ParseLuckyJunctionConfig(raw string) (LuckyJunctionConfig, error) {
	var config LuckyJunctionConfig
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil || decoder.Decode(new(any)) != io.EOF {
		return config, errors.New("抽奖配置格式无效")
	}
	if config.CostMinor < 0 || config.CostMinor > luckyJunctionMaxSilverMinor {
		return config, errors.New("单抽金额须为 0 至 1,000,000 银币")
	}
	if len(config.Prizes) < 2 || len(config.Prizes) > luckyJunctionMaxPrizes {
		return config, errors.New("请设置 2 至 24 个奖格")
	}
	for i := range config.Prizes {
		prize := &config.Prizes[i]
		prize.Label = strings.TrimSpace(prize.Label)
		if prize.Label == "" || utf8.RuneCountInString(prize.Label) > 10 ||
			strings.ContainsAny(prize.Label, "[]") || strings.ContainsFunc(prize.Label, unicode.IsControl) {
			return config, fmt.Errorf("第 %d 格的名称须为 1 至 10 个字符，且不含控制字符或方括号", i+1)
		}
		if prize.SilverMinor < 0 || prize.SilverMinor > luckyJunctionMaxSilverMinor {
			return config, fmt.Errorf("第 %d 格的奖金须为 0 至 1,000,000 银币", i+1)
		}
	}
	return config, nil
}

func (d *DB) LuckyJunctionConfig(ctx context.Context) (LuckyJunctionConfig, error) {
	return readLuckyJunctionConfig(ctx, d.SQL)
}

func readLuckyJunctionConfig(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (LuckyJunctionConfig, error) {
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM tunables WHERE key=?", LuckyJunctionTunable).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultLuckyJunctionConfig(), nil
	}
	if err != nil {
		return LuckyJunctionConfig{}, err
	}
	return ParseLuckyJunctionConfig(raw)
}

func luckyJunctionRevision(config LuckyJunctionConfig) string {
	raw, _ := json.Marshal(config)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func (d *DB) OpenLuckyJunction(ctx context.Context, uid int64) (LuckyJunctionView, error) {
	config, err := d.LuckyJunctionConfig(ctx)
	if err != nil {
		return LuckyJunctionView{}, err
	}
	var view LuckyJunctionView
	var level string
	err = d.SQL.QueryRowContext(ctx, "SELECT silver,COALESCE(last_level_key,'') FROM profile WHERE uid=?", uid).
		Scan(&view.BalanceMinor, &level)
	if err != nil {
		return view, err
	}
	if level != LuckyJunctionLevel {
		return view, membershipError("wrong_location", "请在挪威海使用老虎机")
	}
	view.LuckyJunctionConfig, view.Revision = config, luckyJunctionRevision(config)
	return view, nil
}

func (d *DB) SpinLuckyJunction(ctx context.Context, uid int64, secret string, request LuckyJunctionRequest, now int64) (LuckyJunctionResult, error) {
	var result LuckyJunctionResult
	if _, err := hex.DecodeString(request.Revision); request.CallID == 0 || len(request.Revision) != 64 || err != nil {
		return result, membershipError("invalid_request", "抽奖请求无效")
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Claim SQLite's writer before taking the session, wallet and configuration snapshot.
	if _, err := tx.ExecContext(ctx, "UPDATE profile SET uid=uid WHERE uid=?", uid); err != nil {
		return result, err
	}
	var tokenHash, level string
	var silver int64
	err = tx.QueryRowContext(ctx, `SELECT s.token_hash, p.silver, COALESCE(p.last_level_key,'')
		FROM game_store_session s JOIN account a ON a.userid=s.uid JOIN profile p ON p.uid=s.uid
		WHERE s.secret_hash=? AND s.uid=? AND s.expires>? AND a.status='active'`,
		gameStoreHash(secret), uid, now).Scan(&tokenHash, &silver, &level)
	if errors.Is(err, sql.ErrNoRows) {
		return result, membershipError("session_expired", "游戏会话已过期，请重新登录")
	}
	if err != nil {
		return result, err
	}

	// 255/1 is reserved for this HTTPS operation outside the binary dispatcher.
	const main, sub = 255, 1
	var revision string
	var body []byte
	err = tx.QueryRowContext(ctx, `SELECT body_sha256,response_body FROM request_receipts
		WHERE token_hash=? AND main=? AND sub=? AND call_id=?`,
		tokenHash, main, sub, request.CallID).Scan(&revision, &body)
	if err == nil {
		if revision != request.Revision {
			return result, membershipError("request_conflict", "该抽奖请求编号已使用")
		}
		err = json.Unmarshal(body, &result)
		return result, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if level != LuckyJunctionLevel {
		return result, membershipError("wrong_location", "请在挪威海使用老虎机")
	}
	config, err := readLuckyJunctionConfig(ctx, tx)
	if err != nil {
		return result, err
	}
	if !config.Enabled {
		return result, membershipError("disabled", "老虎机抽奖暂未开放")
	}
	if luckyJunctionRevision(config) != request.Revision {
		return result, membershipError("config_changed", "奖池或金额已变更，请重新打开老虎机")
	}
	if silver < config.CostMinor {
		return result, membershipError("insufficient_silver", "银币不足")
	}
	index, err := rand.Int(rand.Reader, big.NewInt(int64(len(config.Prizes))))
	if err != nil {
		return result, err
	}
	prize := config.Prizes[index.Int64()]
	delta := prize.SilverMinor - config.CostMinor
	if delta > 0 && silver > math.MaxInt64-delta {
		return result, membershipError("balance_limit", "银币余额超出范围")
	}
	result = LuckyJunctionResult{int(index.Int64()), prize, config.CostMinor, silver + delta}
	body, err = json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE profile SET silver=?,updated_ts=? WHERE uid=?", result.BalanceMinor, now, uid); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO txn(uid,ts,kind,item_id,silver_delta,gold_delta,note)
		VALUES(?,?,'lucky_junction','lucky_junction',?,0,?)`, uid, now, delta,
		fmt.Sprintf("call=%d cost=%d prize=%d index=%d", request.CallID, config.CostMinor, prize.SilverMinor, result.Index)); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_receipts
		(token_hash,main,sub,call_id,body_sha256,expect_response,status,response_body,has_response,error_text,created_at,updated_at)
		VALUES(?,?,?,?,?,1,'completed',?,1,'',?,?)`, tokenHash, main, sub, request.CallID, request.Revision, body, now, now); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_queue(payload,created_ts) VALUES(?,?)",
		fmt.Sprintf(`{"op":"refresh_player","uid":%d}`, uid), now); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
