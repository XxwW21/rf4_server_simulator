package admin

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rf4server/internal/i18n"
)

func TestAPIErrorLocalizationMetadata(t *testing.T) {
	message := apiMessage("admin.api.parameter_range", map[string]any{"v0": 1, "v1": 5})
	for _, err := range []error{message, fmt.Errorf("test context: %w", message)} {
		w := httptest.NewRecorder()
		httpError(w, 400, err)
		var payload struct {
			Error     string         `json:"error"`
			Key       string         `json:"error_key"`
			Variables map[string]any `json:"error_vars"`
		}
		if decodeErr := json.Unmarshal(w.Body.Bytes(), &payload); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if w.Code != 400 || payload.Key != "admin.api.parameter_range" || payload.Variables["v0"] != float64(1) || payload.Variables["v1"] != float64(5) {
			t.Fatalf("unexpected localized error: HTTP %d %s", w.Code, w.Body.String())
		}
		if !strings.Contains(payload.Error, "1 ~ 5") {
			t.Errorf("base error lost parameters: %s", payload.Error)
		}
	}
	text := adminText(defaultLang, "admin.api.delete_confirmation_failed", map[string]any{"v0": "test {v0} detail"})
	if !strings.Contains(text, "test {v0} detail") {
		t.Errorf("variables were recursively translated: %s", text)
	}
}

func TestAdminMessageKeysHaveTranslations(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(literal.Value)
			if err == nil && strings.HasPrefix(value, "admin.") && !strings.HasSuffix(value, ".") {
				keys[value] = true
			}
			return true
		})
	}
	for _, language := range langSpecs {
		for key := range keys {
			if adminMessages[language.code][i18n.MessageID(key)] == "" {
				t.Errorf("%s: missing %s", language.code, key)
			}
		}
	}
}

func TestBaitVerdictMetadata(t *testing.T) {
	row := &baitPrefRow{BiteReady: 2, BiteFallback: 3}
	row.setBiteVerdict("admin.bait_verdict.ready_fallback")
	if row.BiteVerdictKey != "admin.bait_verdict.ready_fallback" || row.BiteVerdictVars["ready"] != 2 || row.BiteVerdictVars["fallback"] != 3 {
		t.Fatalf("unexpected verdict metadata: %+v", row)
	}
}

func TestPaperMapPlaceholderTranslations(t *testing.T) {
	for _, language := range langSpecs {
		w := httptest.NewRecorder()
		paperMapPlaceholder(w, "test<&>.webp", language.code)
		body := w.Body.String()
		for _, key := range []string{"admin.maps.not_installed", "admin.maps.install_hint"} {
			if !strings.Contains(body, xmlEscape(adminText(language.code, key, nil))) {
				t.Errorf("%s: missing %s", language.code, key)
			}
		}
		if !strings.Contains(body, "test&lt;&amp;&gt;.webp") || w.Header().Get("Content-Type") != "image/svg+xml; charset=utf-8" {
			t.Errorf("%s: invalid SVG placeholder", language.code)
		}
	}
}
