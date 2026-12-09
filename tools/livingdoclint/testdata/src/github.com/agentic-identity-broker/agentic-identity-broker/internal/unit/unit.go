package unit

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

const statusName = "status"

func good(t *testing.T, status int, errorCode string, scopes []string) {
	evidence.ForTest(t, "tokens.refresh")
	require.Equal(t, 400, evidence.Fact(t, "status", status))
	assert.Equal(t, "invalid_grant", evidence.Fact(t, "error", errorCode))
	assert.New(t).Equal("invalid_grant", evidence.Fact(t, "error", errorCode))
	require.Len(t, evidence.Fact(t, "scopes", scopes), 2)
	assert.True(t, evidence.Fact(t, "rejected", status >= 400))
	t.Run("sub", func(t *testing.T) {
		evidence.ForTest(t, "tokens.sub")
		require.Equal(t, 400, evidence.Fact(t, "status", status))
	})
}

func bad(t *testing.T, status int, name string) {
	evidence.ForTest(t, "tokens.refresh")
	evidence.Fact(t, "status", status)                             // want `fact-asserted: pass the result of Fact straight to an assertion`
	recorded := evidence.Fact(t, "status", status)                 // want `fact-asserted: pass the result of Fact straight to an assertion`
	fmt.Println(recorded, evidence.Fact(t, "status", status))      // want `fact-asserted: pass the result of Fact straight to an assertion`
	require.Equal(t, 400, evidence.Fact(t, "status", status)+0)    // want `fact-asserted: pass the result of Fact straight to an assertion`
	require.Equal(t, 400, evidence.Fact(t, name, status))          // want `fact-name: the name of a fact must be a string literal`
	require.Equal(t, 400, evidence.Fact(t, statusName, status))    // want `fact-name: the name of a fact must be a string literal`
	require.Equal(t, 400, evidence.Fact(t, "Status Code", status)) // want `fact-name: a fact name must be an identifier such as error_code`
	t.Run("sub", func(t *testing.T) {
		require.Equal(t, 400, evidence.Fact(t, "status", status))
	})
}

func unbound(t *testing.T, status int) {
	require.Equal(t, 400, evidence.Fact(t, "status", status)) // want `fact-bound: call evidence.ForTest in the test that records a fact`
	t.Run("sub", func(t *testing.T) {
		require.Equal(t, 400, evidence.Fact(t, "status", status)) // want `fact-bound: call evidence.ForTest in the test that records a fact`
	})
}

func helper(t *testing.T, status int) {
	t.Helper()
	require.Equal(t, 400, evidence.Fact(t, "status", status))
}
