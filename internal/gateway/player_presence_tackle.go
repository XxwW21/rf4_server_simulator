package gateway

import (
	"context"
	"time"

	"rf4server/internal/store"
)

const (
	presenceReelSlot   = 6
	presenceBobberSlot = 28
)

type presenceTackle struct {
	Reel     *presenceTacklePose    `json:"reel,omitempty"`
	Bobber   *presenceTacklePose    `json:"bobber,omitempty"`
	Terminal []presenceTerminalPart `json:"terminal,omitempty"`
	rodGUID  string
}

type presenceTacklePose struct {
	Model    string                `json:"model"`
	Position []float64             `json:"position"`
	Rotation []float64             `json:"rotation"`
	Render   *presenceBobberRender `json:"render,omitempty"`
}

type presenceBobberRender struct {
	Position []float64 `json:"position"`
	Rotation []float64 `json:"rotation"`
	Scale    float64   `json:"scale"`
}

func (r presenceTacklePose) validReel() bool {
	return r.Render == nil && presenceRodModelName.MatchString(r.Model) && validPresenceHandPose(r.Position, r.Rotation)
}

func (t presenceTackle) valid(pose presencePeer) bool {
	if t.Reel == nil && t.Bobber == nil && len(t.Terminal) == 0 {
		return false
	}
	if len(t.Terminal) != 0 && (!pose.TerminalDisplay || !validTerminalParts(t.Terminal, pose, playerPresenceMaxTerminalParts)) {
		return false
	}
	if r := t.Reel; r != nil && !r.validReel() {
		return false
	}
	if b := t.Bobber; b != nil && (!presenceRodModelName.MatchString(b.Model) ||
		!validFishingPoint(b.Position, pose, playerPresenceMaxCastRange) || !validPresenceRotation(b.Rotation)) {
		return false
	}
	if b := t.Bobber; b != nil && b.Render != nil {
		render := b.Render
		origin := presencePeer{X: b.Position[0], Y: b.Position[1], Z: b.Position[2]}
		if !pose.GearDetails || !validFishingPoint(render.Position, origin, 5) || !validPresenceRotation(render.Rotation) ||
			render.Scale < .05 || render.Scale > 8 {
			return false
		}
	}
	return true
}

func (t *presenceTackle) withoutRenderPose() *presenceTackle {
	if t.Bobber == nil || t.Bobber.Render == nil {
		return t
	}
	copyTackle, copyBobber := *t, *t.Bobber
	copyBobber.Render = nil
	copyTackle.Bobber = &copyBobber
	return &copyTackle
}

type presenceRigModels struct {
	rodGUID        string
	reel           string
	bobber         string
	terminal       presenceMountedTerminals
	terminalLoaded bool
	until          time.Time
}

func (r *presenceRodSelection) rigModels(ctx context.Context, db *store.DB, uid int64, rodGUID string, now time.Time, terminal bool) presenceRigModels {
	r.mu.Lock()
	if rodGUID == "" || r.guid != rodGUID {
		r.mu.Unlock()
		return presenceRigModels{}
	}
	cached := r.rig
	r.mu.Unlock()
	if cached.rodGUID == rodGUID && now.Before(cached.until) && (!terminal || cached.terminalLoaded) {
		return cached
	}

	// This index is the existing read projection of the rod's real f4/f5 tree.
	// Query it only for active tackle publishers, once per rod per second.
	rows, err := queryPresenceRigParts(ctx, db, uid, []any{rodGUID}, true, terminal)
	if err != nil {
		return presenceRigModels{}
	}
	defer rows.Close()
	result := presenceRigModels{rodGUID: rodGUID, until: now.Add(time.Second), terminalLoaded: terminal}
	if terminal {
		result.terminal = make(presenceMountedTerminals)
	}
	for rows.Next() {
		var slot int
		var rigGUID, model, alias string
		if err := rows.Scan(&rigGUID, &slot, &model, &alias); err != nil {
			return presenceRigModels{}
		}
		switch {
		case slot == presenceReelSlot && result.reel == "":
			result.reel = model
		case slot == presenceBobberSlot && result.bobber == "":
			result.bobber = model
		default:
			if terminal {
				result.terminal.add(slot, model, alias)
			}
		}
	}
	if rows.Err() != nil {
		return presenceRigModels{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.guid != rodGUID {
		return presenceRigModels{}
	}
	if r.rig.rodGUID == rodGUID && r.rig.until.After(result.until) && (!terminal || r.rig.terminalLoaded) {
		return r.rig
	}
	r.rig = result
	return result
}

func (p *presencePeer) bindTackle(ctx context.Context, db *store.DB, session *clientSession, rodGUID string, now time.Time) {
	t := p.Tackle
	if t == nil {
		return
	}
	if rodGUID == "" {
		p.Tackle = nil
		return
	}
	if p.Animation == nil || p.Animation.Parameters.Flags&1 == 0 {
		t.Reel, t.Bobber = nil, nil
		if len(t.Terminal) == 0 {
			p.Tackle = nil
			return
		}
	}
	models := session.presenceRod.rigModels(ctx, db, p.UID, rodGUID, now, len(t.Terminal) != 0)
	if t.Reel != nil && (p.Rod == nil || models.reel != t.Reel.Model) {
		t.Reel = nil
	}
	if t.Bobber != nil && models.bobber != t.Bobber.Model {
		t.Bobber = nil
	}
	t.Terminal = models.terminal.filter(t.Terminal)
	if t.Reel == nil && t.Bobber == nil && len(t.Terminal) == 0 {
		p.Tackle = nil
		return
	}
	t.rodGUID = rodGUID
}

func (t *presenceTackle) withoutTerminal() *presenceTackle {
	if len(t.Terminal) == 0 {
		return t
	}
	if t.Reel == nil && t.Bobber == nil {
		return nil
	}
	copyTackle := *t
	copyTackle.Terminal = nil
	return &copyTackle
}
