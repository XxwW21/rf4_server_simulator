package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

type GameStoreProduct struct {
	SKU       string `json:"sku"`
	Name      string `json:"name"`
	Currency  string `json:"currency"`
	Price     int64  `json:"priceMinor"`
	Gold      int64  `json:"-"`
	Days      int64  `json:"-"`
	Permanent bool   `json:"-"`
	Variable  bool   `json:"variable,omitempty"`
}

const GameStoreSessionHeader = "X-RF4-Store-Session"

var gameStoreProducts = []GameStoreProduct{
	{SKU: "rf4.gold.5", Name: "5 金币", Currency: "银币", Gold: 500},
	{SKU: "rf4.gold.10", Name: "10 金币", Currency: "银币", Gold: 1000},
	{SKU: "rf4.gold.20", Name: "20 金币", Currency: "银币", Gold: 2000},
	{SKU: "rf4.gold.50", Name: "50 金币", Currency: "银币", Gold: 5000},
	{SKU: "rf4.gold.100", Name: "100 金币", Currency: "银币", Gold: 10000},
	{SKU: "rf4.gold.200", Name: "200 金币", Currency: "银币", Gold: 20000},
	{SKU: "rf4.gold.500", Name: "500 金币", Currency: "银币", Gold: 50000},
	{SKU: "rf4.gold.any", Name: "任意币数（每枚）", Currency: "银币", Gold: 100, Variable: true},
	{SKU: "rf4.premium.3d", Name: "3 天会员", Currency: "金币", Days: 3},
	{SKU: "rf4.premium.7d", Name: "7 天会员", Currency: "金币", Days: 7},
	{SKU: "rf4.premium.30d", Name: "30 天会员", Currency: "金币", Days: 30},
	{SKU: "rf4.premium.90d", Name: "90 天会员", Currency: "金币", Days: 90},
	{SKU: "rf4.premium.180d", Name: "180 天会员", Currency: "金币", Days: 180},
	{SKU: "rf4.premium.360d", Name: "360 天会员", Currency: "金币", Days: 360},
	{SKU: "rf4.premium.50y", Name: "50 年会员", Currency: "金币", Days: 50 * 365},
	{SKU: "rf4.premium.unlim", Name: "无限期会员", Currency: "金币", Permanent: true},
}

const MaxGameStorePrice = 100_000_000

func gameStoreProduct(sku string) (GameStoreProduct, bool) {
	for _, product := range gameStoreProducts {
		if product.SKU == sku {
			return product, true
		}
	}
	return GameStoreProduct{}, false
}

func (d *DB) GameStoreCatalog(ctx context.Context) ([]GameStoreProduct, error) {
	rows, err := d.SQL.QueryContext(ctx, "SELECT sku, price FROM game_store_price")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prices := make(map[string]int64)
	for rows.Next() {
		var sku string
		var price int64
		if err := rows.Scan(&sku, &price); err != nil {
			return nil, err
		}
		prices[sku] = price
	}
	products := append([]GameStoreProduct(nil), gameStoreProducts...)
	for i := range products {
		products[i].Price = prices[products[i].SKU]
	}
	return products, rows.Err()
}

func (d *DB) SetGameStorePrice(ctx context.Context, sku string, price int64, admin string) error {
	if _, ok := gameStoreProduct(sku); !ok || price < 0 || price > MaxGameStorePrice {
		return membershipError("invalid_price", "商品或价格无效")
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if price == 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM game_store_price WHERE sku=?", sku)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO game_store_price(sku, price) VALUES(?,?)
			ON CONFLICT(sku) DO UPDATE SET price=excluded.price`, sku, price)
	}
	if err != nil {
		return err
	}
	if err := d.AuditLogWriteTx(ctx, tx, admin, "game_store_price", sku, fmt.Sprintf("price_minor=%d", price)); err != nil {
		return err
	}
	return tx.Commit()
}

func gameStoreHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func ValidGameStoreSecret(secret string) bool {
	if len(secret) != 64 {
		return false
	}
	_, err := hex.DecodeString(secret)
	return err == nil
}

func (d *DB) SaveGameStoreSession(ctx context.Context, secret, token, loginToken string, uid, now int64) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM game_store_session WHERE uid=? OR secret_hash=? OR expires<=?",
		uid, gameStoreHash(secret), now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO game_store_session(secret_hash,uid,token_hash,login_token_hash,expires)
		VALUES(?,?,?,?,?)`, gameStoreHash(secret), uid, gameStoreHash(token), gameStoreHash(loginToken), now+12*3600); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) GameStoreSessionUID(ctx context.Context, secret string, now int64) (int64, error) {
	var uid int64
	err := d.SQL.QueryRowContext(ctx, `SELECT s.uid FROM game_store_session s JOIN account a ON a.userid=s.uid
		WHERE s.secret_hash=? AND s.expires>? AND a.status='active'`,
		gameStoreHash(secret), now).Scan(&uid)
	return uid, err
}

// MatchGameStoreSession binds the launcher secret to the specific live game token.
func (d *DB) MatchGameStoreSession(ctx context.Context, uid int64, secret, token string, now int64) (bool, error) {
	hash := gameStoreHash(token)
	var matched bool
	err := d.SQL.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM game_store_session s JOIN account a ON a.userid=s.uid
		WHERE s.uid=? AND s.secret_hash=? AND s.expires>? AND a.status='active'
		AND (s.token_hash=? OR s.login_token_hash=?))`, uid, gameStoreHash(secret), now, hash, hash).Scan(&matched)
	return matched, err
}

func (d *DB) HasGameStoreSession(ctx context.Context, uid int64, token string, now int64) (bool, error) {
	hash := gameStoreHash(token)
	var active bool
	err := d.SQL.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM game_store_session
		WHERE uid=? AND expires>? AND (token_hash=? OR login_token_hash=?))`, uid, now, hash, hash).Scan(&active)
	return active, err
}

type GameStoreOrder struct {
	SKU       string `json:"sku"`
	Quantity  int64  `json:"quantityHundredths"`
	Price     int64  `json:"priceMinor"`
	ExpiresAt int64  `json:"expiresAt"`
}

func gameStoreQuantity(p GameStoreProduct, quantity int64) bool {
	return quantity == 100 || (p.Variable && quantity >= 100 && quantity <= 50_000)
}

func (d *DB) QuoteGameStore(ctx context.Context, sku string, quantity int64) (GameStoreProduct, error) {
	p, ok := gameStoreProduct(sku)
	if !ok || !gameStoreQuantity(p, quantity) {
		return p, membershipError("invalid_product", "商品或数量无效")
	}
	if err := d.SQL.QueryRowContext(ctx, "SELECT price FROM game_store_price WHERE sku=?", sku).Scan(&p.Price); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, membershipError("not_available", "该商品已下架")
		}
		return p, err
	}
	p.Price = (p.Price*quantity + 50) / 100
	return p, nil
}

func (d *DB) BuyGameStore(ctx context.Context, uid int64, secret string, req GameStoreOrder, requestID string, now int64) (GameStoreOrder, error) {
	p, ok := gameStoreProduct(req.SKU)
	if !ok || !gameStoreQuantity(p, req.Quantity) || !membershipRequestID.MatchString(requestID) {
		return GameStoreOrder{}, membershipError("invalid_request", "购买请求无效")
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return GameStoreOrder{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE profile SET uid=uid WHERE uid=?", uid); err != nil {
		return GameStoreOrder{}, err
	}
	var sessionUID int64
	err = tx.QueryRowContext(ctx, `SELECT s.uid FROM game_store_session s JOIN account a ON a.userid=s.uid
		WHERE s.secret_hash=? AND s.expires>? AND a.status='active'`, gameStoreHash(secret), now).Scan(&sessionUID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && sessionUID != uid) {
		return GameStoreOrder{}, membershipError("session_expired", "游戏购买会话已过期，请重新登录")
	}
	if err != nil {
		return GameStoreOrder{}, err
	}
	var saved GameStoreOrder
	err = tx.QueryRowContext(ctx, `SELECT sku,quantity,price,expires_at FROM game_store_order WHERE uid=? AND request_id=?`,
		uid, requestID).Scan(&saved.SKU, &saved.Quantity, &saved.Price, &saved.ExpiresAt)
	switch {
	case err == nil:
		if saved.SKU != req.SKU || saved.Quantity != req.Quantity || saved.Price != req.Price {
			return GameStoreOrder{}, membershipError("request_conflict", "该订单编号已用于另一笔购买")
		}
		return saved, nil
	case !errors.Is(err, sql.ErrNoRows):
		return GameStoreOrder{}, err
	}
	err = tx.QueryRowContext(ctx, "SELECT price FROM game_store_price WHERE sku=?", p.SKU).Scan(&p.Price)
	if errors.Is(err, sql.ErrNoRows) {
		return GameStoreOrder{}, membershipError("not_available", "该商品已下架")
	}
	if err != nil {
		return GameStoreOrder{}, err
	}
	price := (p.Price*req.Quantity + 50) / 100
	if price != req.Price {
		return GameStoreOrder{}, membershipError("price_changed", "价格已变更，请重新确认")
	}
	var silver, gold, kind, expires int64
	if err := tx.QueryRowContext(ctx, "SELECT silver,gold,membership,membership_exp FROM profile WHERE uid=?", uid).
		Scan(&silver, &gold, &kind, &expires); err != nil {
		return GameStoreOrder{}, err
	}
	silverDelta, goldDelta := -price, p.Gold*req.Quantity/100
	if p.Gold > 0 {
		if silver < price {
			return GameStoreOrder{}, membershipError("insufficient_silver", "银币不足")
		}
		if gold > 1<<63-1-goldDelta {
			return GameStoreOrder{}, membershipError("balance_limit", "金币余额超出范围")
		}
	} else {
		if kind == 2 {
			return GameStoreOrder{}, membershipError("already_permanent", "当前角色已是永久会员")
		}
		if gold < price {
			return GameStoreOrder{}, membershipError("insufficient_gold", "金币不足")
		}
		silverDelta, goldDelta = 0, -price
		if p.Permanent {
			kind, expires = 2, 0
		} else {
			base := now
			if kind == 1 && expires > now {
				base = expires
			}
			if base > 253402300799-p.Days*86400 {
				return GameStoreOrder{}, membershipError("invalid_expiry", "会员到期时间超出范围")
			}
			kind, expires = 1, base+p.Days*86400
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE profile SET silver=silver+?,gold=gold+?,membership=?,membership_exp=?,updated_ts=? WHERE uid=?`,
		silverDelta, goldDelta, kind, expires, now, uid); err != nil {
		return GameStoreOrder{}, err
	}
	req.ExpiresAt = expires
	if _, err := tx.ExecContext(ctx, `INSERT INTO game_store_order(uid,request_id,sku,quantity,price,expires_at)
		VALUES(?,?,?,?,?,?)`, uid, requestID, req.SKU, req.Quantity, price, expires); err != nil {
		return GameStoreOrder{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO txn(uid,ts,kind,item_id,silver_delta,gold_delta,note)
		VALUES(?,?,'game_store',?,?,?,?)`, uid, now, p.SKU, silverDelta, goldDelta, requestID); err != nil {
		return GameStoreOrder{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_queue(payload,created_ts) VALUES(?,?)",
		fmt.Sprintf(`{"op":"refresh_player","uid":%d}`, uid), now); err != nil {
		return GameStoreOrder{}, err
	}
	return req, tx.Commit()
}
