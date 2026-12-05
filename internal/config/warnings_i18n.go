package config

import (
	_ "embed"

	"rf4server/internal/i18n"
)

//go:embed locales/warnings.zh.json
var warningsChineseJSON []byte

//go:embed locales/warnings.en.json
var warningsEnglishJSON []byte

//go:embed locales/warnings.ru.json
var warningsRussianJSON []byte

var warningCatalog = i18n.MustLoad(map[string][]byte{
	"zh": warningsChineseJSON,
	"en": warningsEnglishJSON,
	"ru": warningsRussianJSON,
})
