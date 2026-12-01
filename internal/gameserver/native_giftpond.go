package gameserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"sync"
)

// 福袋池塘（Gift Pond）：福袋池塘（level_ban）的咬钩按权重替换为福袋载体鱼。
//
// 玩法语义（与「福袋池塘」桌面工具 v1.2.2 的配套服务端对齐，证据见 specs/changes/gift-pond/spec.md）：
//   - 开关：tunable giftpond_enabled（默认关），管理后台与工具的 /api/dev/giftpond/state 都写它；
//   - 地图：仅 level_ban；
//   - 载体：命中后 RolledFish.Species 使用 perch，27.f24 携带福袋模型；
//   - 袋型：dev_gift_bag_weights 权重（15 袋，默认等权）；
//   - 上限：dev_gift_daily_limit（按 UTC 日、按玩家计数，口径=到手结算成功）。
//
// 公网多人注意：开关是全局的，上限是按 uid 的；派袋判定只读共享状态（tunables 缓存 + kv 计数），
// 计数自增发生在结算事务里（见 gift_pond_daily.go），多玩家并发不会互相覆盖。

const (
	// giftPondMapKey 是福袋池塘生效的地图（客户端 level3）。
	giftPondMapKey = "level_ban"
	// 配套服务端以河鲈承载搏鱼实体，物品外观单独编码。
	giftCarrierSpecies = "perch"
	// giftBagSpeciesName 是服务端侧给载体鱼的显示名（聊天播报等不受客户端补丁覆盖的位置）。
	giftBagSpeciesName = "福袋"
	// giftBagCount 是福袋编号上限（gift_bag_1 .. gift_bag_15，静态库已定义）。
	giftBagCount = 15

	giftPondEnabledKey    = "giftpond_enabled"
	giftPondDailyLimitKey = "dev_gift_daily_limit"
	giftPondWeightsKey    = "dev_gift_bag_weights"
)

// giftPondSpawnMu/giftPondSpawnNext 是 /api/dev/giftpond/spawn 的「下一杆必出袋 N」内存覆盖，
// 仅进程内有效，用于工具与管理端调试；不走持久化，重启即失效。
var (
	giftPondSpawnMu   sync.Mutex
	giftPondSpawnNext = map[int64]int{}
)

// giftPondEnabled 读全局开关（tunables 30s 热更缓存）。
func (s *Server) giftPondEnabled() bool {
	return s.tunableF(giftPondEnabledKey, 0) == 1
}

func (s *Server) entryLevelKey(key string) string {
	if key == giftPondMapKey && !s.giftPondEnabled() {
		return spawnLevelKey
	}
	return travelLevelKey(key)
}

// giftPondEntryAllowed 福袋池塘只接受已购买且尚未到期的飞机票。
func (s *Server) giftPondEntryAllowed(ctx context.Context, uid int64) bool {
	if !s.giftPondEnabled() {
		return false
	}
	_, ok := s.activeTripRemainingSec(ctx, uid, giftPondMapKey)
	return ok
}

// giftPondDailyLimit 保留兼容字段，0 表示不限制。
func (s *Server) giftPondDailyLimit() int {
	return 0
}

// giftPondActive 判定「该玩家这一杆是否可以出福袋」：只看活动开关和地图。
// 每日计数继续用于运营统计，但不再限制可获取数量。
func (s *Server) giftPondActive(ctx context.Context, uid int64, locLevel string) bool {
	return s.giftPondEnabled() && locLevel == giftPondMapKey
}

// devGiftBagWeights 解析袋型权重。tunable 文本同时兼容两种格式：
// 工具的 `1=2,2=0,...` 与 JSON `{"1":2,...}`。非法或全零时回退 15 袋等权。
func (s *Server) devGiftBagWeights() map[int]int {
	raw := strings.TrimSpace(s.tunableS(giftPondWeightsKey, ""))
	weights := parseGiftBagWeights(raw)
	if len(weights) == 0 {
		weights = map[int]int{}
		for i := 1; i <= giftBagCount; i++ {
			weights[i] = 1
		}
	}
	return weights
}

// parseGiftBagWeights 解析 `1=2,2=0` 或 {"1":2} 两种写法；返回 nil 表示无效。
func parseGiftBagWeights(raw string) map[int]int {
	if raw == "" {
		return nil
	}
	out := map[int]int{}
	if strings.HasPrefix(raw, "{") {
		var m map[string]int
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil
		}
		for k, v := range m {
			n, err := strconv.Atoi(strings.TrimSpace(k))
			if err != nil || n < 1 || n > giftBagCount || v < 0 {
				continue
			}
			out[n] = v
		}
	} else {
		for _, part := range strings.Split(raw, ",") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				return nil
			}
			n, err1 := strconv.Atoi(strings.TrimSpace(kv[0]))
			w, err2 := strconv.Atoi(strings.TrimSpace(kv[1]))
			if err1 != nil || err2 != nil || n < 1 || n > giftBagCount || w < 0 {
				return nil
			}
			out[n] = w
		}
	}
	total := 0
	for _, w := range out {
		total += w
	}
	if total <= 0 {
		return nil
	}
	return out
}

func giftPondModel(item string) string {
	const prefix = "gift_bag_ny24_ex_"
	if strings.HasPrefix(item, prefix) {
		if n, err := strconv.Atoi(strings.TrimPrefix(item, prefix)); err == nil && n >= 3 && n <= 7 {
			return fmt.Sprintf("gift_bag_%d", n+8)
		}
	}
	return item
}

// pickGiftBagForFish 按权重抽袋，返回 gift_bag_N；权重表为空时等权。
func (s *Server) pickGiftBagForFish() int {
	weights := s.devGiftBagWeights()
	total := 0
	for _, w := range weights {
		total += w
	}
	if total <= 0 {
		return 1 + rand.Intn(giftBagCount)
	}
	roll := rand.Intn(total)
	for i := 1; i <= giftBagCount; i++ {
		roll -= weights[i]
		if roll < 0 {
			return i
		}
	}
	return giftBagCount
}

// giftPondSpawnOverride 取出并消费「下一杆必出袋」覆盖；无覆盖返回 0。
func giftPondSpawnOverride(uid int64) int {
	giftPondSpawnMu.Lock()
	defer giftPondSpawnMu.Unlock()
	n := giftPondSpawnNext[uid]
	delete(giftPondSpawnNext, uid)
	return n
}

// maybeMarkGiftBagCatch 在派鱼完成后尝试把本尾鱼标记为福袋载体。
// 命中时改写 Species/GiftBagID/Name；重量等战斗参数沿用原鱼（载体语义：袋子挂在原鱼身上）。
// 未命中（开关关、非池塘图、达每日上限）时原样返回 false，主链路行为不变。
//
// 调用点只在普通派鱼路径；GM 武装（arm_next_fish）路径不经过这里，保留指定鱼原行为。
func (s *Server) maybeMarkGiftBagCatch(ctx context.Context, uid int64, f *RolledFish) bool {
	if s == nil || f == nil || f.FishGUID == "" || s.DB == nil {
		return false
	}
	locLevel := f.LocLevel
	if locLevel == "" {
		locLevel = s.currentLevel(uid)
	}
	if locLevel != giftPondMapKey {
		return false
	}
	bagN := 0
	if n := giftPondSpawnOverride(uid); n >= 1 && n <= giftBagCount {
		// 调试覆盖：绕过每日上限，但仍需开关开启（关掉开关时调试也不该出袋）。
		if !s.giftPondEnabled() {
			return false
		}
		bagN = n
	} else if !s.giftPondActive(ctx, uid, locLevel) {
		return false
	}
	if bagN == 0 {
		bagN = s.pickGiftBagForFish()
	}
	bag := fmt.Sprintf("gift_bag_%d", bagN)
	if bagN > 10 {
		bag = fmt.Sprintf("gift_bag_ny24_ex_%d", bagN-8)
	}
	// 静态库必须有该物品定义，否则结算建树会失败；缺失时降级为普通鱼（福袋载体已跳过）。
	if def, err := s.DB.GetItemDefByItemID(ctx, bag); err != nil || def == nil {
		s.log.Warn("福袋载体已跳过：物品定义不存在", "item", bag)
		return false
	}
	f.Species = giftCarrierSpecies
	f.GiftBagID = bag
	f.ModelVariant = ""
	f.Name = giftBagSpeciesName
	f.NamedID = ""
	// 载体不是真鱼：档位、经验、银币在结算分支统一归零；这里先把档位归一，避免
	// 资格/纪录类逻辑按原鱼档位误触（结算分支不跑这些逻辑，双保险）。
	f.Grade = 1
	f.XP, f.Silver = 0, 0
	s.log.Info("【上钩】福袋载体就位", "uid", uid, "fish", shortGUID(f.FishGUID), "bag", bag)
	return true
}
