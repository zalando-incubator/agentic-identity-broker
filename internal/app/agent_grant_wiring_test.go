package app

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentGrantProductionWiring(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "builder.go", nil, 0)
	require.NoError(t, err)
	expression := func(node ast.Node) string {
		var buf bytes.Buffer
		require.NoError(t, format.Node(&buf, fset, node))
		return strings.NewReplacer("\n", "", "\t", "").Replace(buf.String())
	}
	var service, handler string
	ast.Inspect(file, func(node ast.Node) bool {
		if assignment, ok := node.(*ast.AssignStmt); ok && len(assignment.Lhs) == 1 && expression(assignment.Lhs[0]) == "agentGrantService" {
			require.Len(t, assignment.Rhs, 1)
			service = expression(assignment.Rhs[0])
		}
		if field, ok := node.(*ast.KeyValueExpr); ok && expression(field.Key) == "AgentSelfGrant" {
			handler = expression(field.Value)
		}
		return true
	})
	assert.Equal(t, "consentservice.NewAgentGrantService(b.storage.AgentGrants(), b.storage.AgentGrantAgents()).WithDefinitions(b.storage.PermissionSets(), b.storage.Capabilities(), b.storage.ServiceAccountCeilings(), b.storage.CapabilityModelWriteLock()).WithClock(time.Now).WithLogger(b.logger)", service)
	assert.Equal(t, "admin.NewAgentSelfGrantHandler(agentGrantService).WithReferences(app.PermissionSetService, app.CapabilityService).WithLogger(b.logger)", handler)
}

func TestAgentGrantStorageReaderBoundary(t *testing.T) {
	for _, contract := range []reflect.Type{reflect.TypeFor[Storage](), reflect.TypeFor[*storageadapter.Adapter]()} {
		method, ok := contract.MethodByName("AgentGrantAgents")
		require.True(t, ok)
		require.Equal(t, 1, method.Type.NumOut())
		reader := method.Type.Out(0)
		assert.Equal(t, "AgentGrantAgentReader", reader.Name())
		require.Equal(t, 2, reader.NumMethod())
		assert.Equal(t, "Get", reader.Method(0).Name)
		assert.Equal(t, "GetByCanonicalID", reader.Method(1).Name)
		ceiling, ok := contract.MethodByName("ServiceAccountCeilings")
		require.True(t, ok, "production Builder must expose the snapshot ceiling reader")
		require.Equal(t, 1, ceiling.Type.NumOut())
		assert.Equal(t, "ServiceAccountCeilingReader", ceiling.Type.Out(0).Name())
		assert.Equal(t, 1, ceiling.Type.Out(0).NumMethod())
	}
}
