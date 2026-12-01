package gameserver

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"rf4server/internal/giftpond"
)

// queueGiftPondNotification stores a one-shot message for the launcher to turn
// into the game's native bottom-right notification. The game server and portal
// share SQLite, so this avoids chat spam and any extra game protocol shape.
func (s *Server) queueGiftPondNotification(ctx context.Context, uid int64, text string) {
	if s == nil || s.DB == nil || text == "" {
		return
	}
	now := time.Now()
	notification := giftpond.Notification{
		ID:        fmt.Sprintf("%d", now.UnixNano()),
		Text:      text,
		CreatedAt: now.Unix(),
	}
	raw, err := json.Marshal(notification)
	if err != nil {
		return
	}
	if err := s.DB.KVSet(ctx, giftpond.NotificationKey(uid), string(raw)); err != nil {
		s.log.Warn("福袋通知写入失败", "uid", uid, "err", err)
	}
}
