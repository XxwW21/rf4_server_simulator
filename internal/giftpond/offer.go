// Package giftpond defines the public contract shared by the game server,
// portal purchase API, and Windows launcher.
package giftpond

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

const (
	MapKey                = "level_ban"
	SilverCostCents int64 = 10_000_000
	GoldCostCents   int64 = 500
	DurationSeconds int64 = 30 * 60
	PendingSeconds  int64 = 45
	NotifySeconds   int64 = 60

	PendingStatusPending   = "pending"
	PendingStatusPurchased = "purchased"
	PendingStatusCancelled = "cancelled"
)

// Pending is one launcher-visible purchase confirmation for a blocked 1/14
// travel request.
type Pending struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"created_at"`
	Status    string `json:"status"`
}

// Notification is a one-shot native UI notification consumed by the running
// launcher. It is separate from game chat so bag rewards do not spam channels.
type Notification struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"createdAt"`
}

func PendingKey(uid int64) string {
	return fmt.Sprintf("gift_pond_purchase_pending:%d", uid)
}

func NotificationKey(uid int64) string {
	return fmt.Sprintf("gift_pond_notification:%d", uid)
}

func NewRequestID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
