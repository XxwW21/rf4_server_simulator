package admin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Match format structure, not example outputs: a wildcard for an item ID must
// not conceal punctuation changes in the validator's sentence.
func TestValidationMessageTranslationContract(t *testing.T) {
	placeholder := regexp.MustCompile(`\{\w+\}`)
	formatVerb := regexp.MustCompile(`%[sdvw]`)
	translations := map[string]string{}
	for key, text := range adminMessages["zh"] {
		if strings.HasPrefix(string(key), "admin.mail_validation.") || strings.HasPrefix(string(key), "admin.record_validation.") {
			translations[placeholder.ReplaceAllString(text, "{}")] = string(key)
		}
	}
	seen := map[string]bool{}
	for file, functions := range map[string]map[string]bool{
		"../gameserver/mail_validate.go":    nil,
		"../gameserver/record_restore.go":   nil,
		"../gameserver/bundle_inventory.go": {"bundleAttrs": true, "bundlePositiveQuantity": true},
	} {
		fset := token.NewFileSet()
		tree, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range tree.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || (functions != nil && !functions[fn.Name.Name]) {
				continue
			}
			if functions != nil {
				functions[fn.Name.Name] = false
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				selector, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := selector.X.(*ast.Ident)
				if !ok || !((pkg.Name == "fmt" && selector.Sel.Name == "Errorf") || (pkg.Name == "errors" && selector.Sel.Name == "New")) {
					return true
				}
				literal, ok := call.Args[0].(*ast.BasicLit)
				if !ok {
					t.Errorf("%s: validation message must have a checked literal format", fset.Position(call.Pos()))
					return true
				}
				text, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				shape := formatVerb.ReplaceAllString(text, "{}")
				if translations[shape] == "" {
					t.Errorf("%s: no validation translation for %q", fset.Position(call.Pos()), text)
				} else {
					seen[shape] = true
				}
				return true
			})
		}
		for name, missing := range functions {
			if missing {
				t.Errorf("%s: missing checked helper %s", file, name)
			}
		}
	}
	if len(translations) == 0 {
		t.Fatal("no legacy validation translations found")
	}
	for shape, key := range translations {
		if !seen[shape] {
			t.Errorf("%s no longer matches a validator format: %q", key, shape)
		}
	}
}
