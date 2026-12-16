package tokenexchange

import (
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ports.AuthorizationConfig)
		key    string
	}{
		{"local", func(c *ports.AuthorizationConfig) {}, ""},
		{"managed", func(c *ports.AuthorizationConfig) {
			c.OPA.Policy = ports.OPAPolicyLocation{ConfigFile: "/policy/bootstrap.yaml"}
		}, ""},
		{"both", func(c *ports.AuthorizationConfig) { c.OPA.Policy.ConfigFile = "/private/bootstrap" }, "opa.policy"},
		{"neither", func(c *ports.AuthorizationConfig) { c.OPA.Policy.Path = "" }, "opa.policy"},
		{"relative local", func(c *ports.AuthorizationConfig) { c.OPA.Policy.Path = "private-value" }, "opa.policy.path"},
		{"relative managed", func(c *ports.AuthorizationConfig) {
			c.OPA.Policy = ports.OPAPolicyLocation{ConfigFile: "private-value"}
		}, "opa.policy.config_file"},
		{"CEL expression", func(c *ports.AuthorizationConfig) { c.CEL.Expression = "private-value" }, "authorization.cel"},
		{"CEL timeout", func(c *ports.AuthorizationConfig) { c.CEL.EvaluationTimeout = time.Millisecond }, "authorization.cel"},
		{"inactive", func(c *ports.AuthorizationConfig) { c.Type = "cel" }, "authorization.opa"},
		{"invalid type", func(c *ports.AuthorizationConfig) { c.Type = "private-value" }, "authorization.type"},
		{"package prefix", func(c *ports.AuthorizationConfig) { c.OPA.Package = "data.private-value" }, "opa.package"},
		{"package syntax", func(c *ports.AuthorizationConfig) { c.OPA.Package = "private-value" }, "opa.package"},
		{"package empty segment", func(c *ports.AuthorizationConfig) { c.OPA.Package = "a..b" }, "opa.package"},
		{"decision syntax", func(c *ports.AuthorizationConfig) { c.OPA.Decision = "private-value" }, "opa.decision"},
		{"qualified decision", func(c *ports.AuthorizationConfig) { c.OPA.Decision = "a.b" }, "opa.decision"},
		{"identifiers", func(c *ports.AuthorizationConfig) { c.OPA.Package = "company._policy2"; c.OPA.Decision = "_result2" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := ports.AuthorizationConfig{Type: "opa", OPA: ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: "/policy/bundle"}}}
			tc.change(&c)
			err := ValidateAuthorization(c)
			if tc.key == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "token_exchange.authorization."+strings.TrimPrefix(tc.key, "authorization."))
				assert.NotContains(t, err.Error(), "private-value")
				assert.NotContains(t, err.Error(), "/private/bootstrap")
			}
		})
	}
	for _, typ := range []string{"", "cel"} {
		require.NoError(t, ValidateAuthorization(ports.AuthorizationConfig{Type: typ, CEL: ports.CELAuthorizationConfig{Expression: "claims.sub == 'gateway'"}}))
	}
}

func TestAuthorizationTimeoutBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name          string
		min, max, def time.Duration
	}{
		{"startup_timeout", time.Second, 5 * time.Minute, 30 * time.Second},
		{"evaluation_timeout", 10 * time.Millisecond, 5 * time.Second, 100 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range []time.Duration{0, tc.min, tc.max, tc.min - 1, tc.max + 1, -1} {
				t.Run(value.String(), func(t *testing.T) {
					c := ports.AuthorizationConfig{Type: "opa", OPA: ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: "/bundle"}}}
					if tc.name == "startup_timeout" {
						c.OPA.StartupTimeout = value
					} else {
						c.OPA.EvaluationTimeout = value
					}
					before := c
					err := ValidateAuthorization(c)
					if value == 0 || value == tc.min || value == tc.max {
						require.NoError(t, err)
					} else {
						require.Error(t, err)
						assert.Contains(t, err.Error(), "token_exchange.authorization.opa."+tc.name)
					}
					assert.Equal(t, before, c, "validation must not materialize defaults")
					if value == 0 {
						effective := c.OPA.EffectiveEvaluationTimeout()
						if tc.name == "startup_timeout" {
							effective = c.OPA.EffectiveStartupTimeout()
						}
						assert.Equal(t, tc.def, effective)
						assert.Positive(t, effective)
					}
				})
			}
		})
	}
	c := ports.TokenExchangeOPAConfig{}
	assert.Equal(t, "aib.broker.token_exchange", c.EffectivePackage())
	assert.Equal(t, "result", c.EffectiveDecision())
}

func TestSharedOPAEngineValidation(t *testing.T) {
	for _, consumer := range []string{"impersonation", "token_exchange"} {
		t.Run(consumer, func(t *testing.T) {
			for _, tc := range []struct {
				engine ports.OPAEngineConfig
				valid  bool
			}{
				{ports.OPAEngineConfig{}, false},
				{ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: "/bundle"}}, true},
				{ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: "/bootstrap"}, StartupTimeout: time.Second}, true},
				{ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: "/bootstrap", Path: "/bundle"}}, false},
				{ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: "relative"}}, false},
				{ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: "/bundle"}, StartupTimeout: 5 * time.Minute}, true},
				{ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{Path: "/bundle"}, StartupTimeout: 5*time.Minute + 1}, false},
			} {
				err := ports.ValidateOPAEngine(tc.engine, true)
				if tc.valid {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
				}
			}
			require.NoError(t, ports.ValidateOPAEngine(ports.OPAEngineConfig{}, false))
		})
	}
}
