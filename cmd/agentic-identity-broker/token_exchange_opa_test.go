package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenExchangeOPAFlags(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"type", "opa"}, {"opa.policy.config_file", "/cli/bootstrap"}, {"opa.policy.path", "/cli/bundle"},
		{"opa.package", "cli.policy"}, {"opa.decision", "cli_result"}, {"opa.startup_timeout", "4s"}, {"opa.evaluation_timeout", "40ms"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			name := "token_exchange.authorization." + tc.key
			flag := rootCmd.PersistentFlags().Lookup(name)
			require.NotNil(t, flag)
			previous, changed := flag.Value.String(), flag.Changed
			t.Cleanup(func() { require.NoError(t, flag.Value.Set(previous)); flag.Changed = changed })
			document := "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /file/bundle}\n"
			if tc.key == "opa.policy.config_file" {
				document = strings.ReplaceAll(document, "path: /file/bundle", "config_file: /file/bootstrap")
			}
			prepareTokenExchangeOPACommand(t, document)
			if tc.key != "type" && !strings.HasPrefix(tc.key, "opa.policy.") {
				t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_"+strings.ToUpper(strings.ReplaceAll(tc.key, ".", "_")), tc.value)
			}
			require.NoError(t, rootCmd.ParseFlags([]string{"--" + name + "=" + tc.value}))
			loader := config.NewLoader()
			loader.SetCommand(rootCmd)
			cfg, err := loader.GetConfig(context.Background())
			require.NoError(t, err)
			switch tc.key {
			case "type":
				assert.Equal(t, tc.value, cfg.TokenExchange.Authorization.Type)
			case "opa.policy.path":
				assert.Equal(t, tc.value, cfg.TokenExchange.Authorization.OPA.Policy.Path)
			case "opa.policy.config_file":
				assert.Equal(t, tc.value, cfg.TokenExchange.Authorization.OPA.Policy.ConfigFile)
			case "opa.package":
				assert.Equal(t, tc.value, cfg.TokenExchange.Authorization.OPA.Package)
			case "opa.decision":
				assert.Equal(t, tc.value, cfg.TokenExchange.Authorization.OPA.Decision)
			case "opa.startup_timeout":
				assert.Equal(t, 4*time.Second, cfg.TokenExchange.Authorization.OPA.StartupTimeout)
			case "opa.evaluation_timeout":
				assert.Equal(t, 40*time.Millisecond, cfg.TokenExchange.Authorization.OPA.EvaluationTimeout)
			}
		})
	}
}

func TestTokenExchangeCombinedTypeFlag(t *testing.T) {
	const name = "token_exchange.authorization.type"
	flag := rootCmd.PersistentFlags().Lookup(name)
	require.NotNil(t, flag)
	previous, changed := flag.Value.String(), flag.Changed
	t.Cleanup(func() { require.NoError(t, flag.Value.Set(previous)); flag.Changed = changed })
	prepareTokenExchangeOPACommand(t, "token_exchange:\n  authorization:\n    type: opa\n    cel: {expression: \"false\"}\n    opa:\n      policy: {path: /file/bundle}\n")
	require.NoError(t, rootCmd.ParseFlags([]string{"--" + name + "=cel+opa"}))
	loader := config.NewLoader()
	loader.SetCommand(rootCmd)
	cfg, err := loader.GetConfig(context.Background())
	require.NoError(t, err)
	assert.Equal(t, ports.AuthorizationConfig{
		Type: "cel+opa", CEL: ports.CELAuthorizationConfig{Expression: "false"},
		OPA: ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: "/file/bundle"}},
	}, cfg.TokenExchange.Authorization)
}

func TestTokenExchangeOPAFlagsZeroAndUnset(t *testing.T) {
	for _, key := range []string{"startup_timeout", "evaluation_timeout"} {
		t.Run(key, func(t *testing.T) {
			name := "token_exchange.authorization.opa." + key
			flag := rootCmd.PersistentFlags().Lookup(name)
			require.NotNil(t, flag)
			previous, changed := flag.Value.String(), flag.Changed
			t.Cleanup(func() { require.NoError(t, flag.Value.Set(previous)); flag.Changed = changed })
			require.NoError(t, flag.Value.Set("0s"))
			flag.Changed = false
			prepareTokenExchangeOPACommand(t, "token_exchange:\n  authorization:\n    opa: {}\n")
			loader := config.NewLoader()
			loader.SetCommand(rootCmd)
			cfg, err := loader.GetConfig(context.Background())
			require.NoError(t, err)
			assert.Equal(t, ports.TokenExchangeOPAConfig{}, cfg.TokenExchange.Authorization.OPA)
			prepareTokenExchangeOPACommand(t, "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {path: /bundle}\n      "+key+": 2s\n")
			t.Setenv("IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"+strings.ToUpper(key), "1s")
			require.NoError(t, rootCmd.ParseFlags([]string{"--" + name + "=0s"}))
			loader = config.NewLoader()
			loader.SetCommand(rootCmd)
			cfg, err = loader.GetConfig(context.Background())
			require.NoError(t, err)
			if key == "startup_timeout" {
				assert.Zero(t, cfg.TokenExchange.Authorization.OPA.StartupTimeout)
				assert.Equal(t, 30*time.Second, cfg.TokenExchange.Authorization.OPA.EffectiveStartupTimeout())
			} else {
				assert.Zero(t, cfg.TokenExchange.Authorization.OPA.EvaluationTimeout)
				assert.Equal(t, 100*time.Millisecond, cfg.TokenExchange.Authorization.OPA.EffectiveEvaluationTimeout())
			}
		})
	}
}

func TestTokenExchangeOPAFlagFailuresAreValueFree(t *testing.T) {
	for _, key := range []string{"policy.path", "policy.config_file", "startup_timeout", "evaluation_timeout", "package", "decision"} {
		t.Run(key, func(t *testing.T) {
			name := "token_exchange.authorization.opa." + key
			flag := rootCmd.PersistentFlags().Lookup(name)
			require.NotNil(t, flag)
			previous, changed := flag.Value.String(), flag.Changed
			t.Cleanup(func() { require.NoError(t, flag.Value.Set(previous)); flag.Changed = changed })
			policy := "path: /bundle"
			if key == "policy.config_file" {
				policy = "config_file: /bootstrap"
			}
			prepareTokenExchangeOPACommand(t, "token_exchange:\n  authorization:\n    type: opa\n    opa:\n      policy: {"+policy+"}\n")
			err := rootCmd.ParseFlags([]string{"--" + name + "=private-value"})
			if err == nil {
				loader := config.NewLoader()
				loader.SetCommand(rootCmd)
				_, err = loader.GetConfig(context.Background())
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), name)
			assert.NotContains(t, err.Error(), "private-value")
		})
	}
}

func prepareTokenExchangeOPACommand(t *testing.T, document string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "broker.yaml")
	require.NoError(t, os.WriteFile(path, []byte(document), 0600))
	setBrokerConfigPath(t, path)
	t.Setenv("IDENTITY_BROKER_JWE_SIGNING_KEY", brokerTestKey)
	t.Setenv("IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY", brokerTestKey)
	t.Setenv("IDENTITY_BROKER_STORAGE_POSTGRES_URL", "postgresql://user:pass@localhost:5432/testdb")
	t.Setenv("IDENTITY_BROKER_SERVER_ENDUSER_AUTHENTICATION_PREAUTH_PRINCIPAL_HEADER_NAME", "X-Remote-User")
	t.Setenv("IDENTITY_BROKER_SERVER_ADMIN_AUTHENTICATION_PREAUTH_PRINCIPAL_HEADER_NAME", "X-Remote-User")
	t.Setenv("IDENTITY_BROKER_OAUTH2_AUTH_SERVER_MODE", "local")
}
