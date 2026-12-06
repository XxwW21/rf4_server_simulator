package limitedgear

const Header = "X-RF4-Equipment-Pack"
const Version = "pikachu-20261206"
const BraidHeader = "X-RF4-Equipment-Pack-Braid"
const BraidVersion = "pikachu-braid-300kg-20261206"
const BloodyHookHeader = "X-RF4-Equipment-Pack-Bloody-Hook"
const BloodyHookVersion = "bloody-series-200"
const BloodyHook = "clas_20550_200"
const BloodyHookGold = 300

const CatalogStore = "fishing_store_01"

const Rod = "boatr_10222_80_100_pikachu_edition"
const Reel = "conv_5713_pikachu_edition"
const Guide = "rings_10117_pikachu_edition"
const Drag = "reef_fb_cnvPika200"
const Motor = "rengine_pika150"

const Braid = "braid_40480_pikachu_edition"

func IsOffer(id string) bool {
	return id == Rod || id == Reel || id == Braid
}

func SupportsOffer(id string, equipmentPack, braidPack, bloodyHookPack bool) bool {
	switch id {
	case BloodyHook:
		return bloodyHookPack
	case Braid:
		return braidPack
	case Rod, Reel:
		return equipmentPack
	default:
		return true
	}
}
