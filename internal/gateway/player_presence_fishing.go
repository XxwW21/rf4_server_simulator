package gateway

import "math"

const (
	playerPresenceFishingRange   = 60
	playerPresenceMaxFishing     = 6
	playerPresenceMaxLinePoints  = 8
	playerPresenceMaxCastRange   = 500
	playerPresenceMaxTipDistance = 24
)

type presenceFishTransform struct {
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	Scale    float64   `json:"scale"`
	Body     string    `json:"body"`
	ID       string    `json:"id"`
}

type presenceFishingInput struct {
	Line       [][]float64            `json:"line,omitempty"`
	BelowFloat [][]float64            `json:"belowFloat,omitempty"`
	Fish       *presenceFishTransform `json:"fish,omitempty"`
}

type presenceFishing struct {
	Line       [][]float64         `json:"line,omitempty"`
	BelowFloat [][]float64         `json:"belowFloat,omitempty"`
	Fish       *presenceFishVisual `json:"fish,omitempty"`
	rod        string
	fish       *presenceFishTransform
}

type presenceFishVisual struct {
	presenceFishTransform
	Species string  `json:"species"`
	Model   string  `json:"model,omitempty"`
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

func (input presenceFishingInput) valid(pose presencePeer) bool {
	if len(input.Line) > playerPresenceMaxLinePoints || len(input.Line) == 1 ||
		len(input.Line) == 0 && len(input.BelowFloat) == 0 && input.Fish == nil {
		return false
	}
	if len(input.BelowFloat) > playerPresenceMaxLinePoints || len(input.BelowFloat) == 1 || !pose.GearDetails && len(input.BelowFloat) != 0 {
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

func (p *presencePeer) bindFishing(owner *clientSession, rodGUID string) {
	f := p.Fishing
	if f == nil {
		return
	}
	f.rod = rodGUID
	if f.rod == "" || p.Animation == nil || p.Animation.Parameters.Flags&1 == 0 {
		p.Fishing = nil
		return
	}
	if f.fish != nil {
		fish := owner.presenceFish.lookup(f.rod, f.fish.ID)
		if fish.GUID != "" {
			f.Fish = &presenceFishVisual{*f.fish, fish.Species, fish.Model, fish.Length}
		}
		f.fish = nil
	}
	if len(f.BelowFloat) != 0 {
		if p.Tackle == nil || p.Tackle.Bobber == nil {
			f.BelowFloat = nil
		} else {
			position := p.Tackle.Bobber.Position
			origin := presencePeer{X: position[0], Y: position[1], Z: position[2]}
			for _, point := range f.BelowFloat {
				if !validFishingPoint(point, origin, 50) {
					f.BelowFloat = nil
					break
				}
			}
		}
	}
	if len(f.Line) == 0 && len(f.BelowFloat) == 0 && f.Fish == nil {
		p.Fishing = nil
	}
}

func (p presencePeer) visibleFishing(observer presencePeer, owner *clientSession, distanceSquared float64) *presenceFishing {
	if p.Fishing == nil || !observer.FishingVisuals || distanceSquared > playerPresenceFishingRange*playerPresenceFishingRange ||
		!owner.presenceRod.stillHolding(p.Fishing.rod) {
		return nil
	}
	if (observer.GearDetails && observer.TackleDisplay || len(p.Fishing.BelowFloat) == 0) &&
		(p.Fishing.Fish == nil || owner.presenceFish.lookup(p.Fishing.rod, p.Fishing.Fish.ID).GUID != "") {
		return p.Fishing
	}
	visible := *p.Fishing
	if !observer.GearDetails || !observer.TackleDisplay {
		visible.BelowFloat = nil
	}
	if f := visible.Fish; f != nil && owner.presenceFish.lookup(visible.rod, f.ID).GUID == "" {
		visible.Fish = nil
	}
	if len(visible.Line) == 0 && len(visible.BelowFloat) == 0 && visible.Fish == nil {
		return nil
	}
	return &visible
}
