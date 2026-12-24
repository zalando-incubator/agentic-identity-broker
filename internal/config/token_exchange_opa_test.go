package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenExchangeOPAClosedKeys(t *testing.T) {
	for _, key := range []string{"policy_url", "policy_path", "unknown", "policy.unknown"} {
		for _, value := range []string{`""`, `"private-value"`, `{}`, `null`} {
			t.Run(key+value, func(t *testing.T) {
				entry := key + ": " + value
				if strings.HasPrefix(key, "policy.") {
					entry = "policy: {unknown: " + value + "}"
				}
				_, err := unmarshalYAML(t, "token_exchange:\n  authorization:\n    opa:\n      "+entry+"\n")
				require.Error(t, err)
				assert.Contains(t, err.Error(), "token_exchange.authorization.opa."+key)
				assert.NotContains(t, err.Error(), "private-value")
				if key == "policy_url" || key == "policy_path" {
					assert.Contains(t, err.Error(), "removed placeholder")
				}
			})
		}
	}
}

func TestTokenExchangeOPALoaderRejectsEmptyUnknownKeys(t *testing.T) {
	for _, entry := range []string{`policy_url: ""`, `policy_path: ""`, `unknown: {}`, `policy: {unknown: null}`} {
		t.Run(entry, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "token_exchange:\n  authorization:\n    opa: {"+entry+"}\n")
			_, err := NewLoader().GetConfig(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "token_exchange.authorization.opa.")
		})
	}
}

func TestTokenExchangeOPAClosedKeysSurviveOverrides(t *testing.T) {
	for _, source := range []string{"environment", "cli"} {
		t.Run(source, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n      policy_url: {}\n")
			l := NewLoader()
			if source == "environment" {
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_PACKAGE", "company.policy")
			} else {
				cmd := &cobra.Command{}
				name := "token_exchange.authorization.opa.package"
				cmd.Flags().String(name, "", "")
				require.NoError(t, cmd.Flags().Set(name, "company.policy"))
				l.SetCommand(cmd)
			}
			_, err := l.GetConfig(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "token_exchange.authorization.opa.policy_url")
		})
	}
}

func TestTokenExchangeOPADurationPrecedenceBeforeDecoding(t *testing.T) {
	for _, source := range []string{"environment", "cli"} {
		t.Run(source, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n      startup_timeout: private-value\n")
			l := NewLoader()
			if source == "environment" {
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_STARTUP_TIMEOUT", "0s")
			} else {
				cmd := &cobra.Command{}
				name := "token_exchange.authorization.opa.startup_timeout"
				cmd.Flags().String(name, "", "")
				require.NoError(t, cmd.Flags().Set(name, "0s"))
				l.SetCommand(cmd)
			}
			cfg, err := l.GetConfig(context.Background())
			require.NoError(t, err)
			assert.Zero(t, cfg.TokenExchange.Authorization.OPA.StartupTimeout)
		})
	}
}

func TestTokenExchangeOPALoaderValidation(t *testing.T) {
	for _, tc := range []struct{ opa, key string }{
		{"policy: {path: private-value}", "policy.path"},
		{"policy: {config_file: private-value}", "policy.config_file"},
		{"policy: {}", "policy"},
		{"policy: {path: /bundle, config_file: /bootstrap}", "policy"},
		{"policy: {path: /bundle}, startup_timeout: -1s", "startup_timeout"},
		{"policy: {path: /bundle}, startup_timeout: 999ms", "startup_timeout"},
		{"policy: {path: /bundle}, startup_timeout: 301s", "startup_timeout"},
		{"policy: {path: /bundle}, evaluation_timeout: -1ms", "evaluation_timeout"},
		{"policy: {path: /bundle}, evaluation_timeout: 9ms", "evaluation_timeout"},
		{"policy: {path: /bundle}, evaluation_timeout: 5001ms", "evaluation_timeout"},
		{"policy: {path: /bundle}, package: private-value", "package"},
		{"policy: {path: /bundle}, decision: private-value", "decision"},
		{"policy: {path: /bundle}, evaluation_timeout: private-value", "evaluation_timeout"},
	} {
		t.Run(tc.opa, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "token_exchange:\n  authorization:\n    type: opa\n    opa: {"+tc.opa+"}\n")
			_, err := NewLoader().GetConfig(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "token_exchange.authorization.opa."+tc.key)
			assert.NotContains(t, err.Error(), "private-value")
		})
	}
}

func TestTokenExchangeOPASources(t *testing.T) {
	for _, tc := range []struct {
		key, file, env, cli string
		want                any
	}{
		{"type", "cel", "opa", "opa", "opa"},
		{"opa.policy.path", "/file", "/environment", "/cli", "/cli"},
		{"opa.policy.config_file", "/file", "/environment", "/cli", "/cli"},
		{"opa.package", "file.policy", "env.policy", "cli.policy", "cli.policy"},
		{"opa.decision", "file_result", "env_result", "cli_result", "cli_result"},
		{"opa.startup_timeout", "2s", "3s", "4s", 4 * time.Second},
		{"opa.evaluation_timeout", "20ms", "30ms", "40ms", 40 * time.Millisecond},
	} {
		t.Run(tc.key, func(t *testing.T) {
			for _, source := range []string{"file", "environment", "cli", "unchanged flag"} {
				t.Run(source, func(t *testing.T) {
					setMinimalConfigEnv(t)
					document := "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n"
					if tc.key == "opa.policy.config_file" {
						document = strings.ReplaceAll(document, "path: /bundle", "config_file: /bootstrap")
					}
					l := NewLoader()
					key := "token_exchange.authorization." + tc.key
					environment := "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_" + strings.ToUpper(strings.ReplaceAll(tc.key, ".", "_"))
					cmd := &cobra.Command{}
					cmd.Flags().String(key, "", "configuration value")
					if source == "environment" || source == "cli" {
						t.Setenv(environment, tc.env)
					}
					if source == "cli" {
						require.NoError(t, cmd.Flags().Set(key, tc.cli))
					}
					if source == "unchanged flag" || source == "cli" {
						l.SetCommand(cmd)
					}
					if tc.key == "type" {
						document = strings.Replace(document, "type: opa", "type: "+tc.file, 1)
						if source == "file" || source == "unchanged flag" {
							document = "token_exchange:\n  authorization:\n    type: cel\n"
						}
					} else if strings.HasPrefix(tc.key, "opa.policy.") {
						document = strings.ReplaceAll(document, "/bundle", tc.file)
						document = strings.ReplaceAll(document, "/bootstrap", tc.file)
					} else {
						document += "      " + strings.TrimPrefix(tc.key, "opa.") + ": " + tc.file + "\n"
					}
					setTokenExchangeOPAFile(t, document)
					cfg, err := l.GetConfig(context.Background())
					require.NoError(t, err)
					want := any(tc.file)
					if source == "environment" {
						want = tc.env
					}
					if source == "cli" {
						want = tc.want
					}
					actual := authorizationScalar(cfg.TokenExchange.Authorization, tc.key)
					if duration, ok := actual.(time.Duration); ok {
						expected, parseErr := time.ParseDuration(fmt.Sprint(want))
						require.NoError(t, parseErr)
						assert.Equal(t, expected, duration)
					} else {
						assert.Equal(t, want, actual)
					}
				})
			}
		})
	}
}

func TestTokenExchangeOPAEnvironmentWithoutFileBlock(t *testing.T) {
	for _, source := range []string{"PATH", "CONFIG_FILE"} {
		t.Run(source, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "oauth2_authorization_server: {mode: local}\n")
			const prefix = "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_"
			for key, value := range map[string]string{"TYPE": "opa", "OPA_POLICY_" + source: "/policy", "OPA_STARTUP_TIMEOUT": "2s", "OPA_PACKAGE": "company.policy", "OPA_DECISION": "authorize", "OPA_EVALUATION_TIMEOUT": "200ms"} {
				t.Setenv(prefix+key, value)
			}
			cfg, err := NewLoader().GetConfig(context.Background())
			require.NoError(t, err)
			assert.Equal(t, "opa", cfg.TokenExchange.Authorization.Type)
			expected := ports.TokenExchangeOPAConfig{StartupTimeout: 2 * time.Second, Package: "company.policy", Decision: "authorize", EvaluationTimeout: 200 * time.Millisecond}
			if source == "PATH" {
				expected.Policy.Path = "/policy"
			} else {
				expected.Policy.ConfigFile = "/policy"
			}
			assert.Equal(t, expected, cfg.TokenExchange.Authorization.OPA)
		})
	}
}

func TestTokenExchangeOPAZeroAndInactive(t *testing.T) {
	for _, timeout := range []string{"startup_timeout", "evaluation_timeout"} {
		for _, source := range []string{"omitted", "file", "environment", "cli"} {
			t.Run(timeout+source, func(t *testing.T) {
				setMinimalConfigEnv(t)
				document := "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n"
				if source == "file" {
					document += "      " + timeout + ": 0s\n"
				}
				if source == "environment" || source == "cli" {
					document += "      " + timeout + ": 2s\n"
					t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"+strings.ToUpper(timeout), "0s")
				}
				setTokenExchangeOPAFile(t, document)
				l := NewLoader()
				if source == "cli" {
					t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"+strings.ToUpper(timeout), "1s")
					cmd := &cobra.Command{}
					name := "token_exchange.authorization.opa." + timeout
					cmd.Flags().Duration(name, 0, "")
					require.NoError(t, cmd.Flags().Set(name, "0s"))
					l.SetCommand(cmd)
				}
				cfg, err := l.GetConfig(context.Background())
				require.NoError(t, err)
				assert.Equal(t, time.Duration(0), authorizationScalar(cfg.TokenExchange.Authorization, "opa."+timeout))
				assert.Equal(t, 30*time.Second, cfg.TokenExchange.Authorization.OPA.EffectiveStartupTimeout())
				assert.Equal(t, 100*time.Millisecond, cfg.TokenExchange.Authorization.OPA.EffectiveEvaluationTimeout())
			})
		}
	}
	for _, source := range []string{"unset", "zero environment", "zero cli"} {
		t.Run(source, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "oauth2_authorization_server: {mode: local}\n")
			l := NewLoader()
			if source == "zero environment" {
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_STARTUP_TIMEOUT", "0s")
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_EVALUATION_TIMEOUT", "0s")
			}
			if source == "zero cli" {
				cmd := &cobra.Command{}
				for _, key := range []string{"startup_timeout", "evaluation_timeout"} {
					name := "token_exchange.authorization.opa." + key
					cmd.Flags().String(name, "", "")
					require.NoError(t, cmd.Flags().Set(name, "0s"))
				}
				l.SetCommand(cmd)
			}
			cfg, err := l.GetConfig(context.Background())
			require.NoError(t, err)
			assert.Equal(t, ports.TokenExchangeOPAConfig{}, cfg.TokenExchange.Authorization.OPA)
		})
	}
	for _, block := range []string{"{}", "{policy: {}}", "{startup_timeout: 0s, evaluation_timeout: 0s}"} {
		cfg, err := unmarshalYAML(t, "token_exchange:\n  authorization:\n    opa: "+block+"\n")
		require.NoError(t, err)
		assert.Equal(t, ports.TokenExchangeOPAConfig{}, cfg.TokenExchange.Authorization.OPA)
		require.NoError(t, tokenexchange.ValidateAuthorization(cfg.TokenExchange.Authorization))
	}
}

func TestTokenExchangeOPAEnvironmentFailuresAreValueFree(t *testing.T) {
	for _, key := range []string{"POLICY_PATH", "POLICY_CONFIG_FILE", "STARTUP_TIMEOUT", "EVALUATION_TIMEOUT", "PACKAGE", "DECISION"} {
		t.Run(key, func(t *testing.T) {
			setMinimalConfigEnv(t)
			policy := "path: /bundle"
			if key == "POLICY_CONFIG_FILE" {
				policy = "config_file: /bootstrap"
			}
			setTokenExchangeOPAFile(t, "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {"+policy+"}\n")
			t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"+key, "private-value")
			_, err := NewLoader().GetConfig(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "token_exchange.authorization.opa.")
			assert.NotContains(t, err.Error(), "private-value")
		})
	}
}

func TestTokenExchangeOPARejectsUnknownEnvironmentNames(t *testing.T) {
	for _, name := range []string{"DECISON", "POLICY_URL", "POLICY_BUNDLE"} {
		t.Run(name, func(t *testing.T) {
			setMinimalConfigEnv(t)
			setTokenExchangeOPAFile(t, "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n")
			t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"+name, "private-value")
			_, err := NewLoader().GetConfig(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"+name)
			assert.NotContains(t, err.Error(), "private-value")
		})
	}
}

func TestTokenExchangeOPARequiresSafeAuthZENPublicBase(t *testing.T) {
	setMinimalConfigEnv(t)
	setTokenExchangeOPAFile(t, `server:
  enduser:
    public_url: https://broker.example.com?private-value
token_exchange:
  client_assertion:
    issuer_uri: https://issuer.example.com
  claim_extraction:
    principal_expression: subject_token.sub
  authorization:
    type: opa
    opa:
      policy: {path: /bundle}
`)
	_, err := NewLoader().GetConfig(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "server.enduser.public_url")
}

func authorizationScalar(c ports.AuthorizationConfig, key string) any {
	switch key {
	case "type":
		return c.Type
	case "opa.policy.path":
		return c.OPA.Policy.Path
	case "opa.policy.config_file":
		return c.OPA.Policy.ConfigFile
	case "opa.package":
		return c.OPA.Package
	case "opa.decision":
		return c.OPA.Decision
	case "opa.startup_timeout":
		return c.OPA.StartupTimeout
	default:
		return c.OPA.EvaluationTimeout
	}
}

func setTokenExchangeOPAFile(t *testing.T, document string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "broker.yaml")
	require.NoError(t, os.WriteFile(path, []byte(document), 0600))
	t.Setenv("IDENTITY_BROKER_CONFIG_PATH", path)
}

func TestTokenExchangeClaimExtractionTimeoutWithOPA(t *testing.T) {
	for _, source := range []string{"file", "environment", "cli"} {
		t.Run(source, func(t *testing.T) {
			setMinimalConfigEnv(t)
			document := "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n"
			if source == "file" {
				document = "token_exchange:\n  claim_extraction:\n    evaluation_timeout: 500ms\n" + strings.TrimPrefix(document, "token_exchange:\n")
			}
			if source == "environment" {
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_CLAIM_EXTRACTION_EVALUATION_TIMEOUT", "500ms")
			}
			setTokenExchangeOPAFile(t, document)
			l := NewLoader()
			if source == "cli" {
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_CLAIM_EXTRACTION_EVALUATION_TIMEOUT", "2s")
				cmd := &cobra.Command{}
				name := "token_exchange.claim_extraction.evaluation_timeout"
				cmd.Flags().String(name, "", "")
				require.NoError(t, cmd.Flags().Set(name, "500ms"))
				l.SetCommand(cmd)
			}
			cfg, err := l.GetConfig(context.Background())
			require.NoError(t, err, "claim extraction keeps its own timeout when OPA replaces CEL authorization")
			assert.Equal(t, 500*time.Millisecond, cfg.TokenExchange.ClaimExtraction.EvaluationTimeout)
			assert.Equal(t, ports.CELAuthorizationConfig{}, cfg.TokenExchange.Authorization.CEL)
		})
	}
}

const combinedAuthorizationDocument = "token_exchange:\n  authorization:\n    type: cel+opa\n    cel: {expression: client_assertion.sub == 'private-value', evaluation_timeout: 200ms}\n    opa:\n      policy: {path: /bundle}\n"

func TestTokenExchangeCombinedTypeSources(t *testing.T) {
	evidence.ForTest(t, "configuration.policy.type-from-each-layer")
	want := ports.AuthorizationConfig{
		Type: "cel+opa",
		CEL:  ports.CELAuthorizationConfig{Expression: "client_assertion.sub == 'private-value'", EvaluationTimeout: 200 * time.Millisecond},
		OPA:  ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: "/bundle"}},
	}
	const prefix = "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_"
	for _, source := range []string{"file", "environment", "cli"} {
		t.Run(source, func(t *testing.T) {
			setMinimalConfigEnv(t)
			document := combinedAuthorizationDocument
			l := NewLoader()
			switch source {
			case "environment":
				document = strings.Replace(document, "cel+opa", "opa", 1)
				t.Setenv(prefix+"TYPE", "cel+opa")
			case "cli":
				document = strings.Replace(document, "cel+opa", "cel", 1)
				t.Setenv(prefix+"TYPE", "opa")
				cmd := &cobra.Command{}
				cmd.Flags().String("token_exchange.authorization.type", "", "")
				require.NoError(t, cmd.Flags().Set("token_exchange.authorization.type", "cel+opa"))
				l.SetCommand(cmd)
			}
			setTokenExchangeOPAFile(t, document)
			cfg, err := l.GetConfig(context.Background())
			require.NoError(t, err)
			assert.Equal(t, want, cfg.TokenExchange.Authorization)
		})
	}
}

func TestTokenExchangeCombinedTypeStartupErrors(t *testing.T) {
	const expression = "expression: client_assertion.sub == 'private-value'"
	for _, tc := range []struct{ name, old, replacement, key string }{
		{"missing expression", expression + ", ", "", "cel.expression"},
		{"empty expression", expression, `expression: ""`, "cel.expression"},
		{"whitespace expression", expression, `expression: " \t "`, "cel.expression"},
		{"no policy source", "{path: /bundle}", "{}", "opa.policy"},
		{"two policy sources", "{path: /bundle}", "{path: /bundle, config_file: /bootstrap}", "opa.policy"},
		{"CEL timeout too short", "200ms", "9ms", "cel.evaluation_timeout"},
		{"CEL timeout too long", "200ms", "5001ms", "cel.evaluation_timeout"},
		{"OPA timeout too long", "{path: /bundle}", "{path: /bundle}\n      evaluation_timeout: 5001ms", "opa.evaluation_timeout"},
		{"legacy OPA key", "{path: /bundle}", "{path: /bundle}\n      policy_url: private-value", "opa.policy_url"},
		{"reversed type", "type: cel+opa", "type: opa+cel", `type: must be "cel", "opa" or "cel+opa"`},
		{"uppercase type", "type: cel+opa", "type: CEL+OPA", `type: must be "cel", "opa" or "cel+opa"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setMinimalConfigEnv(t)
			require.Contains(t, combinedAuthorizationDocument, tc.old)
			setTokenExchangeOPAFile(t, strings.Replace(combinedAuthorizationDocument, tc.old, tc.replacement, 1))
			_, err := NewLoader().GetConfig(context.Background())
			require.ErrorContains(t, err, "token_exchange.authorization."+tc.key)
			assert.NotContains(t, err.Error(), "private-value")
		})
	}
}
