//go:build windows && !rf4logindiag && !rf4loginenroll && !rf4loginlightweight

package main

import "embed"

const onlineOnly = false

//go:embed store_patch.js lucky_junction_wheel.js gift_pond.js bounty_fish.js fish_display_hud.js lucky_bag_*.js profile_nickname.js player_presence_*.js player_presence_*_assets.json patchpayload
var storePatchAssets embed.FS
