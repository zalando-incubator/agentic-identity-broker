package telemetry

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

var ownerMatchableGuardPrincipals = []string{
	"alice@example.com",
	"Alice@Example.COM",
	"ALICE@EXAMPLE.COM",
	" alice@example.com",
	"alice@example.com ",
	"\talice@example.com\n",
	"älice@exämple.com",
	"ÄLICE@EXÄMPLE.COM",
	"アリス@example.com",
	"alicé@example.com",
	"alice%@example.com",
	"%",
	"alice_@example.com",
	"_",
	"alice+tag@example.com",
	"auth0|5f7c8ec7c33c6c004bbafe82",
	"urn:example:user:Alice",
	strings.Repeat("A", 255) + "@example.com",
	strings.Repeat("alice.", 600) + "@example.com",
}

// ownerMatchableViolations returns the principals that policy changes while the policy is
// declared owner-matchable. A changed value is the visible sign of a policy that is not the
// identity, and such a policy can render two principals into one stored value.
func ownerMatchableViolations(declared bool, policy func(string) string) []string {
	if !declared {
		return nil
	}
	var changed []string
	for _, principal := range ownerMatchableGuardPrincipals {
		if policy(principal) != principal {
			changed = append(changed, principal)
		}
	}
	return changed
}

func TestPrincipalPolicyDeclarationHoldsForThePolicy(t *testing.T) {
	require.True(t, PrincipalPolicy().OwnerMatchable(), "the identity policy is declared owner-matchable")
	require.Equal(t, principalPolicyOwnerMatchable, PrincipalPolicy().OwnerMatchable())
	assert.Empty(t, ownerMatchableViolations(principalPolicyOwnerMatchable, principalPolicy),
		"a principal policy that changes a value needs principalPolicyOwnerMatchable false, set in an earlier release")
}

func TestPrincipalPolicyGuardRejectsAPolicyThatIsNotTheIdentity(t *testing.T) {
	for name, policy := range map[string]func(string) string{
		"lower-casing": strings.ToLower,
		"trimming":     strings.TrimSpace,
		"redacting":    redactPolicy,
		"truncating": func(principal string) string {
			if len(principal) > 64 {
				return principal[:64]
			}
			return principal
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotEmpty(t, ownerMatchableViolations(true, policy), "the guard must fail while the declaration stays true")
			assert.Empty(t, ownerMatchableViolations(false, policy), "a policy declared not owner-matchable may change values")
		})
	}
	assert.Empty(t, ownerMatchableViolations(true, identityPrincipalPolicy))
}

func TestPrincipalPolicyRendersWithTheHandlerPolicy(t *testing.T) {
	for _, principal := range ownerMatchableGuardPrincipals {
		assert.Equal(t, principalPolicy(principal), PrincipalPolicy().Render(id.NewPrincipal(principal)))
	}

	policy := PrincipalPolicy()
	usePrincipalPolicy(t, redactPolicy)
	assert.Equal(t, "redacted:Alice@example.com", policy.Render(id.NewPrincipal("Alice@example.com")),
		"Render must call the policy that the handler uses, also after the policy changes")
	assert.Equal(t, "redacted:Alice@example.com", PrincipalPolicy().Render(id.NewPrincipal("Alice@example.com")))
}
