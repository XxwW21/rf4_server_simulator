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
const luckyJunctionMaxRewardMinor = 100_000_000
const luckyJunctionBoardSize = 24
const luckyJunctionMaxItemTypes = 8
const luckyJunctionMaxItemQuantity = 1000
const luckyJunctionFullProbability = 10_000

type LuckyJunctionItem struct {
	ItemID string `json:"itemId"`
	Name   string `json:"name,omitempty"`
	Qty    int64  `json:"qty"`
}

type LuckyJunctionPrize struct {
	Label          string              `json:"label"`
	SilverMinor    int64               `json:"silverMinor"`
	GoldMinor      int64               `json:"goldMinor,omitempty"`
	Items          []LuckyJunctionItem `json:"items,omitempty"`
	ProbabilityBps *int                `json:"probabilityBps,omitempty"`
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
	SlotWeights      []int  `json:"slotWeights,omitempty"`
}

type LuckyJunctionRequest struct {
	CallID       uint32 `json:"callId"`
	Revision     string `json:"revision"`
	Currency     string `json:"currency"`
	MixedRewards bool   `json:"mixedRewards"`
	WeightedOdds bool   `json:"weightedOdds"`
}

type LuckyJunctionResult struct {
	Index            int                `json:"index"`
	Slot             int                `json:"slot"`
	Prize            LuckyJunctionPrize `json:"prize"`
	GoldCostMinor    int64              `json:"goldCostMinor"`
	GoldBalanceMinor int64              `json:"goldBalanceMinor,string"`
	MailID           int64              `json:"mailId,omitempty,string"`
}

func DefaultLuckyJunctionConfig() LuckyJunctionConfig {
	return LuckyJunctionConfig{
		Prizes: slices.Repeat([]LuckyJunctionPrize{
			{Label: "12 银币", SilverMinor: 1200}, {Label: "1 银币", SilverMinor: 100}, {Label: "3 银币", SilverMinor: 300},
			{Label: "5 银币", SilverMinor: 500}, {Label: "8 银币", SilverMinor: 800}, {Label: "未中奖"},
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
	configured, totalProbability := 0, 0
	for i := range config.Prizes {
		prize := &config.Prizes[i]
		if prize.ProbabilityBps != nil {
			probability := *prize.ProbabilityBps
			if probability < 0 || probability > luckyJunctionFullProbability {
				return config, fmt.Errorf("第 %d 项中奖概率须在 0%% 至 100%% 之间", i+1)
			}
			configured++
			totalProbability += probability
		}
		prize.Label = strings.TrimSpace(prize.Label)
		if prize.Label == "" || utf8.RuneCountInString(prize.Label) > 10 ||
			strings.ContainsAny(prize.Label, "[]") || strings.ContainsFunc(prize.Label, unicode.IsControl) {
			return config, fmt.Errorf("第 %d 格的名称须为 1 至 10 个字符，且不含控制字符或方括号", i+1)
		}
		if prize.SilverMinor < 0 || prize.SilverMinor > luckyJunctionMaxRewardMinor {
			return config, fmt.Errorf("第 %d 格的奖金须为 0 至 1,000,000 银币", i+1)
		}
		if prize.GoldMinor < 0 || prize.GoldMinor > luckyJunctionMaxRewardMinor {
			return config, fmt.Errorf("第 %d 格的奖金须为 0 至 1,000,000 金币", i+1)
		}
		if len(prize.Items) > luckyJunctionMaxItemTypes {
			return config, fmt.Errorf("第 %d 格最多配置 %d 种物品", i+1, luckyJunctionMaxItemTypes)
		}
		seen := make(map[string]bool, len(prize.Items))
		for j := range prize.Items {
			item := &prize.Items[j]
			item.ItemID = strings.TrimSpace(item.ItemID)
			if item.ItemID == "" || strings.ContainsFunc(item.ItemID, unicode.IsControl) || len(item.ItemID) > 100 ||
				item.Qty <= 0 || item.Qty > luckyJunctionMaxItemQuantity {
				return config, fmt.Errorf("第 %d 格第 %d 项物品须选择目录物品并填写 1 至 %d 的数量",
					i+1, j+1, luckyJunctionMaxItemQuantity)
			}
			if seen[item.ItemID] {
				return config, fmt.Errorf("第 %d 格物品 %s 重复，请合并数量", i+1, item.ItemID)
			}
			seen[item.ItemID] = true
		}
	}
	if configured != 0 && configured != len(config.Prizes) {
		return config, errors.New("自定义概率时请为每个奖项填写中奖概率")
	}
	if configured != 0 && totalProbability != luckyJunctionFullProbability {
		return config, errors.New("中奖概率总和须为 100%")
	}
	return config, nil
}

func (c LuckyJunctionConfig) hasMixedRewards() bool {
	return slices.ContainsFunc(c.Prizes, func(prize LuckyJunctionPrize) bool {
		return prize.GoldMinor > 0 || len(prize.Items) > 0
	})
}

func (c LuckyJunctionConfig) checkClient(request LuckyJunctionRequest) error {
	// A validated pool has custom probabilities on either all prizes or none.
	if c.Prizes[0].ProbabilityBps != nil && !request.WeightedOdds {
		return membershipError("update_required", "请更新启动器，以查看各奖格的实际中奖概率")
	}
	if !request.MixedRewards && c.hasMixedRewards() {
		return membershipError("update_required", "请更新启动器，以查看完整的老虎机奖品")
	}
	return nil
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

func luckyJunctionSlots(prizeCount int) []int {
	board := make([]int, luckyJunctionBoardSize)
	for i := range board {
		board[i] = -1
	}
	// Give every configured prize the same number of tiles, leaving any remainder empty.
	populated := luckyJunctionBoardSize - luckyJunctionBoardSize%prizeCount
	for i := range populated {
		slot := i * luckyJunctionBoardSize / populated
		board[slot] = i % prizeCount
	}
	return board
}

func luckyJunctionWeights(prizes []LuckyJunctionPrize, board []int) ([]int, int) {
	weights := make([]int, len(board))
	total := 0
	for slot, index := range board {
		if index < 0 {
			continue
		}
		weight := 1
		if probability := prizes[index].ProbabilityBps; probability != nil {
			weight = *probability
		}
		weights[slot] = weight
		total += weight
	}
	return weights, total
}

func luckyJunctionSlotByDraw(weights []int, draw int) int {
	for slot, weight := range weights {
		if draw < weight {
			return slot
		}
		draw -= weight
	}
	return -1
}

func (d *DB) OpenLuckyJunction(ctx context.Context, uid int64, request LuckyJunctionRequest) (LuckyJunctionView, error) {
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
	if err := config.checkClient(request); err != nil {
		return view, err
	}
	view.LuckyJunctionConfig, view.Revision = config, luckyJunctionRevision(config)
	view.GoldCostMinor = luckyJunctionGoldCostMinor
	view.Slots = luckyJunctionSlots(len(config.Prizes))
	view.SlotWeights, _ = luckyJunctionWeights(config.Prizes, view.Slots)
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
		if !request.WeightedOdds && result.Prize.ProbabilityBps != nil {
			return result, membershipError("update_required", "请更新启动器，以查看各奖格的实际中奖概率")
		}
		if !request.MixedRewards && (result.Prize.GoldMinor > 0 || len(result.Prize.Items) != 0) {
			return result, membershipError("update_required", "请更新启动器，以查看完整的老虎机奖品")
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
	if err := config.checkClient(request); err != nil {
		return result, err
	}
	if luckyJunctionRevision(config) != request.Revision {
		return result, membershipError("config_changed", "奖池配置已变更，请重新打开老虎机")
	}
	if gold < luckyJunctionGoldCostMinor {
		return result, membershipError("insufficient_gold", "金币不足")
	}
	board := luckyJunctionSlots(len(config.Prizes))
	weights, total := luckyJunctionWeights(config.Prizes, board)
	draw, err := rand.Int(rand.Reader, big.NewInt(int64(total)))
	if err != nil {
		return result, err
	}
	slot := luckyJunctionSlotByDraw(weights, int(draw.Int64()))
	if slot < 0 {
		return result, errors.New("抽奖权重无效")
	}
	index := board[slot]
	prize := config.Prizes[index]
	if silver > math.MaxInt64-prize.SilverMinor {
		return result, membershipError("balance_limit", "银币余额超出范围")
	}
	goldAfterCost := gold - luckyJunctionGoldCostMinor
	if goldAfterCost > math.MaxInt64-prize.GoldMinor {
		return result, membershipError("balance_limit", "金币余额超出范围")
	}
	result = LuckyJunctionResult{
		Index: index, Slot: slot, Prize: prize,
		GoldCostMinor: luckyJunctionGoldCostMinor, GoldBalanceMinor: goldAfterCost + prize.GoldMinor,
	}
	if len(prize.Items) > 0 {
		attachments := make([]MailItem, 0, len(prize.Items))
		for _, item := range prize.Items {
			var valid bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM item_def WHERE item_id=?)", item.ItemID).Scan(&valid); err != nil {
				return result, err
			}
			if !valid {
				return result, membershipError("invalid_prize", "奖品暂不可领取，请联系管理员")
			}
			attachments = append(attachments, MailItem{ItemID: item.ItemID, Qty: item.Qty, GrantEach: true})
		}
		result.MailID, err = mailInsert(ctx, tx, uid, 0, 1, "挪威海老虎机中奖物品，请领取附件。", attachments, now)
		if err != nil {
			return result, err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE profile SET silver=silver+?,gold=?,updated_ts=? WHERE uid=?",
		prize.SilverMinor, result.GoldBalanceMinor, now, uid); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO txn(uid,ts,kind,item_id,silver_delta,gold_delta,note)
		VALUES(?,?,'lucky_junction','lucky_junction',?,?,?)`, uid, now, prize.SilverMinor, prize.GoldMinor-luckyJunctionGoldCostMinor,
		fmt.Sprintf("call=%d slot=%d mail=%d", request.CallID, result.Slot+1, result.MailID)); err != nil {
		return result, err
	}
	body, err = json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO request_receipts
		(token_hash,main,sub,call_id,body_sha256,expect_response,status,response_body,has_response,error_text,created_at,updated_at)
		VALUES(?,?,?,?,?,1,'completed',?,1,'',?,?)`, tokenHash, main, sub, request.CallID, request.Revision, body, now, now); err != nil {
		return result, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_queue(payload,created_ts) VALUES(?,?)",
		fmt.Sprintf(`{"op":"refresh_player","uid":%d,"mail_id":%d}`, uid, result.MailID), now); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
