package gateway

import (
	"context"
	"math"
	"strings"
	"sync"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const (
	playerPresenceMaxOwnedObjects = 9
	playerPresenceMaxObjects      = 24
	presenceWoodBoat              = "wood_boat_rent"
)

// Catalog IDs for the rack prefabs shipped in the 4.0.25034 props bundle.
var presenceRodPodModels = map[string]int64{
	"rod_pod": 11662, "rod_pod_03al": 11664, "rod_pod_03b": 11665, "rod_pod_03bm": 11666,
	"rod_pod_03c": 11667, "rod_pod_03dg": 11668, "rod_pod_03g": 11669, "rod_pod_03r": 11670,
}

type presenceObjectPose struct {
	ID       uint32    `json:"id"`
	Kind     string    `json:"kind"`
	Model    string    `json:"model"`
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	GUID     string    `json:"guid,omitempty"`
	Stance   string    `json:"stance,omitempty"`
}

type presenceObject struct {
	OwnerUID int64 `json:"ownerUid"`
	presenceObjectPose
}

func (o presenceObjectPose) valid() bool {
	if o.ID == 0 || len(o.Position) != 3 || len(o.Rotation) != 4 {
		return false
	}
	switch o.Kind {
	case "boat":
		if o.Model != presenceWoodBoat {
			return false
		}
	case "vehicle":
		rule, known := presenceVehicles[o.Model]
		if !known || !rule.validStance(o.Stance) {
			return false
		}
	case "rodPod":
		if _, ok := presenceRodPodModels[o.Model]; !ok {
			return false
		}
	case "setRod":
		if !presenceRodModelName.MatchString(o.Model) || !presenceFishGUID.MatchString(o.GUID) || o.GUID == "00000000000000000000000000000000" {
			return false
		}
	default:
		return false
	}
	if o.Kind != "setRod" && o.GUID != "" {
		return false
	}
	if o.Kind != "vehicle" && o.Stance != "" {
		return false
	}
	for _, v := range o.Position {
		if math.Abs(v) > 100_000 {
			return false
		}
	}
	var length float64
	for _, v := range o.Rotation {
		length += v * v
	}
	return length >= 0.96 && length <= 1.04
}

func presenceDistanceSquared(ax, az, bx, bz float64) float64 {
	dx, dz := ax-bx, az-bz
	return dx*dx + dz*dz
}

func (o presenceObjectPose) distanceSquared(p presencePeer) float64 {
	return presenceDistanceSquared(o.Position[0], o.Position[2], p.X, p.Z)
}

type presenceBoatUse struct {
	mu       sync.Mutex
	callID   uint32
	waiting  bool
	until    int64
	ticketID int64
	boarded  bool
}

func (b *presenceBoatUse) request(payload []byte) {
	if len(payload) < 11 || payload[9] != 3 || (payload[10] != 7 && payload[10] != 10) {
		return
	}
	env, ok := proto.ParseEnvelope(payload)
	if !ok || env.Marker != -1 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if env.Sub == 7 {
		b.callID, b.waiting = env.CallID, true
	} else if len(env.Body) > 0 {
		// Use the same request-body markers as the game server's boat_use handler.
		switch env.Body[len(env.Body)-1] {
		case 0x0e:
			b.boarded = true
		case 0x0f:
			b.boarded = false
		}
	}
}

func (b *presenceBoatUse) response(payload []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.waiting {
		return
	}
	env, ok := proto.ParseEnvelope(payload)
	if !ok || env.CallID != b.callID || (env.Marker != -2 && env.Marker != -3) {
		return
	}
	b.waiting = false
	if env.Marker != -2 || len(env.Body) > 2048 {
		return
	}
	v, n, err := proto.DecodeValue(env.Body, 0, wiregen.Table())
	if err == nil && n == len(env.Body) && v != nil && v.Class == "bplepbfgpmk" && v.FieldCount() >= 10 {
		f := v.Field(9)
		ticket := v.Field(5)
		b.until = proto.FiletimeToUnix(int64(f.U64()))
		b.ticketID = int64(ticket.U64())
	}
}

// Only model counts belonging to this account are used. These are display
// samples and do not write ownership or boat state to the game database.
func ownedPresenceObjects(ctx context.Context, db *store.DB, session *clientSession, pose *presencePeer, level string, rented bool) error {
	if len(pose.Objects) == 0 {
		return nil
	}
	var models []string
	seenModel := make(map[string]bool)
	var rods []any
	for _, object := range pose.Objects {
		if object.Kind == "rodPod" && presenceRodPodModels[object.Model] != 0 && !seenModel[object.Model] {
			models = append(models, object.Model)
			seenModel[object.Model] = true
		}
		if object.Kind == "setRod" {
			rods = append(rods, object.GUID)
		}
	}
	ownedRods := make(map[string]string, len(rods))
	if len(rods) > 0 {
		args := append([]any{session.userid}, rods...)
		query := `SELECT guid, lower(item_id) FROM item WHERE uid=? AND qty>0 AND guid IN (?` +
			strings.Repeat(",?", len(rods)-1) + `)`
		rows, err := db.SQL.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var guid, model string
			if err := rows.Scan(&guid, &model); err != nil {
				return err
			}
			ownedRods[guid] = model
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	owned := make(map[string]int)
	if len(models) > 0 {
		args := make([]any, 0, 2*len(models)+1)
		for _, model := range models {
			args = append(args, model, presenceRodPodModels[model])
		}
		args = append(args, session.userid)
		// Older holdings can have the text key alone. A populated catalog ID
		// takes precedence so one item can authorize only its own model.
		q := `WITH requested(model, catalog_id) AS (VALUES ` + strings.Repeat("(?,?),", len(models)-1) + `(?,?))
			SELECT requested.model, count(*) FROM item JOIN requested
			ON item.numeric_id = requested.catalog_id
			OR (COALESCE(item.numeric_id, 0) = 0 AND lower(item.item_id) = requested.model)
			WHERE item.uid = ? GROUP BY requested.model`
		rows, err := db.SQL.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var model string
			var count int
			if err := rows.Scan(&model, &count); err != nil {
				return err
			}
			owned[model] = count
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	vehicleAccepted := false
	filtered := pose.Objects[:0]
	for _, object := range pose.Objects {
		if object.isVehicle() {
			if !vehicleAccepted && object.permittedVehicle(level, rented) && object.canSeat(*pose) {
				filtered = append(filtered, object)
				vehicleAccepted = true
			}
		} else if object.Kind == "setRod" {
			if ownedRods[object.GUID] == object.Model {
				delete(ownedRods, object.GUID)
				object.GUID = ""
				filtered = append(filtered, object)
			}
		} else if owned[object.Model] > 0 {
			filtered = append(filtered, object)
			owned[object.Model]--
		}
	}
	pose.Objects = filtered
	return nil
}
