package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"rf4server/internal/i18n"
	"rf4server/internal/store"
)

const (
	fishDisplayPath        = "/fish-display/snapshot"
	fishDisplayMaxDeployed = 17
)

type fishDisplayCatch struct {
	State   string `json:"state"`
	Name    string `json:"name,omitempty"`
	WeightG uint32 `json:"weightG,omitempty"`
	Grade   uint32 `json:"grade,omitempty"`
	Stamina *uint8 `json:"stamina,omitempty"`
}

type fishDisplayRod struct {
	Slot  int64              `json:"slot,omitempty"`
	Held  bool               `json:"held,omitempty"`
	State string             `json:"state"`
	Fish  []fishDisplayCatch `json:"fish"`
}

func (s *LoginServer) serveFishDisplay(db *store.DB, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.cfg.NativeGameLogin || s.realtime == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	secret := r.Header.Get(store.GameStoreSessionHeader)
	if r.TLS == nil || !store.ValidGameStoreSecret(secret) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	ctx := r.Context()
	now := time.Now().Unix()
	id, err := scanPresenceIdentity(db.SQL.QueryRowContext(ctx,
		presenceIdentityQuery+" AND s.secret_hash=? AND p.banned=0", now, presenceHash(secret)))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusUnauthorized)
		return
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	session := s.realtime.gameSession(id)
	if session == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	profile, err := db.GetProfile(ctx, id.uid)
	if err != nil || profile == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if profile.Banned || !store.MembershipAt(profile.Membership, profile.MembershipExp, now).Active {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var deployed []string
	if values, present := r.URL.Query()["deployed"]; present {
		var valid bool
		deployed, valid = parseFishDisplayDeployed(values)
		if !valid {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	rods, err := fishDisplayRods(ctx, db, session, time.Now(), deployed)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !s.realtime.currentSession(session) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(struct {
		Rods []fishDisplayRod `json:"rods"`
	}{rods})
}

func parseFishDisplayDeployed(values []string) ([]string, bool) {
	if len(values) != 1 || len(values[0]) > 33*fishDisplayMaxDeployed-1 {
		return nil, false
	}
	if values[0] == "" {
		return []string{}, true
	}
	guids := strings.Split(values[0], ",")
	if len(guids) > fishDisplayMaxDeployed {
		return nil, false
	}
	for _, guid := range guids {
		if nonzeroPresenceFishGUID(guid) == "" {
			return nil, false
		}
	}
	return guids, true
}

type fishDisplayObservedRod struct {
	waiting bool
	fish    []presenceFightEntry
}

func (s *presenceFishState) displayEntries() map[string]fishDisplayObservedRod {
	s.mu.Lock()
	defer s.mu.Unlock()
	byRod := make(map[string]fishDisplayObservedRod, len(s.casts))
	for rod := range s.casts {
		byRod[rod] = fishDisplayObservedRod{waiting: true}
	}
	for _, entry := range s.fish {
		rod := byRod[entry.rod]
		rod.fish = append(rod.fish, entry)
		byRod[entry.rod] = rod
	}
	return byRod
}

func fishDisplayRods(ctx context.Context, db *store.DB, session *clientSession, now time.Time, deployed []string) ([]fishDisplayRod, error) {
	entries := session.presenceFish.displayEntries()
	held := session.presenceRod.selectedGUID()
	if deployed != nil {
		active := make(map[string]fishDisplayObservedRod, len(deployed))
		for _, guid := range deployed {
			active[guid] = entries[guid]
		}
		entries = active
	} else if len(entries) == 0 && held != "" {
		entries[held] = fishDisplayObservedRod{}
	}
	rods := make([]fishDisplayRod, 0, len(entries))
	if len(entries) == 0 {
		return rods, nil
	}
	shortcuts, err := db.ListShortcuts(ctx, session.userid)
	if err != nil {
		return nil, err
	}
	// Prefer the smallest real shortcut, with the active unbound rods following it.
	guids := make([]string, 0, len(entries))
	slots := make(map[string]int64, len(shortcuts))
	for _, shortcut := range shortcuts {
		guid := strings.ToLower(shortcut.GUID)
		if _, visible := entries[guid]; !visible {
			continue
		}
		if _, seen := slots[guid]; !seen && shortcut.Slot > 0 {
			slots[guid] = shortcut.Slot
			guids = append(guids, guid)
		}
	}
	var unbound []string
	for guid := range entries {
		if _, bound := slots[guid]; !bound {
			unbound = append(unbound, guid)
		}
	}
	slices.Sort(unbound)
	guids = append(guids, unbound...)
	args := make([]any, 0, len(guids)+1)
	args = append(args, session.userid)
	for _, guid := range guids {
		args = append(args, guid)
	}
	rows, err := db.SQL.QueryContext(ctx, `SELECT i.guid
		FROM item i LEFT JOIN rig r ON r.guid=i.guid AND r.uid=i.uid
		WHERE i.uid=? AND i.qty>0 AND (r.guid IS NOT NULL OR i.wire_class='cnolibojkao')
		AND i.guid IN (`+strings.Repeat("?,", len(guids)-1)+`?)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	owned := make(map[string]bool, len(guids))
	for rows.Next() {
		var guid string
		if err := rows.Scan(&guid); err != nil {
			return nil, err
		}
		owned[guid] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, guid := range guids {
		if !owned[guid] {
			continue
		}
		entry := entries[guid]
		fish := entry.fish
		rod := fishDisplayRod{Slot: slots[guid], Held: guid == held, State: "idle", Fish: make([]fishDisplayCatch, 0, len(fish))}
		if entry.waiting {
			rod.State = "waiting"
		}
		slices.SortFunc(fish, func(a, b presenceFightEntry) int {
			if a.sequence < b.sequence {
				return -1
			}
			if a.sequence > b.sequence {
				return 1
			}
			return strings.Compare(a.GUID, b.GUID)
		})
		for _, entry := range fish {
			item := fishDisplayCatch{State: "bite"}
			if entry.hooked {
				item.State, item.WeightG = "hooked", entry.weightG
				item.Name = i18n.FishName("zh", entry.Species, "")
				if entry.Prop != "" {
					item.Name, item.WeightG = "福袋", 0
				} else if entry.grade >= 2 && entry.grade <= 4 {
					item.Grade = entry.grade
				}
				if entry.landed {
					item.State = "landed"
				} else if !entry.staminaAt.IsZero() && now.Sub(entry.staminaAt) <= 6*time.Second {
					stamina := entry.stamina
					item.Stamina = &stamina
				}
			}
			rod.Fish = append(rod.Fish, item)
		}
		rods = append(rods, rod)
	}
	return rods, nil
}
