package gateway

import (
	"context"
	"database/sql"
	"math"
	"regexp"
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
	guide    string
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
		r.waiting, r.guid, r.model, r.guide, r.resolved = false, "", "", "", false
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
		r.guid, r.model, r.guide, r.resolved = guid, "", "", false
		r.rig = presenceRigModels{}
	}
}

var presenceRodModelName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,79}$`)
var presenceRodBendHex = regexp.MustCompile(`^[0-9a-f]+$`)

// The persisted cnolibojkao.f2 child contains the installed ring set.
// knocoeggfdk.f3 is its numeric definition ID. An absent component uses the
// stock rod default on the renderer.
const presenceRodGuideJoin = ` LEFT JOIN item_def guide ON guide.category=5 AND guide.numeric_id=CASE
	WHEN rod.wire_class='cnolibojkao' AND json_valid(rod.fields_json)
		AND json_extract(rod.fields_json, '$[2].v.class')='knocoeggfdk'
	THEN json_extract(rod.fields_json, '$[2].v.fields[3].v') END `

func (r *presenceRodSelection) heldModels(ctx context.Context, db *store.DB, uid int64) (string, string) {
	r.mu.Lock()
	guid, model, guide, resolved := r.guid, r.model, r.guide, r.resolved
	r.mu.Unlock()
	if guid == "" || resolved {
		return model, guide
	}
	err := db.SQL.QueryRowContext(ctx, `SELECT lower(COALESCE(rod.item_id,'')), lower(COALESCE(guide.item_id,''))
		FROM item rod`+presenceRodGuideJoin+`WHERE rod.guid=? AND rod.uid=? AND rod.qty>0`, guid, uid).Scan(&model, &guide)
	if err != nil && err != sql.ErrNoRows {
		return "", ""
	}
	if !presenceRodModelName.MatchString(model) {
		model, guide = "", ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.guid != guid {
		return "", ""
	}
	r.model, r.guide, r.resolved = model, guide, true
	return model, guide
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

func (r *presenceRodSelection) selectedGUID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.guid
}

type presenceRodPose struct {
	Model    string    `json:"model"`
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	Skeleton uint32    `json:"skeleton,omitempty"`
	Bend     string    `json:"bend,omitempty"`
	Guide    string    `json:"guide,omitempty"`
}

func validPresenceHandPose(position, rotation []float64) bool {
	return validPresenceHandPoseAtReach(position, rotation, 1.5)
}

func validPresenceHandPoseAtReach(position, rotation []float64, reach float64) bool {
	return len(position) == 3 && math.Hypot(math.Hypot(position[0], position[1]), position[2]) <= reach && validPresenceRotation(rotation)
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
	if r.Guide != "" || !presenceRodModelName.MatchString(r.Model) || !validPresenceHandPose(r.Position, r.Rotation) {
		return false
	}
	// Each joint uses four signed 16-bit quaternion values, encoded as hex.
	if r.Bend == "" && r.Skeleton != 0 || r.Bend != "" &&
		(r.Skeleton == 0 || len(r.Bend) < 4*16 || len(r.Bend) > 48*16 || len(r.Bend)%16 != 0 || !presenceRodBendHex.MatchString(r.Bend)) {
		return false
	}
	return true
}
