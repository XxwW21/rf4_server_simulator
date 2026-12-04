package gateway

import (
	"cmp"
	"slices"
	"time"
)

const (
	playerPresenceMapInterval         = 500 * time.Millisecond
	playerPresenceMaxMarkers          = 48
	playerPresenceMaxMarkerCandidates = 64
)

type presenceMapMarker struct {
	UID  int64   `json:"uid"`
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Z    float64 `json:"z"`
}

// Called under the presence mutex. A nil snapshot means no refresh was made.
func (g *presenceSpatial) mapMarkerCandidates(session *clientSession, scope presenceScope, origin presencePeer, now time.Time) []*presenceSample {
	entry := g.live[origin.UID]
	if entry.sample == nil || entry.sample.session != session || entry.sample.scope != scope || now.Before(entry.nextMapRefresh) {
		return nil
	}
	entry.nextMapRefresh = now.Add(playerPresenceMapInterval)
	g.live[origin.UID] = entry

	type candidate struct {
		sample   *presenceSample
		distance float64
	}
	compare := func(a, b candidate) int {
		if nearest := cmp.Compare(a.distance, b.distance); nearest != 0 {
			return nearest
		}
		return cmp.Compare(a.sample.pose.UID, b.sample.pose.UID)
	}
	// Leave room for candidates currently travelling or losing their session.
	// The delivery check removes them using the latest persisted location.
	var closest [playerPresenceMaxMarkerCandidates]candidate
	nearest := closest[:0]
	for uid := range g.scopes[scope] {
		if uid == origin.UID {
			continue
		}
		sample := g.live[uid].sample
		if now.Sub(sample.seen) >= playerPresenceTTL || sample.session.closed.Load() {
			g.remove(uid)
			continue
		}
		next := candidate{sample: sample, distance: presenceDistanceSquared(sample.pose.X, sample.pose.Z, origin.X, origin.Z)}
		if len(nearest) == cap(nearest) && compare(next, nearest[len(nearest)-1]) >= 0 {
			continue
		}
		at, _ := slices.BinarySearchFunc(nearest, next, compare)
		nearest = nearest[:min(len(nearest)+1, cap(nearest))]
		copy(nearest[at+1:], nearest[at:])
		nearest[at] = next
	}
	samples := make([]*presenceSample, len(nearest))
	for i, item := range nearest {
		samples[i] = item.sample
	}
	return samples
}
