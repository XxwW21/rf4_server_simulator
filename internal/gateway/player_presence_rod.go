package gateway

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"strings"
	"sync"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

type presenceRodSelection struct {
	mu       sync.Mutex
	callID   uint32
	waiting  bool
	guid     string
	model    string
	resolved bool
	rig      presenceRigModels
}

// Observe the existing equip RPC. The server's 158 reply is the source of the
// selected rod GUID, and a late reply cannot resurrect a rod after rod/put.
func (r *presenceRodSelection) request(payload []byte) {
	if len(payload) < 11 || (payload[9] != 17 && payload[9] != 14 && payload[9] != 13) {
		return
	}
	env, ok := proto.ParseEnvelope(payload)
	if !ok || env.Marker != -1 {
		return
	}
	switch {
	case env.Main == 17 && env.Sub == 7, env.Main == 14 && env.Sub == 1:
		r.mu.Lock()
		r.callID, r.waiting = env.CallID, true
		r.mu.Unlock()
	case env.Main == 17 && env.Sub == 8, env.Main == 13 && env.Sub == 4:
		r.mu.Lock()
		r.waiting, r.guid, r.model, r.resolved = false, "", "", false
		r.rig = presenceRigModels{}
		r.mu.Unlock()
	}
}

func (r *presenceRodSelection) response(payload []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.waiting {
		return
	}
	env, ok := proto.ParseEnvelope(payload)
	if !ok || env.CallID != r.callID || (env.Marker != -2 && env.Marker != -3) {
		return
	}
	r.waiting = false
	if env.Marker != -2 || len(env.Body) > 128 {
		return
	}
	v, n, err := proto.DecodeValue(env.Body, 0, wiregen.Table())
	if err != nil || n != len(env.Body) || v == nil || v.Class != "lfnjkiffphn" || v.FieldCount() != 4 {
		return
	}
	field := v.Field(0)
	guid := field.Hex
	if guid == "00000000000000000000000000000000" {
		guid = ""
	}
	if r.guid != guid {
		r.guid, r.model, r.resolved = guid, "", false
		r.rig = presenceRigModels{}
	}
}

var presenceRodModelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,79}$`)
var presenceRodBendHex = regexp.MustCompile(`^[0-9a-f]+$`)

func (r *presenceRodSelection) heldModel(ctx context.Context, db *store.DB, uid int64) string {
	r.mu.Lock()
	guid, model, resolved := r.guid, r.model, r.resolved
	r.mu.Unlock()
	if guid == "" || resolved {
		return model
	}
	row, err := db.GetItemByGUID(ctx, guid)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	if row != nil && row.UID == uid {
		candidate := strings.ToLower(row.ItemID)
		if presenceRodModelName.MatchString(candidate) {
			model = candidate
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.guid != guid {
		return ""
	}
	r.model, r.resolved = model, true
	return model
}

func (r *presenceRodSelection) stillHeld(model string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolved && r.model == model
}

func (r *presenceRodSelection) heldGUID(model string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved && model != "" && r.model == model {
		return r.guid
	}
	return ""
}

func (r *presenceRodSelection) stillHolding(guid string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return guid != "" && r.guid == guid
}

type presenceRodPose struct {
	Model    string    `json:"model"`
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	Skeleton uint32    `json:"skeleton,omitempty"`
	Bend     string    `json:"bend,omitempty"`
}

func validPresenceHandPose(position, rotation []float64) bool {
	return len(position) == 3 && math.Hypot(math.Hypot(position[0], position[1]), position[2]) <= 1.5 && validPresenceRotation(rotation)
}

func validPresenceRotation(rotation []float64) bool {
	if len(rotation) != 4 {
		return false
	}
	var length float64
	for _, v := range rotation {
		length += v * v
	}
	return length >= 0.96 && length <= 1.04
}

func (r *presenceRodPose) valid() bool {
	if !presenceRodModelName.MatchString(r.Model) || !validPresenceHandPose(r.Position, r.Rotation) {
		return false
	}
	// Each joint uses four signed 16-bit quaternion values, encoded as hex.
	if r.Bend == "" && r.Skeleton != 0 || r.Bend != "" &&
		(r.Skeleton == 0 || len(r.Bend) < 4*16 || len(r.Bend) > 48*16 || len(r.Bend)%16 != 0 || !presenceRodBendHex.MatchString(r.Bend)) {
		return false
	}
	return true
}
