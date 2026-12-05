package gameserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"rf4server/internal/store"
)

const (
	FishingLuckyBagsTunable = "fishing_lucky_bags"
	fishingBagCategory      = 73
	probabilityBP           = 10000
	maxFishingBagTypes      = 45
	maxFishingBagRewards    = 100
	maxFishingBagQuantity   = 10000
)

type fishingLuckyBag struct {
	ItemID  string             `json:"item_id"`
	DropBP  int                `json:"drop_bp"`
	Rewards []fishingBagReward `json:"rewards"`
}

type fishingBagReward struct {
	ItemID   string `json:"item_id"`
	Quantity int64  `json:"quantity"`
	ChanceBP int    `json:"chance_bp"`
}

func fishingBagProp(def *store.ItemDef) string {
	if def == nil || def.Category != fishingBagCategory {
		return ""
	}
	if store.IsGiftBagProp(def.ItemID) {
		return def.ItemID
	}
	key, _ := defAttrs(def)["icjbboidfga"].(string)
	if store.IsGiftBagProp(key) {
		return key
	}
	return ""
}

func decodeFishingLuckyBags(raw string) ([]fishingLuckyBag, error) {
	var bags []fishingLuckyBag
	if err := json.Unmarshal([]byte(raw), &bags); err != nil || bags == nil || len(bags) > maxFishingBagTypes {
		return nil, fmt.Errorf("福袋配置应为数组，最多 %d 种福袋", maxFishingBagTypes)
	}
	return bags, nil
}

// NormalizeFishingLuckyBags validates the complete configuration before an admin replaces it.
func NormalizeFishingLuckyBags(ctx context.Context, db *store.DB, raw string) (string, error) {
	bags, err := decodeFishingLuckyBags(raw)
	if err != nil {
		return "", err
	}
	seen := make(map[string]bool, len(bags))
	rewardDefs := make(map[string]*store.ItemDef)
	totalDrop := 0
	for i := range bags {
		bag := &bags[i]
		bag.ItemID = strings.TrimSpace(bag.ItemID)
		def, _ := db.GetItemDefByItemID(ctx, bag.ItemID)
		if fishingBagProp(def) == "" || seen[bag.ItemID] {
			return "", fmt.Errorf("福袋物品不存在、没有原生模型或重复配置（第 %d 种）", i+1)
		}
		seen[bag.ItemID] = true
		if bag.DropBP < 0 || bag.DropBP > probabilityBP {
			return "", fmt.Errorf("%s 掉率必须在 0%% 到 100%% 之间", bag.ItemID)
		}
		totalDrop += bag.DropBP
		if totalDrop > probabilityBP {
			return "", fmt.Errorf("福袋掉率合计不能超过 100%%")
		}
		if len(bag.Rewards) > maxFishingBagRewards || (bag.DropBP > 0 && len(bag.Rewards) == 0) {
			return "", fmt.Errorf("%s 启用掉落时必须配置奖励，最多 %d 行", bag.ItemID, maxFishingBagRewards)
		}
		totalRewards := 0
		for j := range bag.Rewards {
			reward := &bag.Rewards[j]
			reward.ItemID = strings.TrimSpace(reward.ItemID)
			if reward.ChanceBP < 1 || reward.ChanceBP > probabilityBP {
				return "", fmt.Errorf("%s 第 %d 行奖励概率必须在 0.01%% 到 100%% 之间", bag.ItemID, j+1)
			}
			totalRewards += reward.ChanceBP
			def := rewardDefs[reward.ItemID]
			if def == nil {
				def, _ = db.GetItemDefByItemID(ctx, reward.ItemID)
				rewardDefs[reward.ItemID] = def
			}
			if err := validateFishingBagReward(def, *reward); err != nil {
				return "", fmt.Errorf("%s 第 %d 行奖励：%w", bag.ItemID, j+1, err)
			}
		}
		if len(bag.Rewards) > 0 && totalRewards != probabilityBP {
			return "", fmt.Errorf("%s 的奖励概率合计必须等于 100%%", bag.ItemID)
		}
	}
	encoded, err := json.Marshal(bags)
	return string(encoded), err
}

func validateFishingBagReward(def *store.ItemDef, reward fishingBagReward) error {
	if def == nil || def.Category == fishingBagCategory {
		return fmt.Errorf("请选择有效的非福袋奖励物品")
	}
	class, ok := resolveWireClass(def)
	if !ok {
		return fmt.Errorf("物品 %s 不支持发放", def.ItemID)
	}
	limit := int64(maxBundlePreparedItems)
	if countableCategories[def.Category] {
		if itemQtyFieldIdx(class.Class) < 0 {
			return fmt.Errorf("物品 %s 缺少数量字段", def.ItemID)
		}
		limit = min(bundleQuantityLimit(class.Class), maxFishingBagQuantity)
	}
	if reward.Quantity < 1 || reward.Quantity > limit {
		return fmt.Errorf("物品 %s 数量必须为 1 到 %d", def.ItemID, limit)
	}
	return nil
}

func pickFishingLuckyBag(bags []fishingLuckyBag, roll int) *fishingLuckyBag {
	for i := range bags {
		roll -= bags[i].DropBP
		if roll < 0 {
			return &bags[i]
		}
	}
	return nil
}

func pickFishingBagReward(rewards []fishingBagReward, roll int) *fishingBagReward {
	for i := range rewards {
		roll -= rewards[i].ChanceBP
		if roll < 0 {
			return &rewards[i]
		}
	}
	return nil
}
