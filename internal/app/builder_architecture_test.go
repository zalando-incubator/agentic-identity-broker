package app

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestBuilderSeparatesCurrentCapabilityReadersFromRuntimeCache(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "builder.go", nil, 0)
	if err != nil {
		t.Fatalf("parse builder.go: %v", err)
	}
	expression := func(node ast.Node) string {
		var buf bytes.Buffer
		if err := format.Node(&buf, fset, node); err != nil {
			t.Fatalf("format expression: %v", err)
		}
		return buf.String()
	}
	found := map[string]int{}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		receiver := expression(sel.X)
		switch {
		case sel.Sel.Name == "WithCapabilities" && receiver == "app.PermissionSetService":
			found["permission sets"]++
			if expression(call.Args[0]) != "b.storage.Capabilities()" {
				t.Error("permission-set writes must bypass the shared capability cache")
			}
		case sel.Sel.Name == "WithCapabilities" && strings.Contains(receiver, "agentsservice.NewService("):
			found["agents"]++
			if expression(call.Args[0]) != "b.storage.Capabilities()" {
				t.Error("agent create/update/reconciliation must bypass the shared capability cache")
			}
		case sel.Sel.Name == "WithCapabilities" && strings.Contains(receiver, "consentservice.NewService("):
			found["consent reads"]++
			if expression(call.Args[0]) != "app.CapabilityService" {
				t.Error("ordinary consent reads must keep the shared capability cache")
			}
		case sel.Sel.Name == "WithCurrentCapabilities" && strings.Contains(receiver, "consentservice.NewService("):
			found["consent writes"]++
			if expression(call.Args[0]) != "b.storage.Capabilities()" {
				t.Error("locked human grant checks must read current capability storage")
			}
		}
		return true
	})
	for _, consumer := range []string{"permission sets", "agents", "consent reads", "consent writes"} {
		if found[consumer] != 1 {
			t.Errorf("expected exactly one %s reader injection, got %d", consumer, found[consumer])
		}
	}
}
