package config

import (
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func TestWeakWarningsTranslations(t *testing.T) {
	cases := []struct {
		name string
		cfg  Admin
		want []string
	}{
		{"empty", Admin{Username: "admin", JWTSecret: "secret"}, []string{"admin.password", "RF4_ADMIN_PASSWORD"}},
		{"default", Admin{Username: "admin", Password: DefaultAdminPassword, JWTSecret: "secret"}, []string{"admin123", "admin.password"}},
		{"fallback", Admin{Password: "custom", JWTSecret: "secret"}, []string{"admin", "admin123", "admin.username", "admin.password"}},
		{"jwt", Admin{Username: "admin", Password: "custom", JWTSecret: DefaultAdminJWTSecret}, []string{"admin.jwt_secret", "RF4_ADMIN_JWT_SECRET"}},
	}
	for _, lang := range []string{"en", "ru"} {
		for _, tc := range cases {
			t.Run(lang+"/"+tc.name, func(t *testing.T) {
				warnings := tc.cfg.WeakWarningsForLanguage(lang)
				if len(warnings) != 1 {
					t.Fatalf("warnings = %v", warnings)
				}
				text := warnings[0]
				for _, want := range tc.want {
					if !strings.Contains(text, want) {
						t.Errorf("%q missing from %q", want, text)
					}
				}
				if strings.Contains(text, "%!") || strings.Contains(text, "%s") {
					t.Errorf("unfilled template: %s", text)
				}
				for _, r := range text {
					if unicode.Is(unicode.Han, r) {
						t.Fatalf("untranslated warning: %s", text)
					}
				}
				if lang == "ru" && !strings.Contains(text, "задайте") && !strings.Contains(text, "измените") {
					t.Errorf("Russian warning missing instructions: %s", text)
				}
			})
		}
		strong := Admin{Username: "admin", Password: "custom", JWTSecret: "secret"}
		if got := strong.WeakWarningsForLanguage(lang); len(got) != 0 {
			t.Errorf("strong credentials: %v", got)
		}
	}
}

func TestWeakWarningsLanguageFallback(t *testing.T) {
	cfg := Admin{}
	want := cfg.WeakWarnings()
	for _, lang := range []string{"zh", "", "unknown"} {
		if got := cfg.WeakWarningsForLanguage(lang); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v != %v", lang, got, want)
		}
	}
	if want[0] != "管理后台用户名 admin 来自缺省回退，实际使用默认密码 admin123：请设置 config.yaml 的 admin.username 和 admin.password，开放到局域网前必须替换" {
		t.Errorf("console warning changed: %q", want[0])
	}
	for _, lang := range []string{"en", "ru"} {
		if len(warningCatalog[lang]) != len(warningCatalog["zh"]) {
			t.Fatalf("%s resource key count differs", lang)
		}
		for key, text := range warningCatalog["zh"] {
			translated := warningCatalog[lang][key]
			if translated == "" || strings.Count(translated, "%s") != strings.Count(text, "%s") {
				t.Errorf("%s/%s: missing translation or mismatched placeholders", lang, key)
			}
		}
	}
}
