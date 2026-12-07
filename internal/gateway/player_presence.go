package gateway

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"rf4server/internal/fishmaps"
	"rf4server/internal/metrics"
	"rf4server/internal/store"
)

const (
	playerPresencePath          = "/player-presence/update"
	playerPresenceLevelHeader   = "X-RF4-Presence-Level"
	playerPresenceWorldHeader   = "X-RF4-Presence-World"
	playerPresenceNorthSea      = "level_012_north_sea"
	playerPresenceLevel         = "level_001_lake"
	playerPresenceScene         = "loc1_01"
	playerPresenceTTL           = 3 * time.Second
	playerPresenceRange         = 120.0
	playerPresenceRangeSquared  = playerPresenceRange * playerPresenceRange
	playerPresenceBendDistance  = 35.0
	playerPresenceAnimatorRange = 60.0
	playerPresenceMaxBentRods   = 6
	playerPresenceMax           = 24
)

// SetPresenceRealtime connects the login HTTP handler to the authenticated game
// connections. It is called once before Start.
func (s *LoginServer) SetPresenceRealtime(realtime *RealtimeServer, obs *metrics.Server) {
	s.realtime = realtime
	if !s.cfg.PlayerPresence || realtime == nil {
		return
	}
	if storage, ok := s.store.(*SQLiteStore); ok {
		levels := make(map[string]bool, len(s.cfg.PlayerPresenceMaps))
		for _, level := range s.cfg.PlayerPresenceMaps {
			levels[level] = true
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		tickets, err := loadPresenceBoatTicketLevels(ctx, storage.DB)
		cancel()
		if err != nil {
			s.log.Warn("读取联机船票地图失败", "err", err)
		}
		p := &playerPresence{db: storage.DB, realtime: realtime, now: time.Now, levels: levels, boatTicketLevels: tickets, spatial: newPresenceSpatial()}
		if obs != nil {
			reg := obsRegistry(obs)
			p.requestDuration = metrics.NewHistogram(reg, "gateway_player_presence_request_duration_seconds", "角色同步请求耗时", []float64{.001, .0025, .005, .010, .025, .050, .100, .250})
			p.snapshotSize = metrics.NewHistogram(reg, "gateway_player_presence_snapshot_bytes", "角色同步响应大小", []float64{256, 1024, 4096, 8192, 16384, 32768, 65536})
		}
		s.playerPresence = p
	}
}

func (p *playerPresence) allowsLevel(level string) bool {
	_, public := fishmaps.TextureFor(level)
	return (public || level == store.GiftPondLevel) && (len(p.levels) == 0 || p.levels[level])
}

type playerPresence struct {
	db               *store.DB
	realtime         *RealtimeServer
	now              func() time.Time
	levels           map[string]bool
	boatTicketLevels map[int64]string
	requestDuration  prometheus.Histogram
	snapshotSize     prometheus.Histogram
	mu               sync.Mutex
	spatial          presenceSpatial
}

type presenceSample struct {
	session   *clientSession
	seen      time.Time
	pose      presencePeer
	scope     presenceScope
	cellKeys  [1 + playerPresenceMaxOwnedObjects]presenceCell
	cellCount int
}

type presencePeer struct {
	UID                   int64                    `json:"uid"`
	Name                  string                   `json:"name"`
	X                     float64                  `json:"x"`
	Y                     float64                  `json:"y"`
	Z                     float64                  `json:"z"`
	Yaw                   float64                  `json:"yaw"`
	Animation             *presenceAnimation       `json:"animation,omitempty"`
	NativeAnimation       *presenceNativeAnimation `json:"nativeAnimation,omitempty"`
	Aboard                bool                     `json:"aboard,omitempty"`
	VehicleStance         string                   `json:"vehicleStance,omitempty"`
	Rod                   *presenceRodPose         `json:"rod,omitempty"`
	Tool                  *presenceToolPose        `json:"tool,omitempty"`
	ToolDisplay           bool                     `json:"-"`
	HandGearDisplay       bool                     `json:"-"`
	GroundbaitBallDisplay bool                     `json:"-"`
	Tackle                *presenceTackle          `json:"tackle,omitempty"`
	TackleDisplay         bool                     `json:"-"`
	GearDetails           bool                     `json:"-"`
	GroundRestDisplay     bool                     `json:"-"`
	RackHeightDisplay     bool                     `json:"-"`
	PlacedReelDisplay     bool                     `json:"-"`
	PlacedLineDisplay     bool                     `json:"-"`
	BottomLeaderDisplay   bool                     `json:"-"`
	DetailedFishingLines  bool                     `json:"-"`
	TerminalDisplay       bool                     `json:"-"`
	LureBranchesDisplay   bool                     `json:"-"`
	VehicleDisplay        bool                     `json:"-"`
	MapMarkers            bool                     `json:"-"`
	toolGUID              string
	rentalGaff            bool
	Fishing               *presenceFishing `json:"fishing,omitempty"`
	FishingVisuals        bool             `json:"-"`
	fishingRod            *string
	Objects               []presenceObjectPose `json:"-"`
}

// This sample drives the observer's upper-body layer. The client checks the
// state against the animation controller for the supported game version.
type presenceAnimation struct {
	State      uint32                      `json:"state"`
	Phase      float64                     `json:"phase"`
	Parameters presenceAnimationParameters `json:"parameters"`
}

type presenceAnimationParameters struct {
	Flags       uint16 `json:"flags"`
	ItemType    int8   `json:"itemType"`
	Source      int8   `json:"source"`
	Destination int8   `json:"destination"`
	ThrowMode   int8   `json:"throwMode"`
}

type presenceIdentity struct {
	uid       int64
	name      string
	level     string
	scene     string
	tokenHash string
	loginHash string
}

func presenceHash(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

func (id presenceIdentity) matches(session *clientSession) bool {
	if session.userid != id.uid {
		return false
	}
	hash := presenceHash(session.token)
	return hash == id.tokenHash || hash == id.loginHash
}

const presenceIdentityQuery = `SELECT s.uid, p.name, COALESCE(p.last_level_key, ''), COALESCE(p.last_scene, ''), s.token_hash, s.login_token_hash
	FROM game_store_session s JOIN account a ON a.userid=s.uid JOIN profile p ON p.uid=s.uid
	WHERE s.expires>? AND a.status='active'`

func scanPresenceIdentity(row interface{ Scan(...any) error }) (presenceIdentity, error) {
	var id presenceIdentity
	err := row.Scan(&id.uid, &id.name, &id.level, &id.scene, &id.tokenHash, &id.loginHash)
	return id, err
}

func (r *RealtimeServer) currentSession(session *clientSession) bool {
	return session != nil && !session.closed.Load() && r.byID(session.id) == session &&
		r.ownsToken(session.token, session.id)
}

func (r *RealtimeServer) gameSession(id presenceIdentity) *clientSession {
	r.ownerMu.Lock()
	full := r.presenceOwners[id.tokenHash]
	short := r.presenceOwners[id.loginHash]
	r.ownerMu.Unlock()
	for _, sid := range [2]uint64{max(full, short), min(full, short)} {
		session := r.byID(sid)
		if session != nil && session.userid == id.uid && r.currentSession(session) {
			return session
		}
	}
	return nil
}

func decodePresencePose(w http.ResponseWriter, r *http.Request) (presencePeer, string, error) {
	var body struct {
		Scene                 string                   `json:"scene"`
		X                     *float64                 `json:"x"`
		Y                     *float64                 `json:"y"`
		Z                     *float64                 `json:"z"`
		Yaw                   *float64                 `json:"yaw"`
		Rod                   *presenceRodPose         `json:"rod"`
		Tool                  *presenceToolInput       `json:"tool"`
		ToolDisplay           bool                     `json:"toolDisplay"`
		HandGearDisplay       bool                     `json:"handGearDisplay"`
		GroundbaitBallDisplay bool                     `json:"groundbaitBallDisplay"`
		Tackle                *presenceTackle          `json:"tackle"`
		TackleDisplay         bool                     `json:"tackleDisplay"`
		GearDetails           bool                     `json:"gearDetails"`
		GroundRestDisplay     bool                     `json:"groundRestDisplay"`
		RackHeightDisplay     bool                     `json:"rackHeightDisplay"`
		PlacedReelDisplay     bool                     `json:"placedReelDisplay"`
		PlacedLineDisplay     bool                     `json:"placedLineDisplay"`
		BottomLeaderDisplay   bool                     `json:"bottomLeaderDisplay"`
		DetailedFishingLines  bool                     `json:"detailedFishingLines"`
		TerminalDisplay       bool                     `json:"terminalDisplay"`
		LureBranchesDisplay   bool                     `json:"lureBranchesDisplay"`
		VehicleDisplay        bool                     `json:"vehicleDisplay"`
		MapMarkers            bool                     `json:"mapMarkers"`
		Fishing               *presenceFishingInput    `json:"fishing"`
		FishingVisuals        bool                     `json:"fishingVisuals"`
		FishingRod            *string                  `json:"fishingRod"`
		Objects               []presenceObjectPose     `json:"objects"`
		NativeAnimation       *presenceNativeAnimation `json:"nativeAnimation"`
		Animation             *struct {
			State      uint32                      `json:"state"`
			Phase      *float64                    `json:"phase"`
			Parameters presenceAnimationParameters `json:"parameters"`
		} `json:"animation"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 20*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		return presencePeer{}, "", err
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		return presencePeer{}, "", errors.New("additional JSON content")
	}
	if body.Scene == "" || body.X == nil || body.Y == nil || body.Z == nil || body.Yaw == nil {
		return presencePeer{}, "", errors.New("incomplete pose")
	}
	if math.Abs(*body.X) > 100_000 || math.Abs(*body.Y) > 100_000 || math.Abs(*body.Z) > 100_000 || math.Abs(*body.Yaw) > 360 {
		return presencePeer{}, "", errors.New("pose out of range")
	}
	yaw := math.Mod(*body.Yaw+360, 360)
	pose := presencePeer{X: *body.X, Y: *body.Y, Z: *body.Z, Yaw: yaw,
		FishingVisuals: body.FishingVisuals, ToolDisplay: body.ToolDisplay, HandGearDisplay: body.HandGearDisplay,
		GroundbaitBallDisplay: body.GroundbaitBallDisplay,
		TackleDisplay:         body.TackleDisplay, GearDetails: body.GearDetails, GroundRestDisplay: body.GroundRestDisplay,
		RackHeightDisplay: body.RackHeightDisplay,
		PlacedReelDisplay: body.PlacedReelDisplay, PlacedLineDisplay: body.PlacedLineDisplay, TerminalDisplay: body.TerminalDisplay,
		LureBranchesDisplay: body.LureBranchesDisplay,
		BottomLeaderDisplay: body.BottomLeaderDisplay, DetailedFishingLines: body.DetailedFishingLines,
		VehicleDisplay: body.VehicleDisplay, MapMarkers: body.MapMarkers}
	if tackle := body.Tackle; tackle != nil {
		if !pose.LureBranchesDisplay {
			tackle.Terminal = terminalPartsWithoutBranches(tackle.Terminal)
		}
		if !body.TackleDisplay || !tackle.valid(pose) {
			return presencePeer{}, "", errors.New("invalid tackle visual sample")
		}
		pose.Tackle = tackle
	}
	if tool := body.Tool; tool != nil {
		if !toolSupported(tool.Model, body.ToolDisplay, body.HandGearDisplay, body.GroundbaitBallDisplay) || !tool.valid() {
			return presencePeer{}, "", errors.New("invalid held tool pose")
		}
		pose.Tool, pose.toolGUID = &tool.presenceToolPose, tool.GUID
	}
	if rod := body.FishingRod; rod != nil {
		if !body.FishingVisuals || *rod != "" && nonzeroPresenceFishGUID(*rod) == "" {
			return presencePeer{}, "", errors.New("invalid fishing rod sample")
		}
		pose.fishingRod = rod
	}
	if f := body.Fishing; f != nil {
		if !body.FishingVisuals || !f.valid(pose) {
			return presencePeer{}, "", errors.New("invalid fishing visual sample")
		}
		pose.Fishing = &presenceFishing{presenceFishingLines: f.presenceFishingLines, fish: f.Fish}
	}
	if a := body.Animation; a != nil {
		if a.State == 0 || a.Phase == nil || *a.Phase < 0 || *a.Phase > 1 || a.Parameters.Flags >= 1<<9 {
			return presencePeer{}, "", errors.New("invalid animation sample")
		}
		pose.Animation = &presenceAnimation{State: a.State, Phase: *a.Phase, Parameters: a.Parameters}
	}
	if a := body.NativeAnimation; a != nil {
		if pose.Animation == nil || !a.valid() || a.Layers[1].State != pose.Animation.State || *a.Layers[1].Phase != pose.Animation.Phase {
			return presencePeer{}, "", errors.New("invalid native animation sample")
		}
		pose.NativeAnimation = a
	}
	if body.Rod != nil {
		if !body.Rod.valid() {
			return presencePeer{}, "", errors.New("invalid held rod pose")
		}
		pose.Rod = body.Rod
	}
	if len(body.Objects) > playerPresenceMaxOwnedObjects {
		return presencePeer{}, "", errors.New("too many scene objects")
	}
	seen := make(map[uint32]bool, len(body.Objects))
	for i := range body.Objects {
		object := &body.Objects[i]
		if !pose.LureBranchesDisplay {
			object.Terminal = terminalPartsWithoutBranches(object.Terminal)
		}
		if !object.valid() || object.Fishing != nil && !object.Fishing.withinPointLimit(pose.linePointLimit()) || seen[object.ID] || object.Kind == "setRod" && !body.GearDetails ||
			object.GroundRest != nil && !body.GroundRestDisplay || object.Reel != nil && !body.PlacedReelDisplay ||
			len(object.RackHeight) != 0 && !body.RackHeightDisplay ||
			object.Fishing != nil && (!body.PlacedLineDisplay || !body.FishingVisuals ||
				!body.BottomLeaderDisplay && len(object.Fishing.BottomLeader) != 0) ||
			len(object.Terminal) != 0 && !body.TerminalDisplay ||
			object.Kind == "vehicle" && !body.VehicleDisplay {
			return presencePeer{}, "", errors.New("invalid scene object")
		}
		seen[object.ID] = true
	}
	pose.Objects = body.Objects
	return pose, body.Scene, nil
}

func (p *playerPresence) removeStaleScope(session *clientSession, scope presenceScope) {
	if session == nil {
		return
	}
	p.mu.Lock()
	if current := p.spatial.live[session.userid].sample; current != nil && current.session == session && current.scope != scope {
		p.spatial.remove(session.userid)
	}
	p.mu.Unlock()
}

func (p *playerPresence) publish(session *clientSession, scope presenceScope, pose presencePeer, now time.Time) ([]*presenceSample, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.realtime.currentSession(session) {
		return nil, false
	}
	p.spatial.store(presenceSample{session: session, seen: now, pose: pose, scope: scope})
	return p.spatial.nearby(scope, pose, now), true
}

func (p *playerPresence) visible(ctx context.Context, scope presenceScope, samples, markerSamples []*presenceSample, origin presencePeer, now time.Time) ([]presencePeer, []presenceObject, []presenceMapMarker, error) {
	avatars := make([]*presenceSample, 0, len(samples))
	type objectCandidate struct {
		presenceObject
		session *clientSession
	}
	objects := make([]objectCandidate, 0)
	for _, sample := range samples {
		pose := sample.pose
		if presenceDistanceSquared(pose.X, pose.Z, origin.X, origin.Z) <= playerPresenceRangeSquared {
			avatars = append(avatars, sample)
		}
		for _, object := range pose.Objects {
			if object.Kind == "setRod" && !origin.GearDetails {
				continue
			}
			if object.Kind == "vehicle" && !origin.VehicleDisplay {
				continue
			}
			if object.distanceSquared(origin) <= playerPresenceRangeSquared &&
				(!object.isVehicle() || object.permittedVehicle(scope.level, p.rentalStatus(sample.session, scope.level, now))) {
				objects = append(objects, objectCandidate{presenceObject{OwnerUID: pose.UID, presenceObjectPose: object}, sample.session})
			}
		}
	}
	slices.SortFunc(avatars, func(left, right *presenceSample) int {
		a, b := left.pose, right.pose
		di, dj := presenceDistanceSquared(a.X, a.Z, origin.X, origin.Z), presenceDistanceSquared(b.X, b.Z, origin.X, origin.Z)
		if di == dj {
			return cmp.Compare(a.UID, b.UID)
		}
		return cmp.Compare(di, dj)
	})
	slices.SortFunc(objects, func(a, b objectCandidate) int {
		di, dj := a.distanceSquared(origin), b.distanceSquared(origin)
		if di != dj {
			return cmp.Compare(di, dj)
		}
		if a.OwnerUID != b.OwnerUID {
			return cmp.Compare(a.OwnerUID, b.OwnerUID)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	avatars = avatars[:min(len(avatars), playerPresenceMax)]
	objects = objects[:min(len(objects), playerPresenceMaxObjects)]
	peers := make([]presencePeer, 0, len(avatars))
	visibleObjects := make([]presenceObject, 0, len(objects))
	var markers []presenceMapMarker
	if markerSamples != nil {
		markers = make([]presenceMapMarker, 0, min(len(markerSamples), playerPresenceMaxMarkers))
	}
	owners := make(map[int64]bool, len(avatars)+len(objects)+len(markerSamples))
	for _, sample := range avatars {
		owners[sample.pose.UID] = true
	}
	for _, object := range objects {
		owners[object.OwnerUID] = true
	}
	for _, sample := range markerSamples {
		owners[sample.pose.UID] = true
	}
	if len(owners) == 0 {
		return peers, visibleObjects, markers, nil
	}
	args := make([]any, 0, 3+len(owners))
	args = append(args, now.Unix(), scope.level, scope.scene)
	for uid := range owners {
		args = append(args, uid)
	}
	// Check the saved map of each candidate at delivery time. A player who just
	// travelled is hidden even if their previous in-memory sample has not expired.
	query := presenceIdentityQuery + ` AND p.last_level_key=? AND COALESCE(p.last_scene, '')=? AND s.uid IN (` +
		strings.Repeat("?,", len(owners)-1) + "?)"
	if scope.level == store.GiftPondLevel {
		query += ` AND EXISTS (SELECT 1 FROM trip_state t JOIN place_access a ON a.uid=t.uid AND a.place=t.place
			WHERE t.uid=s.uid AND t.place=? AND a.kind='trip' AND t.remaining_sec>0 AND t.last_consume_ts>0
			AND t.last_consume_ts+t.remaining_sec>?)`
		args = append(args, store.GiftPondLevel, now.Unix())
	}
	rows, err := p.db.SQL.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	eligible := make(map[int64]presenceIdentity, len(owners))
	for rows.Next() {
		id, err := scanPresenceIdentity(rows)
		if err != nil {
			return nil, nil, nil, err
		}
		eligible[id.uid] = id
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	stillVisible := func(uid int64, session *clientSession) bool {
		id, ok := eligible[uid]
		return ok && id.matches(session) && p.realtime.currentSession(session)
	}
	bentRods, fishingRigs := 0, 0
	terminalPartsLeft := playerPresenceMaxVisibleTerminalParts
	for _, sample := range avatars {
		if stillVisible(sample.pose.UID, sample.session) {
			pose := sample.pose
			pose.Name = eligible[pose.UID].name
			pose.Aboard = scope.level == playerPresenceLevel && p.rentalStatus(sample.session, scope.level, now)
			if origin.VehicleDisplay {
				for _, object := range pose.Objects {
					if object.Kind == "vehicle" && object.permittedVehicle(scope.level, p.rentalStatus(sample.session, scope.level, now)) {
						pose.Aboard, pose.VehicleStance = true, object.Stance
						break
					}
				}
			}
			rentalGaffAvailable := pose.rentalGaff &&
				(pose.Aboard || !origin.VehicleDisplay && p.rentalStatus(sample.session, scope.level, now))
			distance := presenceDistanceSquared(pose.X, pose.Z, origin.X, origin.Z)
			if origin.NativeAnimation == nil || distance > playerPresenceAnimatorRange*playerPresenceAnimatorRange {
				pose.NativeAnimation = nil
			}
			if pose.Rod != nil && !sample.session.presenceRod.stillHeld(pose.Rod.Model) {
				pose.Rod = nil
			}
			if pose.Tool != nil && (!toolSupported(pose.Tool.Model, origin.ToolDisplay, origin.HandGearDisplay, origin.GroundbaitBallDisplay) ||
				pose.rentalGaff && !rentalGaffAvailable) {
				pose.Tool = nil
			}
			if pose.Tackle != nil && (!origin.TackleDisplay || !sample.session.presenceRod.stillHolding(pose.Tackle.rodGUID)) {
				pose.Tackle = nil
			} else if pose.Tackle != nil && !origin.GearDetails {
				pose.Tackle = pose.Tackle.withoutRenderPose()
			}
			if pose.Tackle != nil && len(pose.Tackle.Terminal) != 0 {
				if !origin.TerminalDisplay || distance > playerPresenceFishingRange*playerPresenceFishingRange ||
					len(pose.Tackle.Terminal) > terminalPartsLeft {
					pose.Tackle = pose.Tackle.withoutTerminal()
				} else {
					terminalPartsLeft -= len(pose.Tackle.Terminal)
					if !origin.LureBranchesDisplay {
						tackle := *pose.Tackle
						tackle.Terminal = terminalPartsWithoutBranches(tackle.Terminal)
						pose.Tackle = &tackle
					}
				}
			}
			if pose.Rod != nil && pose.Rod.Bend != "" {
				near := distance <= playerPresenceBendDistance*playerPresenceBendDistance
				if near && bentRods < playerPresenceMaxBentRods {
					bentRods++
				} else {
					rod := *pose.Rod
					rod.Bend, rod.Skeleton = "", 0
					pose.Rod = &rod
				}
			}
			if fishingRigs < playerPresenceMaxFishing {
				pose.Fishing = pose.visibleFishing(origin, sample.session, distance)
				if pose.Fishing != nil {
					fishingRigs++
				}
			} else {
				pose.Fishing = nil
			}
			peers = append(peers, pose)
		}
	}
	placedLines := 0
	for _, object := range objects {
		if stillVisible(object.OwnerUID, object.session) {
			if !origin.GroundRestDisplay {
				object.GroundRest = nil
			}
			if !origin.RackHeightDisplay {
				object.RackHeight = nil
			}
			if !origin.PlacedReelDisplay {
				object.Reel = nil
			}
			if object.Fishing != nil {
				object.Fishing = object.Fishing.forObserver(origin, true)
				if !origin.PlacedLineDisplay || !origin.FishingVisuals || placedLines >= playerPresenceMaxPlacedLines ||
					object.Fishing.empty() || object.distanceSquared(origin) > playerPresenceFishingRange*playerPresenceFishingRange {
					object.Fishing = nil
				} else {
					placedLines++
				}
			}
			if !origin.TerminalDisplay || len(object.Terminal) > terminalPartsLeft {
				object.Terminal = nil
			} else if !origin.LureBranchesDisplay {
				object.Terminal = terminalPartsWithoutBranches(object.Terminal)
			}
			terminalPartsLeft -= len(object.Terminal)
			visibleObjects = append(visibleObjects, object.presenceObject)
		}
	}
	for _, sample := range markerSamples {
		pose := sample.pose
		if stillVisible(pose.UID, sample.session) {
			markers = append(markers, presenceMapMarker{UID: pose.UID, Name: eligible[pose.UID].name, X: pose.X, Z: pose.Z})
			if len(markers) == playerPresenceMaxMarkers {
				break
			}
		}
	}
	return peers, visibleObjects, markers, nil
}

func (p *playerPresence) serve(w http.ResponseWriter, r *http.Request) {
	if p.requestDuration != nil {
		start := time.Now()
		defer func() { p.requestDuration.Observe(time.Since(start).Seconds()) }()
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "请求方法无效")
		return
	}
	secret := r.Header.Get(store.GameStoreSessionHeader)
	if r.TLS == nil || !store.ValidGameStoreSecret(secret) {
		fail(http.StatusUnauthorized, "需要有效的游戏登录会话")
		return
	}
	pose, scene, err := decodePresencePose(w, r)
	if err != nil {
		fail(http.StatusBadRequest, "角色位置无效")
		return
	}
	now := p.now()
	id, err := scanPresenceIdentity(p.db.SQL.QueryRowContext(r.Context(), presenceIdentityQuery+" AND s.secret_hash=?", now.Unix(), presenceHash(secret)))
	if errors.Is(err, sql.ErrNoRows) {
		fail(http.StatusUnauthorized, "需要有效的游戏登录会话")
		return
	}
	if err != nil {
		fail(http.StatusInternalServerError, "角色同步暂时不可用")
		return
	}
	session := p.realtime.gameSession(id)
	scope := presenceScope{id.level, id.scene}
	if session != nil {
		p.clearForeignRental(session, id.level)
	}
	level := r.Header.Get(playerPresenceLevelHeader)
	// New clients report the Unity scene's asset name. Where the server stores
	// a subscene, it also partitions that waterway by the saved subscene. Older
	// clients carry only the lake's scene value and stay in that scope.
	if level == "" && id.level == playerPresenceLevel && scene == id.scene && scene == playerPresenceScene {
		level = playerPresenceLevel
	}
	if session == nil || level == "" || level != id.level || !p.allowsLevel(level) || (scene != id.scene && scene != level) {
		p.removeStaleScope(session, scope)
		fail(http.StatusConflict, "当前游戏会话或场景不支持角色同步")
		return
	}
	if level == store.GiftPondLevel {
		deadline, err := store.GiftPondDeadline(r.Context(), p.db.SQL, id.uid)
		if err != nil || deadline <= now.Unix() {
			fail(http.StatusConflict, "本次福袋钓鱼游已结束")
			return
		}
	}
	if level == playerPresenceNorthSea && r.Header.Get(playerPresenceWorldHeader) != "1" {
		p.removeStaleScope(session, scope)
		fail(http.StatusConflict, "当前客户端不支持挪威海坐标同步")
		return
	}
	pose.UID, pose.Name = id.uid, id.name
	selfRod, rodGuide := session.presenceRod.heldModels(r.Context(), p.db, id.uid)
	if pose.Rod != nil {
		if pose.Rod.Model != selfRod || pose.Animation == nil || pose.Animation.Parameters.Flags&1 == 0 {
			pose.Rod = nil
		} else {
			pose.Rod.Guide = rodGuide
		}
	}
	rented := p.rentalStatus(session, level, now)
	if err := pose.bindTool(r.Context(), p.db, level, rented); err != nil {
		fail(http.StatusInternalServerError, "手持工具同步暂时不可用")
		return
	}
	var fishTarget *presenceFishTarget
	rodGUID := session.presenceRod.heldGUID(selfRod)
	pose.bindTackle(r.Context(), p.db, session, rodGUID, now)
	if pose.FishingVisuals {
		pose.bindFishing(r.Context(), p.db, session, rodGUID, now)
		fishTarget = session.presenceFish.target(pose.fishVisualRod(rodGUID))
	}
	if err := ownedPresenceObjects(r.Context(), p.db, session, &pose, level, rented); err != nil {
		fail(http.StatusInternalServerError, "场景物品同步暂时不可用")
		return
	}
	samples, ok := p.publish(session, scope, pose, now)
	if !ok {
		fail(http.StatusConflict, "当前游戏会话已断开")
		return
	}
	var markerSamples []*presenceSample
	if pose.MapMarkers {
		p.mu.Lock()
		markerSamples = p.spatial.mapMarkerCandidates(session, scope, pose, now)
		p.mu.Unlock()
	}
	peers, objects, markers, err := p.visible(r.Context(), scope, samples, markerSamples, pose, now)
	if err != nil {
		fail(http.StatusInternalServerError, "角色同步暂时不可用")
		return
	}
	var markerSnapshot *[]presenceMapMarker
	if markers != nil {
		markerSnapshot = &markers
	}
	payload, err := json.Marshal(struct {
		SelfUID               int64            `json:"selfUid"`
		Peers                 []presencePeer   `json:"peers"`
		FishingAnimation      bool             `json:"fishingAnimation"`
		FishingVisuals        bool             `json:"fishingVisuals"`
		DetailedFishingLines  bool             `json:"detailedFishingLines"`
		ActiveFight           bool             `json:"activeFight,omitempty"`
		NativeAnimation       bool             `json:"nativeAnimation"`
		HeldRod               string           `json:"heldRod,omitempty"`
		RodDisplay            bool             `json:"rodDisplay"`
		ToolDisplay           bool             `json:"toolDisplay"`
		HandGearDisplay       bool             `json:"handGearDisplay"`
		GroundbaitBallDisplay bool             `json:"groundbaitBallDisplay"`
		LandingGrip           bool             `json:"landingGrip"`
		RentalGaff            bool             `json:"rentalGaff"`
		TackleDisplay         bool             `json:"tackleDisplay"`
		GearDetails           bool             `json:"gearDetails"`
		GroundRestDisplay     bool             `json:"groundRestDisplay"`
		RackHeightDisplay     bool             `json:"rackHeightDisplay"`
		PlacedReelDisplay     bool             `json:"placedReelDisplay"`
		PlacedLineDisplay     bool             `json:"placedLineDisplay"`
		BottomLeaderDisplay   bool             `json:"bottomLeaderDisplay"`
		TerminalDisplay       bool             `json:"terminalDisplay"`
		LureBranchesDisplay   bool             `json:"lureBranchesDisplay"`
		LureBranchSlots       []string         `json:"lureBranchSlots"`
		VehicleDisplay        bool             `json:"vehicleDisplay"`
		SceneObjects          bool             `json:"sceneObjects"`
		Objects               []presenceObject `json:"objects"`
		Aboard                bool             `json:"aboard,omitempty"`
		Scene                 string           `json:"scene"`

		FishTarget      *presenceFishTarget `json:"fishTarget"`
		FishingRodInput bool                `json:"fishingRodInput"`

		MapMarkers bool                 `json:"mapMarkers"`
		Markers    *[]presenceMapMarker `json:"markers,omitempty"`
	}{SelfUID: pose.UID, Peers: peers, FishingAnimation: true, FishingVisuals: true, NativeAnimation: true, HeldRod: selfRod, RodDisplay: true, ToolDisplay: true, HandGearDisplay: true, TackleDisplay: true, GearDetails: true, VehicleDisplay: true,
		ActiveFight: fishTarget != nil, FishTarget: fishTarget, FishingRodInput: true, DetailedFishingLines: true, MapMarkers: true, Markers: markerSnapshot, GroundRestDisplay: true, RackHeightDisplay: true,
		PlacedReelDisplay: true, PlacedLineDisplay: true,
		TerminalDisplay: true, LureBranchesDisplay: true, LureBranchSlots: presenceLureBranchSlots,
		BottomLeaderDisplay: true, LandingGrip: true, RentalGaff: true, GroundbaitBallDisplay: true,
		SceneObjects: true, Objects: objects, Aboard: rented, Scene: id.scene})
	if err != nil {
		fail(http.StatusInternalServerError, "角色同步暂时不可用")
		return
	}
	if p.snapshotSize != nil {
		p.snapshotSize.Observe(float64(len(payload)))
	}
	_, _ = w.Write(payload)
}
