package gateway

import (
	"context"
	"math"
	"slices"
	"time"

	"rf4server/internal/store"
)

const (
	playerPresenceFishingRange             = 60
	playerPresenceMaxFishing               = 6
	playerPresenceMaxPlacedLines           = 4
	playerPresenceLegacyLinePoints         = 8
	playerPresenceMaxLinePoints            = 16
	playerPresenceMaxCastRange             = 500
	playerPresenceMaxTipDistance           = 24
	playerPresenceMaxBottomLeaderLength    = 52
	playerPresenceBottomLeaderJoinDistance = 2
)

type presenceFishTransform struct {
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	Scale    float64   `json:"scale"`
	Body     string    `json:"body"`
	ID       string    `json:"id"`
}

type presenceFishingLines struct {
	Line         [][]float64 `json:"line,omitempty"`
	BelowFloat   [][]float64 `json:"belowFloat,omitempty"`
	BottomLeader [][]float64 `json:"bottomLeader,omitempty"`
}

type presenceFishingInput struct {
	presenceFishingLines
	Fish *presenceFishTransform `json:"fish,omitempty"`
}

type presenceFishing struct {
	presenceFishingLines
	Fish     *presenceFishVisual `json:"fish,omitempty"`
	rod      string
	fishRod  string
	lineFish string
	fish     *presenceFishTransform
}

type presenceFishVisual struct {
	presenceFishTransform
	Species string  `json:"species"`
	Model   string  `json:"model,omitempty"`
	Prop    string  `json:"prop,omitempty"`
	Length  float64 `json:"length"`
}

func validFishingPoint(point []float64, pose presencePeer, maxDistance float64) bool {
	if len(point) != 3 {
		return false
	}
	for _, v := range point {
		if math.Abs(v) > 100_000 || math.IsNaN(v) {
			return false
		}
	}
	dx, dy, dz := point[0]-pose.X, point[1]-pose.Y, point[2]-pose.Z
	return dx*dx+dy*dy+dz*dz <= maxDistance*maxDistance
}

func (p presencePeer) linePointLimit() int {
	if p.DetailedFishingLines {
		return playerPresenceMaxLinePoints
	}
	return playerPresenceLegacyLinePoints
}

func (input presenceFishingLines) withinPointLimit(limit int) bool {
	return len(input.Line) <= limit && len(input.BelowFloat) <= limit && len(input.BottomLeader) <= limit
}

func (input presenceFishingLines) valid(pose presencePeer) bool {
	if !input.withinPointLimit(pose.linePointLimit()) ||
		len(input.Line) == 1 || len(input.BelowFloat) == 1 || len(input.BottomLeader) == 1 ||
		!pose.GearDetails && len(input.BelowFloat) != 0 {
		return false
	}

	for _, point := range input.BelowFloat {
		if !validFishingPoint(point, pose, playerPresenceMaxCastRange) {
			return false
		}
	}
	for i, point := range input.Line {
		distance := float64(playerPresenceMaxCastRange)
		if i == 0 {
			distance = playerPresenceMaxTipDistance
		}
		if !validFishingPoint(point, pose, distance) {
			return false
		}
	}
	length := 0.0
	for i, point := range input.BottomLeader {
		if !validFishingPoint(point, pose, playerPresenceMaxCastRange) {
			return false
		}
		if i > 0 {
			prev := input.BottomLeader[i-1]
			length += math.Hypot(math.Hypot(point[0]-prev[0], point[1]-prev[1]), point[2]-prev[2])
		}
	}
	if length > playerPresenceMaxBottomLeaderLength {
		return false
	}
	return true
}

func (input presenceFishingLines) empty() bool {
	return len(input.Line) == 0 && len(input.BelowFloat) == 0 && len(input.BottomLeader) == 0
}

func (input presenceFishingInput) valid(pose presencePeer) bool {
	if !input.presenceFishingLines.valid(pose) ||
		!pose.BottomLeaderDisplay && len(input.BottomLeader) != 0 || input.empty() && input.Fish == nil {
		return false
	}
	if fish := input.Fish; fish != nil {
		if !validFishingPoint(fish.Position, pose, playerPresenceMaxCastRange) || len(fish.Rotation) != 4 ||
			!(fish.Scale >= .02 && fish.Scale <= 24) || !presenceFishGUID.MatchString(fish.ID) ||
			fish.ID == "00000000000000000000000000000000" || !presenceRodModelName.MatchString(fish.Body) {
			return false
		}
		var length float64
		for _, q := range fish.Rotation {
			length += q * q
		}
		return length >= .96 && length <= 1.04
	}
	return true
}

func (input presenceFishingLines) validPlaced(position []float64) bool {
	origin := presencePeer{X: position[0], Y: position[1], Z: position[2], GearDetails: true, DetailedFishingLines: true}
	if input.empty() || !input.valid(origin) {
		return false
	}
	if len(input.BelowFloat) != 0 {
		point := input.BelowFloat[0]
		anchor := presencePeer{X: point[0], Y: point[1], Z: point[2]}
		for _, point := range input.BelowFloat[1:] {
			if !validFishingPoint(point, anchor, 52) {
				return false
			}
		}
	}
	return true
}

func (input *presenceFishingLines) bindBottomLeader(mounted presenceMountedTerminals, terminal []presenceTerminalPart) {
	if len(input.BottomLeader) == 0 {
		return
	}
	if mounted.hasBottomWeight() {
		top := input.BottomLeader[0]
		anchor := presencePeer{X: top[0], Y: top[1], Z: top[2]}
		if len(input.Line) != 0 && validFishingPoint(input.Line[len(input.Line)-1], anchor, playerPresenceBottomLeaderJoinDistance) {
			return
		}
		for _, part := range terminal {
			if (part.Kind == "sinker" || part.Kind == "feeder") && validFishingPoint(part.Position, anchor, playerPresenceBottomLeaderJoinDistance) {
				return
			}
		}
	}
	input.BottomLeader = nil
}

func (p presencePeer) fishVisualRod(selected string) string {
	if p.fishingRod != nil {
		return *p.fishingRod
	}
	return selected
}

func (p *presencePeer) bindFishing(ctx context.Context, db *store.DB, owner *clientSession, rodGUID string, now time.Time) {
	f := p.Fishing
	if f == nil {
		return
	}
	f.rod = rodGUID
	fishRod := p.fishVisualRod(rodGUID)
	hasHeldAnimation := p.Animation != nil && p.Animation.Parameters.Flags&1 != 0
	hasMountedTerminal := p.Tackle != nil && len(p.Tackle.Terminal) != 0
	if rodGUID == "" || fishRod != rodGUID || !hasHeldAnimation && !hasMountedTerminal {
		// A hooked fish on the native held set can outlive the animation flag or a stale equip reply.
		if target := owner.presenceFish.target(fishRod); target != nil && target.hooked && !target.Landed {
			f.lineFish = target.ID
		} else {
			f.presenceFishingLines = presenceFishingLines{}
		}
	}
	if f.fish != nil {
		fish := owner.presenceFish.entryForVisual(fishRod, f.fish.ID)
		if fish.GUID != "" && (fish.Prop == "" || fish.Prop == f.fish.Body) {
			f.fishRod = fish.rod
			f.Fish = &presenceFishVisual{
				presenceFishTransform: *f.fish, Species: fish.Species, Model: fish.Model, Prop: fish.Prop, Length: fish.Length,
			}
		}
		f.fish = nil
	}
	tackle := p.Tackle
	if tackle != nil && tackle.rodGUID != fishRod {
		tackle = nil
	}
	if len(f.BelowFloat) != 0 {
		if tackle == nil || tackle.Bobber == nil {
			f.BelowFloat = nil
		} else {
			position := tackle.Bobber.Position
			origin := presencePeer{X: position[0], Y: position[1], Z: position[2]}
			for _, point := range f.BelowFloat {
				if !validFishingPoint(point, origin, 50) {
					f.BelowFloat = nil
					break
				}
			}
		}
	}
	if len(f.BottomLeader) != 0 {
		models := owner.presenceRod.rigModels(ctx, db, p.UID, fishRod, now, true)
		var terminal []presenceTerminalPart
		if tackle != nil {
			terminal = tackle.Terminal
		}
		f.bindBottomLeader(models.terminal, terminal)
	}
	if f.empty() && f.Fish == nil {
		p.Fishing = nil
	}
}

// Keep the largest remaining deflection when sending a detailed line to an older launcher.
func legacyPresenceLine(points [][]float64) [][]float64 {
	if len(points) <= playerPresenceLegacyLinePoints {
		return points
	}
	selected := make([]int, 2, playerPresenceLegacyLinePoints)
	selected[1] = len(points) - 1
	for len(selected) < playerPresenceLegacyLinePoints {
		knot, insertAt := 0, 0
		maxError := .015 * .015
		for slot := 1; slot < len(selected); slot++ {
			lo, hi := selected[slot-1], selected[slot]
			a, b := points[lo], points[hi]
			dx, dy, dz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
			length := dx*dx + dy*dy + dz*dz
			for i := lo + 1; i < hi; i++ {
				p := points[i]
				x, y, z := p[0]-a[0], p[1]-a[1], p[2]-a[2]
				t := 0.0
				if length > 0 {
					t = math.Max(0, math.Min(1, (x*dx+y*dy+z*dz)/length))
				}
				x, y, z = x-t*dx, y-t*dy, z-t*dz
				if err := x*x + y*y + z*z; err > maxError {
					knot, insertAt, maxError = i, slot, err
				}
			}
		}
		if insertAt == 0 {
			break
		}
		selected = slices.Insert(selected, insertAt, knot)
	}
	path := make([][]float64, 0, len(selected))
	for _, i := range selected {
		path = append(path, points[i])
	}
	return path
}

func (input *presenceFishingLines) forObserver(observer presencePeer, keepBelowFloat bool) *presenceFishingLines {
	trim := !input.withinPointLimit(observer.linePointLimit())
	if !trim && (observer.BottomLeaderDisplay || len(input.BottomLeader) == 0) && (keepBelowFloat || len(input.BelowFloat) == 0) {
		return input
	}
	lines := *input
	if !observer.BottomLeaderDisplay {
		lines.BottomLeader = nil
	}
	if !keepBelowFloat {
		lines.BelowFloat = nil
	}
	if trim {
		lines.Line = legacyPresenceLine(lines.Line)
		lines.BelowFloat = legacyPresenceLine(lines.BelowFloat)
		lines.BottomLeader = legacyPresenceLine(lines.BottomLeader)
	}
	return &lines
}

func (p presencePeer) visibleFishing(observer presencePeer, owner *clientSession, distanceSquared float64) *presenceFishing {
	if p.Fishing == nil || !observer.FishingVisuals || distanceSquared > playerPresenceFishingRange*playerPresenceFishingRange {
		return nil
	}
	held := owner.presenceRod.selectedGUID()
	lines := &presenceFishingLines{}
	showLine := held != "" && held == p.Fishing.rod
	if id := p.Fishing.lineFish; id != "" {
		rod := p.fishVisualRod(held)
		fight := owner.presenceFish.entryForVisual(rod, id)
		showLine = (held == p.Fishing.rod || held == rod) && fight.hooked && !fight.landed
	}
	if showLine {
		lines = p.Fishing.presenceFishingLines.forObserver(observer, observer.GearDetails && observer.TackleDisplay)
	}
	fish := p.Fishing.Fish
	if fish != nil {
		entry := owner.presenceFish.entryForVisual(p.fishVisualRod(held), fish.ID)
		if entry.GUID == "" || entry.rod != p.Fishing.fishRod {
			fish = nil
		}
	}
	if lines.empty() && fish == nil {
		return nil
	}
	if lines == &p.Fishing.presenceFishingLines && fish == p.Fishing.Fish {
		return p.Fishing
	}
	visible := *p.Fishing
	visible.presenceFishingLines = *lines
	visible.Fish = fish
	return &visible
}
