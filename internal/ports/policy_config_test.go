package ports

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateOPAEngine(t *testing.T) {
	for _, tc := range []struct {
		name     string
		engine   OPAEngineConfig
		required bool
		field    string
		invalid  bool
	}{
		{name: "optional"},
		{name: "required", required: true, invalid: true},
		{name: "managed", engine: OPAEngineConfig{Policy: OPAPolicyLocation{ConfigFile: "/policy/bootstrap.yaml"}}},
		{name: "local", engine: OPAEngineConfig{Policy: OPAPolicyLocation{Path: "/policy/bundle"}}},
		{name: "exclusive", engine: OPAEngineConfig{Policy: OPAPolicyLocation{ConfigFile: "/bootstrap", Path: "/bundle"}}, field: "policy", invalid: true},
		{name: "relative managed", engine: OPAEngineConfig{Policy: OPAPolicyLocation{ConfigFile: "bootstrap"}}, field: "policy.config_file", invalid: true},
		{name: "relative local", engine: OPAEngineConfig{Policy: OPAPolicyLocation{Path: "bundle"}}, field: "policy.path", invalid: true},
		{name: "timeout", engine: OPAEngineConfig{Policy: OPAPolicyLocation{Path: "/bundle"}, StartupTimeout: time.Millisecond}, field: "startup_timeout", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOPAEngine(tc.engine, tc.required)
			if !tc.invalid {
				require.NoError(t, err)
				return
			}
			var fieldErr *OPAEngineFieldError
			require.ErrorAs(t, err, &fieldErr)
			assert.Equal(t, tc.field, fieldErr.Field)
			assert.NotContains(t, err.Error(), "impersonation")
		})
	}
}
