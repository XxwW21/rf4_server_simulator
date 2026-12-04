package gateway

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"

	"rf4server/internal/store"
)

const (
	presenceSeaGaffModel        = "sf_gaff"
	presenceGroundbaitBallModel = "groundbait_ball"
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

var presenceLandingToolModels = map[string]int64{
	"ef_land_net_2m":     5279,
	"ef_land_net_3m":     5280,
	presenceSeaGaffModel: 12754,
}

func presenceHandGearID(model string) int64 {
	if id := presenceRodPodModels[model]; id != 0 {
		return id
	}
	return presenceLandingToolModels[model]
}

func toolSupported(model string, toolDisplay, handGearDisplay, groundbaitBallDisplay bool) bool {
	if model == presenceGroundbaitBallModel {
		return toolDisplay && groundbaitBallDisplay
	}
	return toolDisplay && (handGearDisplay || presenceHandGearID(model) == 0)
}

func (t presenceToolInput) valid() bool {
	if !t.presenceToolPose.valid() {
		return false
	}
	if t.GUID == "" {
		return t.Model == presenceSeaGaffModel
	}
	if len(t.GUID) != 32 || t.GUID == "00000000000000000000000000000000" {
		return false
	}
	_, err := hex.DecodeString(t.GUID)
	return err == nil
}

func (p *presencePeer) bindTool(ctx context.Context, db *store.DB, level string, rented bool) error {
	if p.Tool == nil {
		return nil
	}
	if p.toolGUID != "" {
		owned, err := ownsPresenceTool(ctx, db, p.UID, p.toolGUID, p.Tool.Model)
		if err != nil {
			return err
		}
		p.toolGUID = ""
		if owned {
			return nil
		}
	}
	// The stock sea boat supplies its own gaff. Match the rental and hull
	// against the same checks used to publish a vehicle; this grants no item.
	p.rentalGaff = p.Tool.Model == presenceSeaGaffModel && level == playerPresenceNorthSea && rented &&
		slices.ContainsFunc(p.Objects, func(object presenceObjectPose) bool {
			return object.Kind == "vehicle" && object.Model == "sb_tour25_ticket" &&
				object.permittedVehicle(level, rented) && object.canSeat(*p)
		})
	if !p.rentalGaff {
		p.Tool = nil
	}
	return nil
}

func ownsPresenceTool(ctx context.Context, db *store.DB, uid int64, guid, model string) (bool, error) {
	const holding = `SELECT EXISTS(SELECT 1 FROM item WHERE guid=? AND uid=? AND container='backpack' AND qty>0 AND `
	args := []any{strings.ToLower(guid), uid}
	var match string
	switch id := presenceHandGearID(model); {
	case model == presenceGroundbaitBallModel:
		// The hand-thrown loose mix uses stock category 46. PVA sticks have
		// their own presentation even though 12/1 can consume either item.
		match = `EXISTS(SELECT 1 FROM item_def def WHERE def.numeric_id=item.numeric_id AND def.category=46)`
	case id != 0:
		match = `(numeric_id=? OR (COALESCE(numeric_id, 0)=0 AND lower(item_id)=?))`
		args = append(args, id, model)
	default:
		match = `lower(item_id)=?`
		args = append(args, model)
	}
	var owned bool
	err := db.SQL.QueryRowContext(ctx, holding+match+`)`, args...).Scan(&owned)
	return owned, err
}

func (t presenceToolPose) valid() bool {
	if t.Hand != "right" && t.Hand != "left" {
		return false
	}
	switch t.Model {
	case presenceSeaGaffModel, "ef_land_net_3m":
		// The original sliding grip moves the model root up to 2 m back
		// from the weapon anchor, which is itself offset from the hand.
		return validPresenceHandPoseAtReach(t.Position, t.Rotation, 2.25)
	case "tool_shovel", "tool_scoop", "shovel_ny25", presenceGroundbaitBallModel:
	default:
		if presenceHandGearID(t.Model) == 0 {
			return false
		}
	}
	return validPresenceHandPose(t.Position, t.Rotation)
}
