package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStaticSpecialtyShopShelvesReferenceKnownItems(t *testing.T) {
	db, err := OpenWithStatic(filepath.Join(t.TempDir(), "specialty-shops.db"),
		filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}

	stores := []string{
		"level_004_kvas", "kala_store_003", "milkstore_viiveri", "sawmill_02",
		"foodstore_garage", "bakery_013", "vakula_013", "mill_013", "paseka_sura",
		"arbuz_store_009", "tungus_015", "craft_baits_012", "varyag_012",
	}
	rows, err := db.SQL.QueryContext(context.Background(), `
		SELECT s.store_id, s.item_id
		FROM static.shop_item s
		LEFT JOIN static.item_def d ON d.item_id = s.item_id
		LEFT JOIN static.item_catalog c ON c.item_id = s.item_id
		WHERE s.store_id IN (
			'level_004_kvas','kala_store_003','milkstore_viiveri','sawmill_02',
			'foodstore_garage','bakery_013','vakula_013','mill_013','paseka_sura',
			'arbuz_store_009','tungus_015','craft_baits_012','varyag_012'
		)
		AND (d.item_id IS NULL OR c.item_id IS NULL)
		ORDER BY s.store_id, s.item_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var missing []string
	for rows.Next() {
		var storeID, itemID string
		if err := rows.Scan(&storeID, &itemID); err != nil {
			t.Fatal(err)
		}
		missing = append(missing, storeID+"/"+itemID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("特色商店存在无 item_def/item_catalog 的货架商品: %v", missing)
	}

	var craftRows int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM static.shop_item WHERE store_id='craft_baits_012'`).Scan(&craftRows); err != nil {
		t.Fatal(err)
	}
	if craftRows != 8255 {
		t.Fatalf("craft_baits_012 基础货架=%d，期望 8255（%d 个目标商店）", craftRows, len(stores))
	}
}

func TestStaticRF4DBSupplementedPricesEffectiveInFishingShop(t *testing.T) {
	db, err := OpenWithStatic(filepath.Join(t.TempDir(), "rf4db-prices.db"),
		filepath.Join("..", "..", "server_data", "static.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}

	res, err := db.effectiveShopShelf(context.Background(), "fishing_store_01")
	if err != nil {
		t.Fatalf("effectiveShopShelf(fishing_store_01): %v", err)
	}
	byID := make(map[string]*ShopPrice, len(res.Effective))
	for _, row := range res.Effective {
		if row != nil {
			byID[row.ItemID] = row
		}
	}

	want := []struct {
		id     string
		silver int64
		gold   int64
	}{
		// 原先仅在 item_price 有金币价、缺银币价的代表项
		{id: "picker_10095_PF98H", silver: 502367, gold: 3897},
		{id: "spin_6091", silver: 1189960, gold: 7794},
		{id: "spin_5417", silver: 349980, gold: 2845},
		{id: "ba_sl_b", silver: 19890, gold: 149},
		// 原先双表全缺、运行时落回估价的代表项
		{id: "spin_10121_SF78MH", silver: 93980, gold: 848},
		{id: "bcr_5117", silver: 169068, gold: 1470},
		{id: "orig_20008_18", silver: 80, gold: 0},
		// 原先仅有批量箱、缺单份价的代表项
		{id: "mix_rapsseed", silver: 385, gold: 2},
		{id: "crn_op_bcy", silver: 635, gold: 0},
		// 防护：不得把 rf4db 误贴的 50 份整箱价（522.50）覆盖到单份草蜢（11.00）
		{id: "grasshopper", silver: 1100, gold: 0},
	}

	for _, tc := range want {
		got, ok := byID[tc.id]
		if !ok {
			t.Errorf("fishing_store_01 生效货架缺少 %s", tc.id)
			continue
		}
		if got.Silver != tc.silver || got.Gold != tc.gold {
			t.Errorf("%s 生效价=(silver=%d, gold=%d)，期望 (silver=%d, gold=%d)",
				tc.id, got.Silver, got.Gold, tc.silver, tc.gold)
		}
	}
}
