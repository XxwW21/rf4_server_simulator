package admin

// Store validation codes are independent of their original display text.
var storeValidationKeys = map[string]string{
	"membership_profile_missing": "admin.api.membership_profile_missing",
	"shop_store_required":        "admin.api.shop_store_required",
	"shop_ids_required":          "admin.api.shop_ids_required",
	"shop_nonnegative":           "admin.api.shop_nonnegative",
	"shop_item_missing":          "admin.api.shop_item_missing",
	"zone_sea_limit":             "admin.api.zone_sea_limit",
	"zone_sea_positive":          "admin.api.zone_sea_positive",
	"zone_rectangle_order":       "admin.api.zone_rectangle_order",
	"zone_cells_empty":           "admin.api.zone_cells_empty",
	"zone_cells_limit":           "admin.api.zone_cells_limit",
	"zone_radius":                "admin.api.zone_radius",
	"zone_kind":                  "admin.api.zone_kind",
	"zone_mode":                  "admin.api.zone_mode",
	"zone_boost":                 "admin.api.zone_boost",
	"zone_keep":                  "admin.api.zone_keep",
	"zone_loc":                   "admin.ecology.server_045",
	"zone_id":                    "admin.api.zone_id_invalid",
}
