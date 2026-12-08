package opa

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestAwaitReadyEndsOnACancelledWaitWithoutAStartupFailure(t *testing.T) {
	newPending := func(t *testing.T, logs *bytes.Buffer) ports.ImpersonationPolicySource {
		t.Helper()
		server := newBundleServer(t)
		src, err := NewImpersonationPolicySource(ports.ImpersonationOPAEngineConfig{
			Policy: ports.ImpersonationOPAPolicyLocation{ConfigFile: server.bootstrap(t, "", "impersonation")},
		}, []ports.ImpersonationPolicyDecisionRef{governedDecision}, admitAll, slog.New(slog.NewJSONHandler(logs, nil)))
		require.NoError(t, err)
		t.Cleanup(func() { src.Stop(context.Background()) })
		return src
	}

	t.Run("a shutdown cancels the wait", func(t *testing.T) {
		var logs bytes.Buffer
		src := newPending(t, &logs)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(100*time.Millisecond, cancel)
		err := src.AwaitReady(ctx)
		require.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, logs.String(), "startup_failed")
	})

	t.Run("the bound ends the wait", func(t *testing.T) {
		var logs bytes.Buffer
		src := newPending(t, &logs)
		err := awaitReady(t, src, 100*time.Millisecond)
		var notReady *ports.ImpersonationPolicyNotReadyError
		require.ErrorAs(t, err, &notReady)
		assert.Contains(t, logs.String(), `"event":"oauth2_server.impersonation_policy.startup_failed"`)
		assert.Contains(t, logs.String(), `"reason":"timeout"`)
	})
}
