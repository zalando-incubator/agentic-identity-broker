package quality

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

func TestFacts(t *testing.T) {
	evidence.ForTest(t, "quality.facts")
	status, name := 400, "status"
	require.Equal(t, 400, evidence.Fact(t, "status", status))
	recorded := evidence.Fact(t, "status", status)        // want livingdoclint `fact-asserted: pass the result of Fact straight to an assertion`
	require.Equal(t, 400, evidence.Fact(t, name, status)) // want livingdoclint `fact-name: the name of a fact must be a string literal`
	require.Equal(t, 400, recorded)
	t.Run("subtest", func(t *testing.T) {
		require.Equal(t, 400, evidence.Fact(t, "status", status))
	})
}

func TestUnboundFacts(t *testing.T) {
	require.Equal(t, 400, evidence.Fact(t, "status", 400)) // want livingdoclint `fact-bound: call evidence\.ForTest in the test that records a fact`
}
