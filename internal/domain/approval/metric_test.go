package approval

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// approvals_pending_total counts pending approvals with agent_id as its only attribute
// (coding-standards/OPENTELEMETRY.md section 5.3).
func TestService_PendingApprovalsMetric(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	t.Cleanup(func() {
		otel.SetMeterProvider(previous)
		_ = provider.Shutdown(context.Background())
	})

	principal := id.Principal("user@example.com")
	agentID := id.NewAgentID()
	svc := NewService(newMockApprovalRepo(), nil, nil, &mockSyncStateRepo{}, nil, NewApprovalRateLimiter(50, 10),
		NewApprovalSyncBroadcaster(0), 10*time.Minute, "https://broker.example.com", slog.New(slog.DiscardHandler))
	ctx := context.Background()
	create := func(tool string) id.ApprovalID {
		created, err := svc.CreatePendingApproval(ctx, CreateApprovalRequest{
			Principal: principal, AgentID: agentID, ToolName: tool, Arguments: map[string]any{"repo": "acme/app"},
		})
		require.NoError(t, err)
		return created.Approval.ID
	}
	approved := create("create_pull_request")
	denied := create("merge_pull_request")
	create("delete_branch")
	_, err := svc.ApproveApproval(ctx, approved, principal, ApproveRequest{Persistence: storage.ApprovalPersistenceOnce})
	require.NoError(t, err)
	_, err = svc.DenyApproval(ctx, denied, principal, nil)
	require.NoError(t, err)

	var resourceMetrics metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &resourceMetrics))
	require.Len(t, resourceMetrics.ScopeMetrics, 1)
	require.Len(t, resourceMetrics.ScopeMetrics[0].Metrics, 1)
	pending := resourceMetrics.ScopeMetrics[0].Metrics[0]
	assert.Equal(t, "approvals_pending_total", pending.Name)
	assert.Equal(t, "Number of pending tool approvals", pending.Description)
	assert.Equal(t, "{approval}", pending.Unit)
	sum, ok := pending.Data.(metricdata.Sum[int64])
	require.True(t, ok, "approvals_pending_total must be an Int64 up-down counter")
	require.Len(t, sum.DataPoints, 1)
	assert.Equal(t, attribute.NewSet(attribute.String("agent_id", agentID.String())), sum.DataPoints[0].Attributes)
	assert.Equal(t, int64(1), sum.DataPoints[0].Value, "three created, one approved, one denied")
}
