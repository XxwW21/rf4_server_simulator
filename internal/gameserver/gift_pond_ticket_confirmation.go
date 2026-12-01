package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"rf4server/internal/giftpond"
)

func (s *Server) beginGiftPondPurchase(ctx context.Context, uid int64) (giftpond.Pending, error) {
	if raw, found, err := s.DB.KVGet(ctx, giftpond.PendingKey(uid)); err == nil && found {
		var pending giftpond.Pending
		if json.Unmarshal([]byte(raw), &pending) == nil &&
			pending.Status == giftpond.PendingStatusPending &&
			time.Now().Unix()-pending.CreatedAt <= giftpond.PendingSeconds {
			return pending, nil
		}
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return giftpond.Pending{}, err
	}
	id, err := giftpond.NewRequestID()
	if err != nil {
		return giftpond.Pending{}, err
	}
	pending := giftpond.Pending{
		ID:        id,
		CreatedAt: time.Now().Unix(),
		Status:    giftpond.PendingStatusPending,
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return giftpond.Pending{}, err
	}
	if err := s.DB.KVSet(ctx, giftpond.PendingKey(uid), string(raw)); err != nil {
		return giftpond.Pending{}, err
	}
	return pending, nil
}

func (s *Server) waitGiftPondPurchase(ctx context.Context, uid int64) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, ok := s.activeTripRemainingSec(ctx, uid, giftpond.MapKey); ok {
			_, _ = s.DB.SQL.ExecContext(context.Background(),
				`DELETE FROM kv WHERE k=?`, giftpond.PendingKey(uid))
			return nil
		}
		raw, found, err := s.DB.KVGet(ctx, giftpond.PendingKey(uid))
		if err != nil {
			return err
		}
		if found {
			var pending giftpond.Pending
			if json.Unmarshal([]byte(raw), &pending) == nil {
				switch pending.Status {
				case giftpond.PendingStatusCancelled:
					_, _ = s.DB.SQL.ExecContext(context.Background(),
						`DELETE FROM kv WHERE k=?`, giftpond.PendingKey(uid))
					return errors.New("已取消购买福袋池塘飞机票")
				case giftpond.PendingStatusPurchased:
					// The ticket row may become visible a few milliseconds after the
					// status update. Continue polling until activeTripRemainingSec sees it.
				}
			}
		}
		select {
		case <-ctx.Done():
			_, _ = s.DB.SQL.ExecContext(context.Background(),
				`DELETE FROM kv WHERE k=?`, giftpond.PendingKey(uid))
			return fmt.Errorf("购买福袋池塘飞机票超时，请重试")
		case <-ticker.C:
		}
	}
}
