package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 福袋开启：背包里的 gift_bag_N（cat 73）通过 4/8「使用」打开。
// 流程与礼盒（useGiftBox）同款：拦截 4/8 → 校验在背包 → 事务内删袋发奖 → 800 快照响应。
//
// 奖励池可配：tunables.gift_bag_rewards（热更，30s 内生效），支持两种 JSON 形状：
//
//	[{"silver":5000,"weight":70},{"item":"coupon_x","qty":1,"weight":10}]   // 全局统一池
//	{"default":[...], "gift_bag_7":[...]}                                   // 按袋覆盖
//
// 缺省池：银币 = 袋号 × 5000 分（gift_bag_1 = 50 银币 … gift_bag_15 = 750 银币）。
// 奖励为空、权重溢出或配置损坏时整单失败，不删袋、不发奖。

const giftBagRewardsKey = "gift_bag_rewards"

// giftBagCategory 是福袋物品类别码（静态库 item_def.category=73，官方新年福袋同族）。
const giftBagCategory = 73

// openGiftBag 抽取一袋的奖励：先取奖励池（可按袋覆盖），再按权重抽取。
func (s *Server) openGiftBag(bag string) (*giftBagReward, error) {
	pool, err := s.giftBagRewardPool(bag)
	if err != nil {
		return nil, err
	}
	return rollGiftBagRewards(pool)
}

// giftBagReward 是单条奖励定义：silver/gold 单位均为百分之一枚，item 为物品 id。
type giftBagReward struct {
	Silver int64  `json:"silver,omitempty"`
	Gold   int64  `json:"gold,omitempty"`
	Item   string `json:"item,omitempty"`
	Qty    int64  `json:"qty,omitempty"`
	Weight int    `json:"weight"`
}

// giftBagRewardPool 读当前生效的奖励池：优先按袋号覆盖，其次 default，最后内置银币兜底。
func (s *Server) giftBagRewardPool(bag string) ([]giftBagReward, error) {
	raw := strings.TrimSpace(s.tunableS(giftBagRewardsKey, ""))
	if raw == "" {
		return defaultGiftBagPool(bag), nil
	}
	pools, err := parseGiftRewardPools(raw)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{bag, giftPondModel(bag), "default"} {
		if pool, ok := pools[key]; ok {
			return pool, nil
		}
	}
	return defaultGiftBagPool(bag), nil
}

func parseGiftRewardPools(raw string) (map[string][]giftBagReward, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !json.Valid([]byte(raw)) {
		return nil, fmt.Errorf("福袋奖励 JSON 格式有误")
	}
	if strings.HasPrefix(raw, "[") {
		raw = `{"default":` + raw + "}"
	}
	var pools map[string][]giftBagReward
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pools); err != nil || len(pools) == 0 {
		return nil, fmt.Errorf("请填写奖励数组或按袋分组的奖励池，恢复默认请清空配置")
	}
	for key, pool := range pools {
		var total int
		for i, r := range pool {
			if r.Weight < 0 || r.Weight > (1<<62)-total || r.Silver < 0 || r.Gold < 0 || r.Qty < 0 ||
				(r.Item == "" && r.Qty != 0) || (r.Item == "" && r.Silver == 0 && r.Gold == 0) {
				return nil, fmt.Errorf("%s 第 %d 项的奖励、数量或权重无效", key, i+1)
			}
			total += r.Weight
		}
		if total == 0 {
			return nil, fmt.Errorf("%s 至少需要一项正权重奖励", key)
		}
	}
	return pools, nil
}

// ValidateGiftBagRewards checks the same configuration the game reads before Admin saves it.
func ValidateGiftBagRewards(ctx context.Context, db *store.DB, raw string) error {
	pools, err := parseGiftRewardPools(raw)
	if err != nil {
		return err
	}
	for key, pool := range pools {
		if key != "default" {
			style := false
			for i := 1; i <= giftBagCount; i++ {
				if key == fmt.Sprintf("gift_bag_%d", i) {
					style = true
					break
				}
			}
			if !style {
				def, err := db.GetItemDefByItemID(ctx, key)
				if err != nil || def.Category != giftBagCategory || !strings.HasPrefix(key, "gift_bag_") {
					return fmt.Errorf("未知福袋 %s", key)
				}
			}
		}
		for i, reward := range pool {
			if reward.Item == "" {
				continue
			}
			def, err := db.GetItemDefByItemID(ctx, reward.Item)
			if err != nil {
				return fmt.Errorf("%s 第 %d 项找不到物品 %s", key, i+1, reward.Item)
			}
			if reward.Qty > 1 {
				cls, ok := resolveWireClass(def)
				if !countableCategories[def.Category] || !ok || itemQtyFieldIdx(cls.Class) < 0 {
					return fmt.Errorf("%s 无法堆叠，请将数量设为 1", reward.Item)
				}
			}
		}
	}
	return nil
}

// defaultGiftBagPool 内置兜底：银币 = 袋号 × 5000 分。
func defaultGiftBagPool(bag string) []giftBagReward {
	n := 1
	fmt.Sscanf(strings.TrimPrefix(giftPondModel(bag), "gift_bag_"), "%d", &n)
	return []giftBagReward{{Silver: int64(n) * 5000, Weight: 1}}
}

// rollGiftBagRewards 按权重抽一条奖励；总权重溢出 int 或池为空时报错。
func rollGiftBagRewards(pool []giftBagReward) (*giftBagReward, error) {
	total := 0
	for _, r := range pool {
		if r.Weight < 0 {
			return nil, fmt.Errorf("福袋奖励权重溢出: 负权重")
		}
		if total > (1<<62)-r.Weight {
			return nil, fmt.Errorf("福袋奖励权重溢出")
		}
		total += r.Weight
	}
	if total <= 0 {
		return nil, fmt.Errorf("福袋没有有效奖励")
	}
	roll := rand.Intn(total)
	for i := range pool {
		roll -= pool[i].Weight
		if roll < 0 {
			r := pool[i]
			if r.Silver <= 0 && r.Gold <= 0 && r.Item == "" {
				return nil, fmt.Errorf("福袋没有有效奖励")
			}
			return &r, nil
		}
	}
	return nil, fmt.Errorf("福袋没有有效奖励")
}

// useGiftBag 拦截指向福袋的 4/8；目标不是福袋时返回 handled=false，落回礼盒/通用分支。
func (s *Server) useGiftBag(ctx *Ctx) ([]byte, bool) {
	if !s.requireDB(ctx) {
		return nil, false
	}
	if ctx.Tree == nil || ctx.Tree.Kind != proto.KindArgs || len(ctx.Tree.Items) != 2 {
		return nil, false
	}
	storage, hasStorage := ctx.ArgInt(0)
	arg := ctx.Tree.ArgItem(1)
	if arg == nil || arg.Kind != proto.KindGuid || !validRigGUID(arg.Hex) {
		return nil, false
	}
	guid := strings.ToLower(arg.Hex)
	cctx, uid := ctx.Sess.pushCtx(), ctx.Sess.Userid
	row, err := s.DB.GetItemByGUID(cctx, guid)
	if err != nil || row == nil || row.UID != uid {
		return nil, false
	}
	def, err := s.DB.GetItemDefByItemID(cctx, row.ItemID)
	if err != nil || def == nil || def.Category != giftBagCategory || !strings.HasPrefix(row.ItemID, "gift_bag_") {
		return nil, false
	}
	fail := func(message string) ([]byte, bool) {
		ctx.ReplyFailure("System.InvalidOperationException", message)
		return nil, true
	}
	if ctx.Sess.Closed() {
		return fail("会话已关闭，请重新连接")
	}
	if !hasStorage || storage != 0 || row.Container != "backpack" || row.RigGUID != "" {
		return fail("福袋不在背包中")
	}
	reward, err := s.openGiftBag(row.ItemID)
	if err != nil {
		ctx.Log.Warn("福袋奖励抽取失败", "item", row.ItemID, "err", err)
		return fail("福袋打开未完成，请重试")
	}
	// 物品奖励在事务外构建（store 单物理连接约束，与开盒同一手法）。
	var prepared *store.Item
	if reward.Item != "" {
		qty := reward.Qty
		if qty < 1 {
			qty = 1
		}
		prepared, err = s.prepareNewItem(cctx, uid, reward.Item, "backpack", qty, "")
		if err != nil {
			ctx.Log.Warn("福袋奖励物品构建失败", "item", reward.Item, "err", err)
			return fail("福袋奖励暂不可发放，请重试")
		}
	}
	tx, err := beginEconomyTx(cctx, s.DB)
	if err != nil {
		ctx.Log.Warn("福袋开启事务失败", "err", err)
		return fail("福袋打开未完成，请重试")
	}
	defer func() { _ = tx.Rollback() }()
	fresh, err := getOwnedItemTx(cctx, tx, uid, guid)
	if errors.Is(err, sql.ErrNoRows) {
		return fail("福袋不在背包中")
	}
	if err != nil {
		ctx.Log.Warn("福袋读取失败", "guid", guid, "err", err)
		return fail("福袋打开未完成，请重试")
	}
	if fresh.Container != "backpack" || fresh.RigGUID != "" {
		return fail("福袋不在背包中")
	}
	removed, err := removeItemsTx(cctx, tx, uid, []string{guid})
	if err != nil || removed != 1 {
		ctx.Log.Warn("福袋删除失败", "guid", guid, "removed", removed, "err", err)
		return fail("福袋打开未完成，请重试")
	}
	var granted *store.Item
	if prepared != nil {
		granted, _, err = grantPreparedItemTx(cctx, tx, prepared, true)
		if err != nil {
			ctx.Log.Warn("福袋奖励入库失败", "item", prepared.ItemID, "err", err)
			return fail("福袋奖励暂不可发放，请重试")
		}
	}
	if reward.Silver != 0 || reward.Gold != 0 {
		if err := applyWalletTx(cctx, tx, uid, reward.Silver, reward.Gold, "gift_bag", "", "", "福袋开出"); err != nil {
			ctx.Log.Warn("福袋货币入账失败", "err", err)
			return fail("福袋打开未完成，请重试")
		}
	}
	if err := tx.Commit(); err != nil {
		ctx.Log.Warn("福袋事务提交失败", "item", row.ItemID, "err", err)
		return fail("福袋打开未完成，请重试")
	}
	// 响应与播报：800 快照（新增树 + 移除袋），系统频道报开出内容。
	added := proto.Args(proto.S("61"))
	if granted != nil {
		if tree, terr := s.ItemToTree(cctx, granted); terr == nil {
			added.Items = append(added.Items, tree)
		}
	}
	ctx.Sess.pushSystemChat(giftBagOpenChat(s, cctx, row.ItemID, reward, granted))
	body, err := proto.EncodeValue(buildRigSnapshot800(added.Items, nil, []string{guid}), ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	return body, true
}

// giftBagOpenChat 组开出播报：「福袋，开出：银币 50」/「gift_bag_7，开出：鲤鱼旗 ×1」。
func giftBagOpenChat(s *Server, ctx context.Context, bag string, r *giftBagReward, granted *store.Item) string {
	var parts []string
	if r.Silver != 0 {
		parts = append(parts, "银币 "+centsToUnits(r.Silver))
	}
	if r.Gold != 0 {
		parts = append(parts, "金币 "+centsToUnits(r.Gold))
	}
	if granted != nil {
		name := s.lootItemName(ctx, granted.ItemID)
		if name == "" {
			name = granted.ItemID
		}
		parts = append(parts, fmt.Sprintf("%s ×%d", name, max64(1, r.Qty)))
	}
	return fmt.Sprintf("%s，开出：%s", bag, strings.Join(parts, "、"))
}
