package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strconv"
)

var giftBagPropPattern = regexp.MustCompile(`^gift_bag_((ny22_|ny23_)([1-9]|10)|([1-9]|1[0-5]))$`)

// IsGiftBagProp reports whether key identifies a stock gift bag model.
func IsGiftBagProp(key string) bool { return giftBagPropPattern.MatchString(key) }

const (
	GiftPondLevel           = "level_ban"
	GiftPondGoldTunable     = "gift_pond_gold_cents"
	GiftPondMinutesTunable  = "gift_pond_duration_minutes"
	GiftPondDurationSeconds = 30 * 60
	GiftPondMaxGoldCents    = 100_000_000
)

type giftPondReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// GiftPondPrice reads integer hundredths of a coin. Zero closes new purchases.
func GiftPondPrice(ctx context.Context, db giftPondReader) (int64, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM tunables WHERE key=?`, GiftPondGoldTunable).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	price, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || price < 0 || price > GiftPondMaxGoldCents {
		return 0, nil
	}
	return price, nil
}

// GiftPondDuration uses the 30-minute default when a deployment has no override.
func GiftPondDuration(ctx context.Context, db giftPondReader) (int64, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM tunables WHERE key=?`, GiftPondMinutesTunable).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return GiftPondDurationSeconds, nil
	}
	if err != nil {
		return 0, err
	}
	minutes, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || minutes <= 0 || minutes > math.MaxUint32/24 {
		return GiftPondDurationSeconds, nil
	}
	return minutes * 60, nil
}

// GiftPondDeadline returns the real-time cutoff of the most recent ticket.
// The ordinary trip timer must not decrement the stored duration for this map.
func GiftPondDeadline(ctx context.Context, db giftPondReader, uid int64) (int64, error) {
	_, deadline, err := GiftPondTicketWindow(ctx, db, uid)
	return deadline, err
}

// GiftPondTicketWindow returns the timestamps stored on the purchased ticket.
func GiftPondTicketWindow(ctx context.Context, db giftPondReader, uid int64) (started, deadline int64, err error) {
	err = db.QueryRowContext(ctx, `
		SELECT CAST(t.last_consume_ts AS INTEGER), CAST(t.last_consume_ts+t.remaining_sec AS INTEGER)
		FROM trip_state t JOIN place_access a ON a.uid=t.uid AND a.place=t.place
		WHERE t.uid=? AND t.place=? AND t.last_consume_ts>0 AND t.remaining_sec>0 AND a.kind='trip'`,
		uid, GiftPondLevel).Scan(&started, &deadline)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return started, deadline, err
}
