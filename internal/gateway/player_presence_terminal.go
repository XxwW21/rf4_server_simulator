package gateway

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"rf4server/internal/store"
)

const (
	playerPresenceMaxTerminalParts        = 8
	playerPresenceMaxPlacedTerminalParts  = 4
	playerPresenceMaxVisibleTerminalParts = 40
	presenceTerminalSlots                 = "12,13,17,27,29,31,38,44"
)

type presenceTerminalPart struct {
	Kind     string               `json:"kind"`
	Model    string               `json:"model"`
	Position []float64            `json:"position"`
	Rotation []float64            `json:"rotation"`
	Scale    []float64            `json:"scale,omitempty"`
	Branches []presenceLureBranch `json:"branches,omitempty"`
}

type presenceLureBranch struct {
	Slot     string    `json:"slot"`
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	Scale    []float64 `json:"scale,omitempty"`
}

var presenceLureBranchSlots = []string{
	"rootRing", "spinnerBlade", "swivelSpoon", "spoonPointBlade", "swivelConnector",
	"hookRing1", "hookRing2", "hookRing3",
}

var presenceTerminalKinds = map[int]string{
	12: "hook",
	17: "lure",
	27: "bait",
	29: "sinker",
	31: "feeder",
	38: "rocket",
	44: "sbirolino",
}

func validTerminalParts(parts []presenceTerminalPart, origin presencePeer, maxParts int) bool {
	if len(parts) > maxParts {
		return false
	}
	for _, part := range parts {
		switch part.Kind {
		case "hook", "lure", "bait", "sinker", "feeder", "rocket", "sbirolino":
		default:
			return false
		}
		if !presenceRodModelName.MatchString(part.Model) ||
			!validFishingPoint(part.Position, origin, playerPresenceMaxCastRange) ||
			!validPresenceRotation(part.Rotation) || !validTerminalScale(part.Scale) || !part.validBranches() {
			return false
		}
	}
	return true
}

func validTerminalScale(scale []float64) bool {
	if scale != nil && len(scale) != 3 {
		return false
	}
	for _, axis := range scale {
		if !(axis >= .01 && axis <= 12) {
			return false
		}
	}
	return true
}

func (part presenceTerminalPart) validBranches() bool {
	if len(part.Branches) == 0 {
		return true
	}
	if part.Kind != "lure" || len(part.Branches) > len(presenceLureBranchSlots) {
		return false
	}
	seen := make(map[string]bool, len(part.Branches))
	for _, branch := range part.Branches {
		if !slices.Contains(presenceLureBranchSlots, branch.Slot) || seen[branch.Slot] ||
			!validPresenceHandPoseAtReach(branch.Position, branch.Rotation, 1) || !validTerminalScale(branch.Scale) {
			return false
		}
		seen[branch.Slot] = true
	}
	return true
}

func terminalPartsWithoutBranches(parts []presenceTerminalPart) []presenceTerminalPart {
	for i, part := range parts {
		if len(part.Branches) == 0 {
			continue
		}
		visible := slices.Clone(parts)
		for j := i; j < len(visible); j++ {
			visible[j].Branches = nil
		}
		return visible
	}
	return parts
}

type presenceTerminalKey struct{ kind, model string }
type presenceMountedTerminals map[presenceTerminalKey]int

func (m presenceMountedTerminals) hasBottomWeight() bool {
	for part, count := range m {
		if count > 0 && (part.kind == "sinker" || part.kind == "feeder") {
			return true
		}
	}
	return false
}

func (m presenceMountedTerminals) add(slot int, model, alias string) {
	kind := presenceTerminalKinds[slot]
	if kind == "" {
		return
	}
	if model != "" {
		m[presenceTerminalKey{kind, model}]++
	}
	if alias != "" && alias != model {
		m[presenceTerminalKey{kind, alias}]++
	}
}

func (m presenceMountedTerminals) filter(parts []presenceTerminalPart) []presenceTerminalPart {
	if len(parts) == 0 || len(m) == 0 {
		return nil
	}
	seen := make(map[presenceTerminalKey]int, len(parts))
	out := parts[:0]
	for _, part := range parts {
		key := presenceTerminalKey{part.Kind, part.Model}
		if seen[key] < m[key] {
			seen[key]++
			out = append(out, part)
		}
	}
	return out
}

func readPlacedTerminalModels(ctx context.Context, db *store.DB, uid int64, rods []any) (map[string]presenceMountedTerminals, error) {
	if len(rods) == 0 {
		return nil, nil
	}
	rows, err := queryPresenceRigParts(ctx, db, uid, rods, false, true)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]presenceMountedTerminals, len(rods))
	for rows.Next() {
		var guid, model, alias string
		var slot int
		if err := rows.Scan(&guid, &slot, &model, &alias); err != nil {
			return nil, err
		}
		if result[guid] == nil {
			result[guid] = make(presenceMountedTerminals)
		}
		result[guid].add(slot, model, alias)
	}
	return result, rows.Err()
}

func queryPresenceRigParts(ctx context.Context, db *store.DB, uid int64, rods []any, held, terminal bool) (*sql.Rows, error) {
	args := append([]any{uid}, rods...)
	slots := presenceTerminalSlots
	if held {
		slots = "6,28"
		if terminal {
			slots += "," + presenceTerminalSlots
		}
	}
	scope := `part.uid = ? AND rc.slot IN (` + slots + `) AND rc.rig_guid IN (?` + strings.Repeat(",?", len(rods)-1) + `)`
	if !terminal {
		return db.SQL.QueryContext(ctx, `SELECT rc.rig_guid, rc.slot, lower(part.item_id), ''
			FROM rig_component rc JOIN item part ON part.guid = rc.guid
			WHERE `+scope+` AND part.item_id IS NOT NULL ORDER BY rc.slot, rc.ordinal`, args...)
	}
	// Live lure hooks, including factory hooks with no item row, reside in the
	// mounted lure's instance f0. Read its actual child IDs so a removed hook or
	// another lure's stock model cannot be presented on the selected rod.
	return db.SQL.QueryContext(ctx, `WITH mounted AS (
		SELECT rc.rig_guid, rc.slot, rc.ordinal, part.fields_json, def.category,
		       COALESCE(lower(NULLIF(part.item_id, '')), lower(def.item_id), '') AS model,
		       CASE WHEN rc.slot=27 AND json_valid(def.attrs_json)
		            THEN COALESCE(lower(json_extract(def.attrs_json, '$.chfafilgifj')), '') ELSE '' END AS alias
		FROM rig_component rc JOIN item part ON part.guid = rc.guid
		LEFT JOIN item_def def ON def.numeric_id = part.numeric_id
		WHERE `+scope+` AND (rc.slot NOT IN (13,29,31) OR part.qty > 0)
	)
	SELECT rig_guid, slot, model, alias FROM (
		SELECT rig_guid, CASE WHEN slot=13 AND category=29 THEN 29 ELSE slot END AS slot, ordinal, model, alias
		FROM mounted
		UNION ALL
		SELECT mounted.rig_guid, 12, hook.key, lower(def.item_id), ''
		FROM mounted
		JOIN json_each(CASE WHEN mounted.slot=17 AND json_valid(mounted.fields_json) THEN
			CASE WHEN json_extract(mounted.fields_json, '$[0].v.code')='60'
			THEN json_extract(mounted.fields_json, '$[0].v.items') END END) AS hook
		JOIN item_def def ON def.category=12 AND def.numeric_id=CASE WHEN hook.type='object' THEN
			CASE WHEN json_extract(hook.value, '$.class')='agedjipcnpe'
			AND json_extract(hook.value, '$.fields[1].g') <> ''
			THEN json_extract(hook.value, '$.fields[4].v') END END
		WHERE def.item_id IS NOT NULL
	) ORDER BY rig_guid, slot, ordinal`, args...)
}
