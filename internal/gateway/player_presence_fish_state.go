package gateway

import (
	"encoding/binary"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

const (
	presenceFishMaxEntries = 64
	presenceFishMaxCalls   = 32
	presenceFishMaxBody    = 128 * 1024
)

var (
	presenceFishGUID          = regexp.MustCompile(`^[0-9a-f]{32}$`)
	presenceFishKey           = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,79}$`)
	presenceFishVariantSuffix = regexp.MustCompile(`^_(?:[fm]_?[1-5]|[2-3]|parr|smolt)$`)
)

type presenceFightFish struct {
	GUID    string
	Model   string
	Prop    string
	Species string
	Length  float64
}

type presenceFightEntry struct {
	presenceFightFish
	rod          string
	hook         string
	sequence     uint64
	weightG      uint32
	grade        uint32
	acknowledged bool
	hooked       bool
	landed       bool
	primary      bool
	stamina      uint8
	staminaAt    time.Time
}

type presenceFishCall struct {
	main, sub uint8
	rod, fish string
	sequence  uint64
}

// presenceFishState observes gameplay packets for this realtime session. Only
// a GameServer fish push can introduce a fish GUID, species, model and length.
type presenceFishState struct {
	mu       sync.Mutex
	sequence uint64
	fish     map[string]presenceFightEntry
	casts    map[string]uint64
	calls    map[uint32]presenceFishCall
}

type presenceFishTarget struct {
	ID     string `json:"id"`
	Landed bool   `json:"landed,omitempty"`
	hooked bool
}

func (e presenceFightEntry) visibleOn(rod string) bool {
	return e.GUID != "" && e.acknowledged && (e.rod == rod || rod == "" && e.landed)
}

// Prefer the landed catch, then a hooked fish, then the main fish on the selected rod.
func (e presenceFightEntry) visualPriority() int {
	switch {
	case e.landed:
		return 4
	case e.hooked && e.primary:
		return 3
	case e.hooked:
		return 2
	case e.primary:
		return 1
	default:
		return 0
	}
}

func (s *presenceFishState) target(rod string) *presenceFishTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best presenceFightEntry
	priority := -1
	for _, entry := range s.fish {
		if !entry.visibleOn(rod) {
			continue
		}
		rank := entry.visualPriority()
		if rank > priority || rank == priority && entry.sequence > best.sequence {
			best, priority = entry, rank
		}
	}
	if best.GUID == "" {
		return nil
	}
	return &presenceFishTarget{ID: best.GUID, Landed: best.landed, hooked: best.hooked}
}

func (s *presenceFishState) entryForVisual(rod, fish string) presenceFightEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.fish[fish]
	if entry.visibleOn(rod) {
		return entry
	}
	return presenceFightEntry{}
}

func (s *presenceFishState) request(payload []byte) {
	if len(payload) < 11 {
		return
	}
	main, sub := payload[9], payload[10]
	switch {
	case main == 1 && (sub == 13 || sub == 14),
		main == 14 && (sub == 2 || sub == 4 || sub == 5 || sub == 6 || sub == 8 || sub == 11 || sub == 12),
		main == 17 && (sub == 9 || sub == 10):
	default:
		return
	}
	env, ok := proto.ParseEnvelope(payload)
	if !ok || env.Marker != -1 {
		return
	}
	if main == 1 {
		s.remember(env, "", "")
		return
	}
	args := decodePresenceFishValue(env.Body)
	if !args.IsKind(proto.KindArgs) {
		return
	}
	rod := nonzeroPresenceFishGUID(args.ArgItem(0).GuidHex())
	fish := nonzeroPresenceFishGUID(args.ArgItem(1).GuidHex())
	if rod == "" {
		return
	}
	if main == 14 && sub == 8 {
		s.observeStamina(rod, args.ArgItem(1))
		return
	}
	if main != 14 || sub < 11 {
		if main == 14 && (sub == 5 || sub == 6) {
			if fish == "" {
				return
			}
		} else {
			fish = ""
		}
		s.remember(env, rod, fish)
		return
	}
	state := args.ArgItem(2)
	if fish == "" || sub == 11 && presenceFishObjectID(state) != 210 || sub == 12 && presenceFishObjectID(state) != 24 {
		return
	}
	status := state.Field(0)
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.fish[fish]
	if entry.rod != rod || entry.landed {
		return
	}
	// 14/11 is the client's strike report; a server veto follows with 14/15.
	// 14/12 state 6 means the client accepted the entity. Rejection and leave
	// remove this visual candidate until the server pushes it again.
	if sub == 11 || status.U32() == 6 {
		entry.acknowledged = true
		entry.hooked = entry.hooked || sub == 11
		s.fish[fish] = entry
	} else {
		delete(s.fish, fish)
	}
}

func (s *presenceFishState) remember(env *proto.Envelope, rod, fish string) {
	if env.Expect != nil && *env.Expect != 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, waiting := s.calls[env.CallID]; waiting {
		return
	}
	if len(s.calls) >= presenceFishMaxCalls {
		var oldestID uint32
		oldest := s.sequence
		for id, call := range s.calls {
			if call.sequence <= oldest {
				oldestID, oldest = id, call.sequence
			}
		}
		delete(s.calls, oldestID)
	}
	if s.calls == nil {
		s.calls = make(map[uint32]presenceFishCall)
	}
	s.sequence++
	s.calls[env.CallID] = presenceFishCall{main: env.Main, sub: env.Sub, rod: rod, fish: fish, sequence: s.sequence}
}

func (s *presenceFishState) response(payload []byte) {
	env, ok := proto.ParseEnvelope(payload)
	if !ok {
		return
	}
	if env.Marker == -1 && env.Main == 14 && (env.Sub == 14 || env.Sub == 15) {
		s.push(env)
		return
	}
	if env.Marker == -1 && env.Main == 4 && env.Sub == 22 {
		s.confirmMountedFish(env.Body)
		return
	}
	if env.Marker != -2 && env.Marker != -3 {
		return
	}
	s.mu.Lock()
	call, waiting := s.calls[env.CallID]
	delete(s.calls, env.CallID)
	s.mu.Unlock()
	if !waiting || env.Marker != -2 {
		return
	}
	s.finish(call, env.Body)
}

func (s *presenceFishState) push(env *proto.Envelope) {
	args := decodePresenceFishValue(env.Body)
	if !args.IsKind(proto.KindArgs) || args.ArgCodeStr() != "524" || args.ArgCount() != 2 {
		return
	}
	rod := nonzeroPresenceFishGUID(args.ArgItem(0).GuidHex())
	value := args.ArgItem(1)
	if env.Sub == 15 {
		fish := value.GuidHex()
		s.mu.Lock()
		if entry, exists := s.fish[fish]; exists && (rod == "" || entry.rod == rod) {
			delete(s.fish, fish)
		}
		s.mu.Unlock()
		return
	}
	if rod == "" || presenceFishObjectID(value) != 27 || value.FieldCount() <= 22 {
		return
	}
	guid, species, grade := value.Field(0), value.Field(1), value.Field(2)
	length, weight, variant, hook := value.Field(3), value.Field(4), value.Field(22), value.Field(23)
	entry := presenceFightEntry{rod: rod, presenceFightFish: presenceFightFish{
		GUID: nonzeroPresenceFishGUID(guid.GuidHex()), Species: species.StrOr(), Length: float64(math.Float32frombits(length.U32())),
	}, hook: nonzeroPresenceFishGUID(hook.GuidHex()), weightG: weight.U32(), grade: grade.U32()}
	if entry.GUID == "" || !presenceFishKey.MatchString(entry.Species) ||
		math.IsNaN(entry.Length) || math.IsInf(entry.Length, 0) || entry.Length <= 0 {
		return
	}
	if prop := value.Field(24).Val; presenceFishObjectID(prop) == 1131 {
		key := prop.Field(0)
		if store.IsGiftBagProp(key.StrOr()) {
			entry.Prop = key.StrOr()
		}
	}
	// Field 22 can also contain a named fish's display name. Only publish the
	// species key and established variant suffixes. The client resolves the
	// resulting key against its FishFamily assets before use.
	family := strings.ReplaceAll(entry.Species, ".", "_")
	model := variant.StrOr()
	suffix, sameFamily := strings.CutPrefix(model, family)
	if sameFamily && (suffix == "" || presenceFishVariantSuffix.MatchString(suffix)) {
		entry.Model = model
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.fish[entry.GUID]
	if previous.rod == rod && previous.landed {
		return
	}
	entry.primary = true
	for _, candidate := range s.fish {
		if candidate.rod == rod && candidate.GUID != entry.GUID {
			entry.primary = false
			break
		}
	}
	if previous.rod == rod {
		entry.primary, entry.stamina, entry.staminaAt = previous.primary, previous.stamina, previous.staminaAt
	}
	if len(s.fish) >= presenceFishMaxEntries && previous.GUID == "" {
		var oldest presenceFightEntry
		for _, candidate := range s.fish {
			if oldest.GUID == "" || candidate.sequence < oldest.sequence {
				oldest = candidate
			}
		}
		delete(s.fish, oldest.GUID)
	}
	if s.fish == nil {
		s.fish = make(map[string]presenceFightEntry)
	}
	s.sequence++
	entry.sequence = s.sequence
	entry.acknowledged = previous.rod == rod && previous.acknowledged
	entry.hooked = previous.rod == rod && previous.hooked
	s.fish[entry.GUID] = entry
}

func (s *presenceFishState) observeStamina(rod string, load *proto.Value) {
	if presenceFishObjectID(load) != 21 {
		return
	}
	// 14/8 args[1].f4 is the ratio confirmed at byte 45 in the captured body.
	// The report is for the rod's main fish and carries no individual fish GUID.
	field := load.Field(4)
	stamina := float64(proto.F32FromBits(field.U32()))
	if field.Num == nil || math.IsNaN(stamina) || stamina < 0 || stamina > 1.0001 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for guid, entry := range s.fish {
		if entry.rod == rod && entry.primary && entry.hooked && !entry.landed && entry.Prop == "" {
			entry.stamina = uint8(math.Round(min(stamina, 1) * 100))
			entry.staminaAt = time.Now()
			s.fish[guid] = entry
			return
		}
	}
}

// 14/12 state 6 acknowledges a bite. For sea rigs the hook can be confirmed
// by a 14/9 pull, whose server reply is a mounted item in 4/22.
func (s *presenceFishState) confirmMountedFish(body []byte) {
	s.mu.Lock()
	var candidates []presenceFightEntry
	for _, entry := range s.fish {
		if entry.hook != "" && !entry.hooked {
			candidates = append(candidates, entry)
		}
	}
	s.mu.Unlock()
	if len(candidates) == 0 {
		return
	}
	tree := decodePresenceFishValue(body)
	if tree.ArgCodeStr() != "61" {
		return
	}
	mounted := make(map[string]bool)
	collectMountedFishHooks(tree, mounted)
	if len(mounted) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, candidate := range candidates {
		entry := s.fish[candidate.GUID]
		if mounted[candidate.hook] && entry.sequence == candidate.sequence {
			entry.hooked = true
			s.fish[entry.GUID] = entry
		}
	}
}

func collectMountedFishHooks(v *proto.Value, mounted map[string]bool) {
	switch presenceFishObjectID(v) {
	case 131, 141:
		guidIndex, flagsIndex := 1, 9
		if v.TypeID == 141 {
			guidIndex, flagsIndex = 2, 10
		}
		guid, flags := v.Field(guidIndex), v.Field(flagsIndex)
		if flags.U32()&1024 != 0 {
			mounted[guid.GuidHex()] = true
		}
	}
	for _, field := range v.Fields {
		if field.Val != nil {
			collectMountedFishHooks(field.Val, mounted)
		}
	}
	for _, item := range v.Items {
		if item != nil {
			collectMountedFishHooks(item, mounted)
		}
	}
}

func (s *presenceFishState) finish(call presenceFishCall, body []byte) {
	typeID := presenceFishWireObjectID(body)
	if call.main == 1 {
		if call.sub == 13 && typeID == 206 || call.sub == 14 && typeID == proto.TypeSentinelValList &&
			presenceFishWireObjectID(body[5:]) == 205 {
			s.mu.Lock()
			clear(s.fish)
			clear(s.casts)
			s.mu.Unlock()
		}
		return
	}
	var landed string
	var bagPreview bool
	switch {
	case call.main == 14 && call.sub == 4 && typeID == 801:
		v := decodePresenceFishValue(body)
		if v == nil {
			return
		}
		result := v.Field(0)
		card := result.Tree().ArgItem(0)
		switch presenceFishObjectID(card) {
		case 813:
			fish := card.Field(9)
			if catch := fish.Tree(); presenceFishObjectID(catch) == 25 {
				guid := catch.Field(16)
				landed = guid.GuidHex()
			}
		case 812:
			// The bag stays visible until 14/5 confirms the preview item.
			preview := card.Field(0)
			item := preview.Tree()
			if presenceFishObjectID(item) != 13011 {
				return
			}
			guid := item.Field(0)
			landed = nonzeroPresenceFishGUID(guid.GuidHex())
			if landed == "" {
				return
			}
			bagPreview = true
		}
	case call.main == 14 && (call.sub == 2 || call.sub == 5) && typeID == 800,
		call.main == 14 && call.sub == 6 && typeID == 807:
	case call.main == 17 && call.sub == 9 && typeID == 11028:
		v := decodePresenceFishValue(body)
		lineBroken, removed := v.Field(0), v.Field(4)
		// The reel can break without ending the fight. Require a confirmed
		// line break or removed components.
		if lineBroken.U32() == 0 && removed.Tree().ArgCount() == 0 {
			return
		}
	case call.main == 17 && call.sub == 10 && typeID == 800:
		v := decodePresenceFishValue(body)
		added := v.Field(0)
		// A failed cut returns a full snapshot with args in f0.
		if !added.Tree().IsKind(proto.KindNull) {
			return
		}
	default:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A replayed catch reply can identify an earlier cast. It cannot settle
	// the fish on a later cast of the same rod.
	if landed != "" {
		entry := s.fish[landed]
		if entry.rod != call.rod || entry.sequence > call.sequence || bagPreview && entry.Prop == "" {
			return
		}
	}
	if s.casts[call.rod] <= call.sequence {
		if call.main == 14 && call.sub == 2 {
			if s.casts == nil {
				s.casts = make(map[string]uint64)
			}
			if len(s.casts) < presenceFishMaxEntries || s.casts[call.rod] != 0 {
				s.casts[call.rod] = call.sequence
			}
		} else {
			delete(s.casts, call.rod)
		}
	}
	for guid, entry := range s.fish {
		if entry.rod != call.rod || entry.sequence > call.sequence || call.fish != "" && guid != call.fish ||
			call.main == 17 && entry.landed {
			continue
		}
		if guid == landed {
			entry.acknowledged, entry.hooked, entry.landed = true, true, true
			s.fish[guid] = entry
		} else {
			delete(s.fish, guid)
		}
	}
}

func decodePresenceFishValue(body []byte) *proto.Value {
	if len(body) == 0 || len(body) > presenceFishMaxBody {
		return nil
	}
	value, n, err := proto.DecodeValue(body, 0, wiregen.Table())
	if err != nil || n != len(body) {
		return nil
	}
	return value
}

func nonzeroPresenceFishGUID(guid string) string {
	if guid == "00000000000000000000000000000000" || !presenceFishGUID.MatchString(guid) {
		return ""
	}
	return guid
}

func presenceFishObjectID(value *proto.Value) uint32 {
	if value.IsKind(proto.KindObj) {
		return value.TypeID
	}
	return 0
}

func presenceFishWireObjectID(body []byte) uint32 {
	if len(body) < 5 || body[0] != 0x01 {
		return 0
	}
	return binary.LittleEndian.Uint32(body[1:5])
}
