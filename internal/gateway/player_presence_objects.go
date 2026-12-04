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
	ID         uint32                  `json:"id"`
	Kind       string                  `json:"kind"`
	Model      string                  `json:"model"`
	Position   []float64               `json:"position"`
	Rotation   []float64               `json:"rotation"`
	GUID       string                  `json:"guid,omitempty"`
	Stance     string                  `json:"stance,omitempty"`
	GroundRest *presenceGroundRestPose `json:"groundRest,omitempty"`
	RackHeight []float64               `json:"rackHeight,omitempty"`
	Reel       *presenceTacklePose     `json:"reel,omitempty"`
	Terminal   []presenceTerminalPart  `json:"terminal,omitempty"`
	Fishing    *presenceFishingLines   `json:"fishing,omitempty"`
	Guide      string                  `json:"guide,omitempty"`
}

type presenceGroundRestPose struct {
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
}

type presenceObject struct {
	OwnerUID int64 `json:"ownerUid"`
	presenceObjectPose
}

func (o presenceObjectPose) valid() bool {
	if o.ID == 0 || o.Guide != "" || !validPresenceObjectTransform(o.Position, o.Rotation) {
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
	if len(o.RackHeight) != 0 {
		if o.Kind != "rodPod" || len(o.RackHeight) != 2 {
			return false
		}
		// Stock standNear/standFar local Y limits, with 1 mm for sampling.
		minHeight, maxHeight := .458, .615
		if o.Model == "rod_pod" {
			minHeight, maxHeight = .601, .834
		}
		for _, height := range o.RackHeight {
			if !(height >= minHeight && height <= maxHeight) {
				return false
			}
		}
	}
	if o.Reel != nil && (o.Kind != "setRod" || !o.Reel.validReel()) {
		return false
	}
	if len(o.Terminal) != 0 {
		origin := presencePeer{X: o.Position[0], Y: o.Position[1], Z: o.Position[2]}
		if o.Kind != "setRod" || !validTerminalParts(o.Terminal, origin, playerPresenceMaxPlacedTerminalParts) {
			return false
		}
	}
	if o.Fishing != nil && (o.Kind != "setRod" || !o.Fishing.validPlaced(o.Position)) {
		return false
	}
	if o.Kind != "vehicle" && o.Stance != "" {
		return false
	}
	if rest := o.GroundRest; rest != nil {
		if o.Kind != "setRod" || !validPresenceObjectTransform(rest.Position, rest.Rotation) {
			return false
		}
		// The two supports belong to this placed rod and share its visibility.
		var distance float64
		for i, v := range rest.Position {
			delta := v - o.Position[i]
			distance += delta * delta
		}
		if distance > 25 {
			return false
		}
	}
	return true
}

func validPresenceObjectTransform(position, rotation []float64) bool {
	if len(position) != 3 || !validPresenceRotation(rotation) {
		return false
	}
	for _, v := range position {
		if !(math.Abs(v) <= 100_000) {
			return false
		}
	}
	return true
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
	hasPlacedReel := false
	for _, object := range pose.Objects {
		if object.Kind == "rodPod" && presenceRodPodModels[object.Model] != 0 && !seenModel[object.Model] {
			models = append(models, object.Model)
			seenModel[object.Model] = true
		}
		if object.Kind == "setRod" {
			rods = append(rods, object.GUID)
			hasPlacedReel = hasPlacedReel || object.Reel != nil
		}
	}
	type placedRodModels struct{ rod, reel, guide string }
	ownedRods := make(map[string]placedRodModels, len(rods))
	if len(rods) > 0 {
		args := append([]any{hasPlacedReel, presenceReelSlot, session.userid}, rods...)
		query := `SELECT rod.guid, lower(rod.item_id), CASE WHEN ? THEN COALESCE((
				SELECT lower(part.item_id)
				FROM rig_component rc JOIN item part ON part.guid = rc.guid
				WHERE rc.rig_guid = rod.guid AND rc.slot = ? AND part.uid = rod.uid AND part.qty > 0
				ORDER BY rc.ordinal LIMIT 1), '') ELSE '' END, lower(COALESCE(guide.item_id,''))
			FROM item rod` + presenceRodGuideJoin + `WHERE rod.uid=? AND rod.qty>0 AND rod.guid IN (?` +
			strings.Repeat(",?", len(rods)-1) + `)`
		rows, err := db.SQL.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var guid string
			var models placedRodModels
			if err := rows.Scan(&guid, &models.rod, &models.reel, &models.guide); err != nil {
				return err
			}
			ownedRods[guid] = models
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	var terminalRods []any
	for _, object := range pose.Objects {
		if (len(object.Terminal) != 0 || object.Fishing != nil && len(object.Fishing.BottomLeader) != 0) &&
			ownedRods[object.GUID].rod == object.Model {
			terminalRods = append(terminalRods, object.GUID)
		}
	}
	terminals, err := readPlacedTerminalModels(ctx, db, session.userid, terminalRods)
	if err != nil {
		return err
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
	if pose.Tool != nil && presenceRodPodModels[pose.Tool.Model] != 0 {
		owned[pose.Tool.Model]--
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
			if models := ownedRods[object.GUID]; models.rod == object.Model {
				delete(ownedRods, object.GUID)
				mounted := terminals[object.GUID]
				object.Terminal = mounted.filter(object.Terminal)
				if object.Fishing != nil {
					object.Fishing.bindBottomLeader(mounted, object.Terminal)
					if object.Fishing.empty() {
						object.Fishing = nil
					}
				}
				object.GUID = ""
				object.Guide = models.guide
				if object.Reel != nil && object.Reel.Model != models.reel {
					object.Reel = nil
				}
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
