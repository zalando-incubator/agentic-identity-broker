package id

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrincipalKindValidate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  PrincipalKind
		valid bool
	}{
		{"human", PrincipalKindHuman, true},
		{"agent", PrincipalKindAgent, true},
		{"missing", "", false},
		{"unknown", "service_account", false},
		{"case sensitive", "Human", false},
		{"no trimming", " agent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.valid {
				require.NoError(t, tc.kind.Validate())
			} else {
				require.ErrorContains(t, tc.kind.Validate(), "principal kind")
			}
		})
	}
}
