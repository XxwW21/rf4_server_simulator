package gateway

import (
	"context"
	"encoding/hex"
	"strings"

	"rf4server/internal/store"
)

type presenceToolPose struct {
	Model    string    `json:"model"`
	Hand     string    `json:"hand"`
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
}

type presenceToolInput struct {
	presenceToolPose
	GUID string `json:"guid"`
}

func (t presenceToolInput) valid() bool {
	if !t.presenceToolPose.valid() || len(t.GUID) != 32 || t.GUID == "00000000000000000000000000000000" {
		return false
	}
	_, err := hex.DecodeString(t.GUID)
	return err == nil
}

func ownsPresenceTool(ctx context.Context, db *store.DB, uid int64, guid, model string) (bool, error) {
	var owned bool
	err := db.SQL.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM item
		WHERE guid=? AND uid=? AND lower(item_id)=? AND container='backpack' AND qty>0)`,
		strings.ToLower(guid), uid, model).Scan(&owned)
	return owned, err
}

func (t presenceToolPose) valid() bool {
	if t.Hand != "right" && t.Hand != "left" {
		return false
	}
	switch t.Model {
	case "tool_shovel", "tool_scoop", "shovel_ny25":
		return validPresenceHandPose(t.Position, t.Rotation)
	default:
		return false
	}
}
