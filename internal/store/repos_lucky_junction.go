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
const luckyJunctionGoldCostMinor = 2000
const luckyJunctionMaxSilverMinor = 100_000_000
const luckyJunctionBoardSize = 24

type LuckyJunctionPrize struct {
	Label       string `json:"label"`
	SilverMinor int64  `json:"silverMinor"`
}

type LuckyJunctionConfig struct {
	Enabled bool                 `json:"enabled"`
	Prizes  []LuckyJunctionPrize `json:"prizes"`
}

type LuckyJunctionView struct {
	LuckyJunctionConfig
	Revision         string `json:"revision"`
	GoldCostMinor    int64  `json:"goldCostMinor"`
	GoldBalanceMinor int64  `json:"goldBalanceMinor,string"`
	Slots            []int  `json:"slots"`
}

type LuckyJunctionRequest struct {
	CallID   uint32 `json:"callId"`
	Revision string `json:"revision"`
	Currency string `json:"currency"`
}

type LuckyJunctionResult struct {
	Index            int                `json:"index"`
	Slot             int                `json:"slot"`
	Prize            LuckyJunctionPrize `json:"prize"`
	GoldCostMinor    int64              `json:"goldCostMinor"`
	GoldBalanceMinor int64              `json:"goldBalanceMinor,string"`
}

func DefaultLuckyJunctionConfig() LuckyJunctionConfig {
	return LuckyJunctionConfig{
		Prizes: slices.Repeat([]LuckyJunctionPrize{
			{"12 银币", 1200}, {"1 银币", 100}, {"3 银币", 300},
			{"5 银币", 500}, {"8 银币", 800}, {"未中奖", 0},
		}, 4),
	}
}

func ParseLuckyJunctionConfig(raw string) (LuckyJunctionConfig, error) {
	var saved struct {
		LuckyJunctionConfig
		LegacyCostMinor int64 `json:"costMinor"` // Accepted for previously saved silver pools.
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&saved); err != nil || decoder.Decode(new(any)) != io.EOF {
		return LuckyJunctionConfig{}, errors.New("抽奖配置格式无效")
	}
	config := saved.LuckyJunctionConfig
	if len(config.Prizes) < 2 || len(config.Prizes) > luckyJunctionBoardSize {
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
	raw, _ := json.Marshal(LuckyJunctionView{LuckyJunctionConfig: config, GoldCostMinor: luckyJunctionGoldCostMinor})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func luckyJunctionSlots(prizeCount int) ([]int, []int) {
	board := make([]int, luckyJunctionBoardSize)
	for i := range board {
		board[i] = -1
	}
	// Give every configured prize the same number of tiles, leaving any remainder empty.
	populated := luckyJunctionBoardSize - luckyJunctionBoardSize%prizeCount
	occupied := make([]int, populated)
	for i := range occupied {
		slot := i * luckyJunctionBoardSize / populated
		board[slot], occupied[i] = i%prizeCount, slot
	}
	return board, occupied
}

func (d *DB) OpenLuckyJunction(ctx context.Context, uid int64) (LuckyJunctionView, error) {
	config, err := d.LuckyJunctionConfig(ctx)
	if err != nil {
		return LuckyJunctionView{}, err
	}
	var view LuckyJunctionView
	var level string
	err = d.SQL.QueryRowContext(ctx, "SELECT gold,COALESCE(last_level_key,'') FROM profile WHERE uid=?", uid).
		Scan(&view.GoldBalanceMinor, &level)
	if err != nil {
		return view, err
	}
	if level != LuckyJunctionLevel {
		return view, membershipError("wrong_location", "请在挪威海使用老虎机")
	}
	view.LuckyJunctionConfig, view.Revision = config, luckyJunctionRevision(config)
	view.GoldCostMinor = luckyJunctionGoldCostMinor
	view.Slots, _ = luckyJunctionSlots(len(config.Prizes))
	return view, nil
}

func (d *DB) SpinLuckyJunction(ctx context.Context, uid int64, secret string, request LuckyJunctionRequest, now int64) (LuckyJunctionResult, error) {
	var result LuckyJunctionResult
	if request.Currency != "gold" {
		return result, membershipError("currency_changed", "请更新启动器后使用金币场")
	}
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
	var silver, gold int64
	err = tx.QueryRowContext(ctx, `SELECT s.token_hash, p.silver, p.gold, COALESCE(p.last_level_key,'')
		FROM game_store_session s JOIN account a ON a.userid=s.uid JOIN profile p ON p.uid=s.uid
		WHERE s.secret_hash=? AND s.uid=? AND s.expires>? AND a.status='active'`,
		gameStoreHash(secret), uid, now).Scan(&tokenHash, &silver, &gold, &level)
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
		if err := json.Unmarshal(body, &result); err != nil {
			return result, err
		}
		if result.GoldCostMinor == 0 {
			return result, membershipError("currency_changed", "该请求已按旧银币规则结算，请重新打开老虎机")
		}
		return result, nil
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
	if gold < luckyJunctionGoldCostMinor {
		return result, membershipError("insufficient_gold", "金币不足")
	}
	board, occupied := luckyJunctionSlots(len(config.Prizes))
	draw, err := rand.Int(rand.Reader, big.NewInt(int64(len(occupied))))
	if err != nil {
		return result, err
	}
	slot := occupied[draw.Int64()]
	index := board[slot]
	prize := config.Prizes[index]
	if silver > math.MaxInt64-prize.SilverMinor {
		return result, membershipError("balance_limit", "银币余额超出范围")
	}
	result = LuckyJunctionResult{
		Index: index, Slot: slot, Prize: prize,
		GoldCostMinor: luckyJunctionGoldCostMinor, GoldBalanceMinor: gold - luckyJunctionGoldCostMinor,
	}
	body, err = json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE profile SET silver=silver+?,gold=?,updated_ts=? WHERE uid=?",
		prize.SilverMinor, result.GoldBalanceMinor, now, uid); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO txn(uid,ts,kind,item_id,silver_delta,gold_delta,note)
		VALUES(?,?,'lucky_junction','lucky_junction',?,?,?)`, uid, now, prize.SilverMinor, -luckyJunctionGoldCostMinor,
		fmt.Sprintf("call=%d slot=%d", request.CallID, result.Slot+1)); err != nil {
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
