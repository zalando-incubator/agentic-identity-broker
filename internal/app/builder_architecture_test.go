package app

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"
)

func TestBuildLocalProviderReusesSharedLocalServices(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "builder.go", nil, 0)
	if err != nil {
		t.Fatalf("parse builder.go: %v", err)
	}

	funcLit := findAssignedFuncLiteral(t, file, "buildLocalProvider")
	forbidden := map[string]struct{}{
		"oauth2server.NewSigningKeyService": {},
		"oauth2server.NewClientAuthService": {},
	}

	found := make(map[string]struct{})
	ast.Inspect(funcLit.Body, func(n ast.Node) bool {
		qualified, ok := qualifiedCall(n)
		if !ok {
			return true
		}
		if _, isForbidden := forbidden[qualified]; isForbidden {
			found[qualified] = struct{}{}
		}
		return true
	})

	if len(found) > 0 {
		offenders := make([]string, 0, len(found))
		for qualified := range found {
			offenders = append(offenders, qualified)
		}
		sort.Strings(offenders)
		t.Fatalf("buildLocalProvider must reuse shared local services; found constructors inside the provider factory: %s", strings.Join(offenders, ", "))
	}
}

func TestLocalAdminHandlerWiringNotDuplicated(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "builder.go", nil, 0)
	if err != nil {
		t.Fatalf("parse builder.go: %v", err)
	}

	expectedSingles := []string{
		"oauth2server.NewSigningKeyService",
		"oauth2server.NewClientAuthService",
		"admin.NewClientCredentialsHandler",
		"admin.NewSigningKeysHandler",
	}
	tracked := make(map[string]struct{}, len(expectedSingles))
	for _, qualified := range expectedSingles {
		tracked[qualified] = struct{}{}
	}
	counts := make(map[string]int, len(expectedSingles))

	ast.Inspect(file, func(n ast.Node) bool {
		qualified, ok := qualifiedCall(n)
		if !ok {
			return true
		}
		if _, isTracked := tracked[qualified]; isTracked {
			counts[qualified]++
		}
		return true
	})

	for _, qualified := range expectedSingles {
		if counts[qualified] != 1 {
			t.Errorf("%s must be wired exactly once in builder.go to avoid local/hybrid drift; found %d occurrences", qualified, counts[qualified])
		}
	}
}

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

func findAssignedFuncLiteral(t *testing.T, file *ast.File, name string) *ast.FuncLit {
	t.Helper()

	var found *ast.FuncLit
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}

		lhs, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || lhs.Name != name {
			return true
		}

		funcLit, ok := assign.Rhs[0].(*ast.FuncLit)
		if !ok {
			t.Fatalf("%s must be assigned a function literal", name)
		}
		found = funcLit
		return false
	})

	if found == nil {
		t.Fatalf("did not find function literal assigned to %s", name)
	}

	return found
}

func qualifiedCall(n ast.Node) (string, bool) {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return "", false
	}

	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}

	return pkg.Name + "." + sel.Sel.Name, true
}
