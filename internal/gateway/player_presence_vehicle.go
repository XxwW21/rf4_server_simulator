package gateway

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"rf4server/internal/store"
)

const presenceBoatTicketCategory = 39

type presenceVehicleRule struct {
	rental bool
	levels []string
}

func (v presenceVehicleRule) validStance(stance string) bool {
	if v.rental {
		return stance == "standing" || stance == "seated" || stance == "wheel"
	}
	return stance == "driving"
}

// Controller-backed scene objects from the stock 4.0.25034 client.
var presenceVehicles = map[string]presenceVehicleRule{
	"vamos_rb_250_grey_ticket": {true, []string{"level_003_viiveri_lake"}},
	"p_boat_vam_rb1": {true, []string{
		"level_003_viiveri_lake", "level_005_volhov", "level_006_ladoga", "level_008_sura_river", "level_009_ahtuba", "level_013_sev_don",
	}},
	"aluboat_01": {true, []string{
		"level_005_volhov", "level_006_ladoga", "level_008_sura_river", "level_009_ahtuba", "level_013_sev_don", "level_015_tunguska",
	}},
	"kostroma_rb_400_red_rent": {true, []string{
		"level_005_volhov", "level_006_ladoga", "level_008_sura_river", "level_009_ahtuba", "level_011_ladoga_02",
	}},
	"kostroma_rb_400_red": {true, []string{"level_015_tunguska"}},
	"altea_ab_520_ticket": {true, []string{"level_011_ladoga_02"}},
	"sb_tour25_ticket":    {true, []string{"level_012_north_sea"}},
	"us_boat_01":          {true, []string{"level_019_american_pond"}},
	"quad_new":            {false, []string{"level_014_carp_lake"}},
	"pickup":              {false, []string{"level_019_american_pond"}},
}

func loadPresenceBoatTicketLevels(ctx context.Context, db *store.DB) (map[int64]string, error) {
	definitions, err := db.ListItemDefsByCategory(ctx, presenceBoatTicketCategory)
	if err != nil {
		return nil, err
	}
	levels := make(map[int64]string, len(definitions))
	for _, ticket := range definitions {
		var attributes struct {
			Level string `json:"dhaenhabecc"`
		}
		if json.Unmarshal([]byte(ticket.AttrsJSON), &attributes) == nil && attributes.Level != "" {
			levels[ticket.NumericID] = attributes.Level
		}
	}
	return levels, nil
}

func (p *playerPresence) rentalStatus(session *clientSession, level string, now time.Time) bool {
	b := &session.presenceBoat
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.boarded && b.until > now.Unix() && p.ticketLevel(b.ticketID) == level
}

func (p *playerPresence) ticketLevel(ticketID int64) string {
	if ticketID == 0 {
		return playerPresenceLevel
	}
	return p.boatTicketLevels[ticketID]
}

func (p *playerPresence) clearForeignRental(session *clientSession, level string) {
	b := &session.presenceBoat
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.until != 0 && p.ticketLevel(b.ticketID) != level {
		b.until, b.ticketID = 0, 0
		if !b.waiting {
			b.boarded = false
		}
	}
}

func (o presenceObjectPose) isVehicle() bool {
	return o.Kind == "boat" || o.Kind == "vehicle"
}

func (o presenceObjectPose) permittedVehicle(level string, rented bool) bool {
	if o.Kind == "boat" {
		return level == playerPresenceLevel && rented
	}
	if o.Kind != "vehicle" {
		return false
	}
	rule, known := presenceVehicles[o.Model]
	return known && slices.Contains(rule.levels, level) && (!rule.rental || rented)
}

func (o presenceObjectPose) canSeat(owner presencePeer) bool {
	reach, height := 8., 6.
	if o.Kind == "boat" {
		reach = 10
	} else if presenceVehicles[o.Model].rental {
		reach, height = 25, 12
	}
	deltaY := o.Position[1] - owner.Y
	return o.distanceSquared(owner) <= reach*reach && deltaY >= -height && deltaY <= height
}
