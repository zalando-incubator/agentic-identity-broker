package ports

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHumanStoragePortMethodOwnership(t *testing.T) {
	expected := map[string][]string{
		"UserGrantRepository":                {"Create", "Get", "Update", "Delete", "DeleteByAgent", "DeleteByPrincipalAndAgentID"},
		"UserGrantQueryRepository":           {"ListByPrincipalAndAgent", "FindByPrincipalAndAgent", "ListByPrincipal", "CountAgentsByPrincipalAndServiceID", "ListByPrincipalAndServiceID"},
		"UserSessionRepository":              {"Create", "CreateIfAbsent", "Get", "FindByPrincipalAndService", "Delete", "DeleteByPrincipalAndService"},
		"UserSessionQueryRepository":         {"ListByPrincipal", "ListSummariesByPrincipal", "ListActiveServiceIDsByPrincipal", "ListActiveByPrincipal"},
		"ServiceSessionReferenceCounter":     {"CountByService"},
		"PermissionSetGrantReferenceCounter": {"CountGrantsReferencingPermissionSet"},
		"CapabilityGrantReferenceCounter":    {"CountActiveGrantsReferencingCapability"},
		"UserSessionRefreshRepository":       {"WithLockedSession"},
		"UserSessionExpiryRepository":        {"ListExpiringSessions"},
		"UserSessionHealthRepository":        {"CountSessionsByExpiry"},
	}
	source, err := parser.ParseFile(token.NewFileSet(), "storage.go", nil, parser.ParseComments)
	require.NoError(t, err)
	actual := map[string][]string{}
	ast.Inspect(source, func(node ast.Node) bool {
		declaration, ok := node.(*ast.TypeSpec)
		if !ok {
			return true
		}
		if _, tracked := expected[declaration.Name.Name]; !tracked {
			return false
		}
		contract, ok := declaration.Type.(*ast.InterfaceType)
		require.True(t, ok)
		methods := []string{}
		for _, field := range contract.Methods.List {
			require.NotEmpty(t, field.Names, "%s must not embed another port", declaration.Name.Name)
			for _, name := range field.Names {
				methods = append(methods, name.Name)
			}
		}
		actual[declaration.Name.Name] = methods
		return false
	})
	for name, methods := range expected {
		t.Run(name, func(t *testing.T) {
			got, exists := actual[name]
			require.True(t, exists, "missing split port %s", name)
			assert.LessOrEqual(t, len(got), 7)
			sort.Strings(methods)
			sort.Strings(got)
			assert.Equal(t, methods, got)
		})
	}
}
