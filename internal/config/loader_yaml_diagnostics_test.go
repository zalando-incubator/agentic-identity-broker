package config

import (
	"os"
	"path/filepath"
	"testing"

	domainconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadYAMLSyntaxDiagnostics(t *testing.T) {
	for _, skipCredentialFiles := range []bool{false, true} {
		name := "credential pre-pass"
		if skipCredentialFiles {
			name = "viper parser"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "malformed.yaml")
			require.NoError(t, os.WriteFile(path, []byte("server: [\n"), 0o600))
			t.Setenv("IDENTITY_BROKER_CONFIG_PATH", path)

			_, err := NewLoader().loadYAML(skipCredentialFiles)
			require.Error(t, err)
			var configErr *domainconfig.ConfigError
			require.ErrorAs(t, err, &configErr)
			assert.Equal(t, path, configErr.Value)
			assert.Equal(t, "valid YAML syntax", configErr.Expected)
			require.Error(t, configErr.Unwrap())
			assert.Contains(t, err.Error(), "yaml:")
			assert.Contains(t, err.Error(), "line 1")
			assert.NotContains(t, err.Error(), "%!")
		})
	}
}

func TestLoadYAMLReadDiagnostics(t *testing.T) {
	path := t.TempDir()
	t.Setenv("IDENTITY_BROKER_CONFIG_PATH", path)

	_, err := NewLoader().loadYAML(false)
	require.Error(t, err)
	var configErr *domainconfig.ConfigError
	require.ErrorAs(t, err, &configErr)
	assert.Equal(t, path, configErr.Value)
	assert.Equal(t, "readable configuration file", configErr.Expected)
	var pathErr *os.PathError
	require.ErrorAs(t, err, &pathErr)
	assert.Equal(t, "read", pathErr.Op)
	assert.NotContains(t, err.Error(), "valid YAML syntax")
}
