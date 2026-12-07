package approval

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type pendingCountsStub struct {
	ports.ToolApprovalMetricsRepository
	counts map[id.AgentID]int
	err    error
}

func (s *pendingCountsStub) CountPendingByAgent(context.Context) (map[id.AgentID]int, error) {
	return s.counts, s.err
}

// approval.pending reports the stored count of each agent with agent_id as its only attribute
// (coding-standards/OPENTELEMETRY.md section 5.3). A failed count reports nothing and logs the
// error kind.
func TestPendingMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	t.Cleanup(func() {
		otel.SetMeterProvider(previous)
		_ = provider.Shutdown(context.Background())
	})

	agentID := id.NewAgentID()
	otherAgentID := id.NewAgentID()
	repo := &pendingCountsStub{counts: map[id.AgentID]int{agentID: 2, otherAgentID: 1}}
	var logs bytes.Buffer
	metrics := NewPendingMetrics(repo, slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { _ = metrics.Close() })

	collect := func() []metricdata.Metrics {
		t.Helper()
		var resourceMetrics metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(context.Background(), &resourceMetrics))
		var got []metricdata.Metrics
		for _, scope := range resourceMetrics.ScopeMetrics {
			got = append(got, scope.Metrics...)
		}
		return got
	}
	pendingPoints := func() []metricdata.DataPoint[int64] {
		t.Helper()
		for _, m := range collect() {
			if m.Name == "approval.pending" {
				gauge, ok := m.Data.(metricdata.Gauge[int64])
				require.True(t, ok, "approval.pending must be an Int64 gauge, got %T", m.Data)
				return gauge.DataPoints
			}
		}
		return nil
	}

	got := collect()
	require.Len(t, got, 1)
	assert.Equal(t, "approval.pending", got[0].Name)
	assert.Equal(t, "Pending, unexpired tool approvals by agent", got[0].Description)
	assert.Equal(t, "{approval}", got[0].Unit)
	values := map[string]int64{}
	for _, point := range pendingPoints() {
		agent, ok := point.Attributes.Value("agent_id")
		require.True(t, ok)
		assert.Equal(t, attribute.NewSet(attribute.String("agent_id", agent.AsString())), point.Attributes)
		values[agent.AsString()] = point.Value
	}
	assert.Equal(t, map[string]int64{agentID.String(): 2, otherAgentID.String(): 1}, values)

	repo.counts = map[id.AgentID]int{otherAgentID: 1}
	require.Len(t, pendingPoints(), 1, "an agent without pending approvals has no point")

	repo.counts, repo.err = nil, storage.NewStorageError("CountPendingToolApprovalsByAgent", storage.ErrorKindTimeout, nil, "operation exceeded timeout")
	assert.Empty(t, pendingPoints())
	assert.Contains(t, logs.String(), `"msg":"pending approval count failed","error_kind":"timeout"`)

	repo.counts, repo.err = map[id.AgentID]int{agentID: 1}, nil
	require.NoError(t, metrics.Close())
	require.NoError(t, metrics.Close())
	assert.Empty(t, pendingPoints(), "Close unregisters the callback")
}
