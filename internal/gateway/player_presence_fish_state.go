package gateway

import (
	"encoding/binary"
	"math"
	"regexp"
	"strings"
	"sync"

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
	sequence     uint64
	acknowledged bool
	landed       bool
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
	calls    map[uint32]presenceFishCall
}

func (s *presenceFishState) active(rodGUID string) bool {
	if rodGUID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.fish {
		if entry.rod == rodGUID && entry.acknowledged {
			return true
		}
	}
	return false
}

func (s *presenceFishState) lookup(rodGUID, fishGUID string) presenceFightFish {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.fish[fishGUID]
	if rodGUID != "" && entry.rod == rodGUID && entry.acknowledged {
		return entry.presenceFightFish
	}
	return presenceFightFish{}
}

func (s *presenceFishState) request(payload []byte) {
	if len(payload) < 11 {
		return
	}
	main, sub := payload[9], payload[10]
	switch {
	case main == 1 && (sub == 13 || sub == 14),
		main == 14 && (sub == 2 || sub == 4 || sub == 5 || sub == 6 || sub == 11 || sub == 12),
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
	guid, species, length, variant := value.Field(0), value.Field(1), value.Field(3), value.Field(22)
	entry := presenceFightEntry{rod: rod, presenceFightFish: presenceFightFish{
		GUID: nonzeroPresenceFishGUID(guid.GuidHex()), Species: species.StrOr(), Length: float64(math.Float32frombits(length.U32())),
	}}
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
	s.fish[entry.GUID] = entry
}

func (s *presenceFishState) finish(call presenceFishCall, body []byte) {
	typeID := presenceFishWireObjectID(body)
	if call.main == 1 {
		if call.sub == 13 && typeID == 206 || call.sub == 14 && typeID == proto.TypeSentinelValList &&
			presenceFishWireObjectID(body[5:]) == 205 {
			s.mu.Lock()
			clear(s.fish)
			s.mu.Unlock()
		}
		return
	}
	var landed string
	switch {
	case call.main == 14 && call.sub == 4 && typeID == 801:
		v := decodePresenceFishValue(body)
		if v == nil {
			return
		}
		result := v.Field(0)
		if stats := result.Tree().ArgItem(0); presenceFishObjectID(stats) == 813 {
			catchField := stats.Field(9)
			if catch := catchField.Tree(); presenceFishObjectID(catch) == 25 {
				guid := catch.Field(16)
				landed = guid.GuidHex()
			}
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
		if entry.rod != call.rod || entry.sequence > call.sequence {
			return
		}
	}
	for guid, entry := range s.fish {
		if entry.rod != call.rod || entry.sequence > call.sequence || call.fish != "" && guid != call.fish ||
			call.main == 17 && entry.landed {
			continue
		}
		if guid == landed {
			entry.acknowledged, entry.landed = true, true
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
