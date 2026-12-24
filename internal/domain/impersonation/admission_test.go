package impersonation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestOPAAdmission(t *testing.T) {
	admit := newOPAAdmission([]string{"first", "second", "third"})

	t.Run("admits a candidate defining every OPA rule's decision", func(t *testing.T) {
		assert.NoError(t, admit(map[string]bool{"first": true, "second": true, "third": true}))
	})

	t.Run("rejects the whole candidate at the first rule in rule order", func(t *testing.T) {
		err := admit(map[string]bool{"first": true, "second": false, "third": false})
		var admissionErr *ports.PolicyAdmissionError
		require.ErrorAs(t, err, &admissionErr)
		assert.Equal(t, "second", admissionErr.Name)
		assert.ErrorIs(t, err, ErrPolicyDecisionAbsent)
	})

	t.Run("treats a missing flag as absent", func(t *testing.T) {
		err := admit(map[string]bool{"first": true, "second": true})
		var admissionErr *ports.PolicyAdmissionError
		require.ErrorAs(t, err, &admissionErr)
		assert.Equal(t, "third", admissionErr.Name)
	})
}

func TestOPAAdmissionReceivesOnlyOPARules(t *testing.T) {
	cfg := testImpersonationConfig("cel-rule", "opa-rule")
	cfg.Rules[1].Authorization = ports.ImpersonationAuthorizationConfig{Type: "opa"}
	cfg.OPA = ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: "/policy"}}

	var refs []ports.PolicyDecisionRef
	var admission ports.PolicyAdmission
	factory := func(_ ports.OPAEngineConfig, decisions []ports.PolicyDecisionRef, admit ports.PolicyAdmission) (ports.PolicySource, error) {
		refs, admission = decisions, admit
		return newFakePolicySource(), nil
	}
	_, err := newTestServiceWithPolicies(t, cfg, factory)
	require.NoError(t, err)

	require.Len(t, refs, 1)
	assert.Equal(t, "opa-rule", refs[0].Name)
	require.NoError(t, admission(map[string]bool{"opa-rule": true}))
	assert.Error(t, admission(map[string]bool{"cel-rule": true}))
}
