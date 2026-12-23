package opa

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func writeToken(t *testing.T, path, token string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(token), 0o600))
}

func TestTokenPluginReadsTheTokenBeforeEveryRequest(t *testing.T) {
	var logs bytes.Buffer
	path := filepath.Join(t.TempDir(), "token")
	writeToken(t, path, "SYNTHETIC-TOKEN-ONE\n")
	plugin := &tokenPlugin{cfg: tokenFileConfig{path: path, scheme: "Bearer"}, telemetry: newConsumerTelemetry(ImpersonationConsumer, slog.New(slog.NewJSONHandler(&logs, nil)))}

	prepare := func() (string, error) {
		req := httptest.NewRequest(http.MethodGet, "https://bundles.example.com/b.tar.gz", nil)
		err := plugin.Prepare(req)
		return req.Header.Get("Authorization"), err
	}
	header, err := prepare()
	require.NoError(t, err)
	assert.Equal(t, "Bearer SYNTHETIC-TOKEN-ONE", header)

	writeToken(t, path, "SYNTHETIC-TOKEN-TWO")
	header, err = prepare()
	require.NoError(t, err)
	assert.Equal(t, "Bearer SYNTHETIC-TOKEN-TWO", header, "rotation applies without a restart")

	writeToken(t, path, "  ")
	_, err = prepare()
	require.ErrorIs(t, err, errTokenUnavailable)
	_, err = prepare()
	require.ErrorIs(t, err, errTokenUnavailable)
	assert.Equal(t, 1, strings.Count(logs.String(), "oauth2_server.impersonation_policy.token_unavailable"), "rate-limited")
	assert.Contains(t, logs.String(), `"reason":"empty"`)
	assert.NotContains(t, logs.String(), "SYNTHETIC-TOKEN")
}

func TestTokenPluginRejectsALinkOutsideItsDirectory(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "other-credential")
	writeToken(t, outside, "OTHER-SECRET")
	path := filepath.Join(dir, "token")
	require.NoError(t, os.Symlink(outside, path))
	plugin := &tokenPlugin{cfg: tokenFileConfig{path: path, scheme: "Bearer"}, telemetry: newConsumerTelemetry(ImpersonationConsumer, discardLogger())}
	req := httptest.NewRequest(http.MethodGet, "https://bundles.example.com/b.tar.gz", nil)
	require.ErrorIs(t, plugin.Prepare(req), errTokenUnavailable)
	assert.Empty(t, req.Header.Get("Authorization"))
}

func TestTokenPluginFailsClosedAfterInvalidRotationAndRecovers(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "token")
			plugin := &tokenPlugin{cfg: tokenFileConfig{path: path, scheme: "Bearer"}, telemetry: newConsumerTelemetry(consumer, discardLogger())}
			for _, tc := range []struct{ name, token string }{
				{"empty", " \n"}, {"oversize", strings.Repeat("a", maxTokenBytes+1)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					writeToken(t, path, "VALID-FIRST")
					req := httptest.NewRequest(http.MethodGet, "https://bundles.example.com/policy", nil)
					require.NoError(t, plugin.Prepare(req))
					assert.Equal(t, "Bearer VALID-FIRST", req.Header.Get("Authorization"))
					writeToken(t, path, tc.token)
					invalid := httptest.NewRequest(http.MethodGet, "https://bundles.example.com/policy", nil)
					require.ErrorIs(t, plugin.Prepare(invalid), errTokenUnavailable)
					assert.Empty(t, invalid.Header.Get("Authorization"), "an invalid rotation must not reuse the previous token")
					writeToken(t, path, "VALID-RECOVERED")
					require.NoError(t, plugin.Prepare(invalid))
					assert.Equal(t, "Bearer VALID-RECOVERED", invalid.Header.Get("Authorization"))
				})
			}
		})
	}
}

func TestManagedSourceResolvesTheTokenPluginThroughTheSDK(t *testing.T) {
	server := newBundleServer(t)
	server.set(func(s *bundleServer) { s.token = "T1" })
	server.publish(t, "impersonation", "r1", map[string]string{"/p.rego": allowPolicy}, governance(true))
	path := filepath.Join(t.TempDir(), "token")
	writeToken(t, path, "T1")
	bootstrap := server.bootstrap(t, "    credentials:\n      plugin: aib_bearer_token_file\nplugins:\n  aib_bearer_token_file:\n    path: "+path+"\n", "impersonation")
	src := startManaged(t, bootstrap, admitAll, governedDecision)
	require.NoError(t, awaitReady(t, src, 10*time.Second), "OPA resolves credentials.plugin through sdk.Options.Plugins")

	server.set(func(s *bundleServer) { s.token = "T2" })
	server.publish(t, "impersonation", "r2", map[string]string{"/p.rego": allowPolicy}, governance(false))
	time.Sleep(1500 * time.Millisecond)
	assert.Equal(t, "impersonation=r1", src.Current().Label(), "a rejected token keeps the active revision")
	writeToken(t, path, "T2")
	require.Eventually(t, func() bool { return src.Current().Label() == "impersonation=r2" }, 10*time.Second, 50*time.Millisecond)
	assert.Equal(t, ports.PolicyDeny, evaluate(t, src.Current()))
}
