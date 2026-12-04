package gateway

import (
	"math"
	"slices"
	"time"
)

type presenceScope struct {
	level string
	scene string
}

type presenceCell struct{ x, z int }

type presenceCellKey struct {
	presenceScope
	presenceCell
}

type presenceEntry struct {
	sample         *presenceSample
	cellKeys       [1 + playerPresenceMaxOwnedObjects]presenceCell
	cellCount      int
	nextMapRefresh time.Time
}

func cellAt(x, z float64) presenceCell {
	return presenceCell{int(math.Floor(x / playerPresenceRange)), int(math.Floor(z / playerPresenceRange))}
}

type presenceSpatial struct {
	live      map[int64]presenceEntry
	cells     map[presenceCellKey]map[int64]struct{}
	scopes    map[presenceScope]map[int64]struct{}
	nextSweep time.Time
}

func newPresenceSpatial() presenceSpatial {
	return presenceSpatial{
		live:   make(map[int64]presenceEntry),
		cells:  make(map[presenceCellKey]map[int64]struct{}),
		scopes: make(map[presenceScope]map[int64]struct{}),
	}
}

func (g *presenceSpatial) store(sample presenceSample) {
	uid := sample.pose.UID
	old := g.live[uid]
	if old.sample != nil && old.sample.session == sample.session && sample.seen.Before(old.sample.seen) {
		return
	}
	// A remote object can stay in a different cell from its owner.
	entry := presenceEntry{sample: &sample}
	keys := entry.cellKeys[:0]
	keys = append(keys, cellAt(sample.pose.X, sample.pose.Z))
	for _, object := range sample.pose.Objects {
		cell := cellAt(object.Position[0], object.Position[2])
		if !slices.Contains(keys, cell) {
			keys = append(keys, cell)
		}
	}
	entry.cellCount = len(keys)
	sameScope := old.sample != nil && old.sample.scope == sample.scope
	if sameScope && old.sample.session == sample.session {
		entry.nextMapRefresh = old.nextMapRefresh
	}
	if !sameScope {
		if old.sample != nil {
			g.removeFromScope(uid, old.sample.scope)
		}
		if g.scopes[sample.scope] == nil {
			g.scopes[sample.scope] = make(map[int64]struct{})
		}
		g.scopes[sample.scope][uid] = struct{}{}
	}
	if !sameScope || !slices.Equal(old.cellKeys[:old.cellCount], keys) {
		g.removeCells(uid, old)
		for _, cell := range keys {
			key := presenceCellKey{sample.scope, cell}
			if g.cells[key] == nil {
				g.cells[key] = make(map[int64]struct{})
			}
			g.cells[key][uid] = struct{}{}
		}
	}
	g.live[uid] = entry
}

func (g *presenceSpatial) remove(uid int64) {
	old, ok := g.live[uid]
	if !ok {
		return
	}
	delete(g.live, uid)
	g.removeFromScope(uid, old.sample.scope)
	g.removeCells(uid, old)
}

func (g *presenceSpatial) removeFromScope(uid int64, scope presenceScope) {
	members := g.scopes[scope]
	delete(members, uid)
	if len(members) == 0 {
		delete(g.scopes, scope)
	}
}

func (g *presenceSpatial) removeCells(uid int64, old presenceEntry) {
	for _, cell := range old.cellKeys[:old.cellCount] {
		key := presenceCellKey{old.sample.scope, cell}
		members := g.cells[key]
		delete(members, uid)
		if len(members) == 0 {
			delete(g.cells, key)
		}
	}
}

func (g *presenceSpatial) nearby(scope presenceScope, origin presencePeer, now time.Time) []*presenceSample {
	if !now.Before(g.nextSweep) {
		g.nextSweep = now.Add(playerPresenceTTL)
		for uid, entry := range g.live {
			if now.Sub(entry.sample.seen) >= playerPresenceTTL {
				g.remove(uid)
			}
		}
	}
	center := cellAt(origin.X, origin.Z)
	var samples []*presenceSample
	seen := make(map[int64]struct{})
	for dz := -1; dz <= 1; dz++ {
		for dx := -1; dx <= 1; dx++ {
			key := presenceCellKey{scope, presenceCell{center.x + dx, center.z + dz}}
			for uid := range g.cells[key] {
				if uid == origin.UID {
					continue
				}
				if _, ok := seen[uid]; ok {
					continue
				}
				seen[uid] = struct{}{}
				sample := g.live[uid].sample
				if now.Sub(sample.seen) >= playerPresenceTTL || sample.session.closed.Load() {
					g.remove(uid)
					continue
				}
				if presenceDistanceSquared(sample.pose.X, sample.pose.Z, origin.X, origin.Z) <= playerPresenceRangeSquared {
					samples = append(samples, sample)
					continue
				}
				for _, object := range sample.pose.Objects {
					if object.distanceSquared(origin) <= playerPresenceRangeSquared {
						samples = append(samples, sample)
						break
					}
				}
			}
		}
	}
	return samples
}
