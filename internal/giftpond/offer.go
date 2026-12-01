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

func PendingKey(uid int64) string {
	return fmt.Sprintf("gift_pond_purchase_pending:%d", uid)
}

func NewRequestID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
