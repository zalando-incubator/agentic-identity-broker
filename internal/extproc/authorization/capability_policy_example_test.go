package authorization

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/open-policy-agent/opa/v1/tester"
	"github.com/stretchr/testify/require"
)

// TestCapabilityToolMapExamplePolicy runs the opa test suite of the published sample policy
// (FR-017, SC-003).
func TestCapabilityToolMapExamplePolicy(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "examples", "policies")
	results, err := tester.Run(context.Background(), dir)
	require.NoError(t, err)
	passed := 0
	for _, result := range results {
		require.NoError(t, result.Error, result.Name)
		require.False(t, result.Fail, "%s failed", result.Name)
		passed++
	}
	require.Equal(t, 6, passed)
}
