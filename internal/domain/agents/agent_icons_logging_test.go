package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestAgentIconWriteSignalsExcludeSource(t *testing.T) {
	ctx := context.Background()
	spans := tracetest.NewSpanRecorder()
	traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	oldTraces, oldMeters := otel.GetTracerProvider(), otel.GetMeterProvider()
	otel.SetTracerProvider(traces)
	otel.SetMeterProvider(meters)
	t.Cleanup(func() {
		otel.SetTracerProvider(oldTraces)
		otel.SetMeterProvider(oldMeters)
		require.NoError(t, traces.Shutdown(ctx))
		require.NoError(t, meters.Shutdown(ctx))
	})
	ctx, parent := traces.Tracer("agent-icon-safety-test").Start(ctx, "agent_icon_write_test")
	const sentinel = "PRIVATE_AGENT_ICON_SENTINEL"
	const accepted = `<svg xmlns="http://www.w3.org/2000/svg"><text>` + sentinel + `</text></svg>`
	const rejected = `<svg xmlns="http://www.w3.org/2000/svg"><script>` + sentinel + `</script></svg>`
	for _, branch := range []string{"create", "update", "reconcile create", "reconcile update", "reconcile no-op"} {
		for _, invalid := range []bool{false, true} {
			t.Run(branch+map[bool]string{false: "/accepted", true: "/rejected"}[invalid], func(t *testing.T) {
				repo := newMockAgentRepo()
				existing := desiredAgent()
				existing.ID, existing.ExternalID, existing.IconSVG = id.NewAgentID(), ptr.To(id.ExternalID("registry")), ptr.To(accepted)
				repo.agents[existing.ID] = existing.Copy()
				repo.listByExternalIDFn = func(_ context.Context, key id.ExternalID) ([]*storage.Agent, error) {
					if key == "registry" {
						return []*storage.Agent{existing.Copy()}, nil
					}
					return nil, nil
				}
				var logs bytes.Buffer
				svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), false, nil)
				desired := existing.Copy()
				desired.ID, desired.ExternalID = id.AgentID{}, nil
				desired.IconSVG = ptr.To(accepted)
				if branch != "reconcile no-op" {
					desired.Description = "new definition"
				}
				if invalid {
					desired.IconSVG = ptr.To(rejected)
				}
				var err error
				switch branch {
				case "create":
					err = svc.Create(ctx, desired)
				case "update":
					err = svc.Update(ctx, existing.ID, desired, UpdateInput{IconSVGPresent: true})
				default:
					key := id.ExternalID("registry")
					if branch == "reconcile create" {
						key = "new-registry"
					}
					_, outcome, reconcileErr := svc.ReconcileByExternalID(ctx, key, desired, ReconcileInput{IconSVGPresent: true})
					err = reconcileErr
					if !invalid && branch == "reconcile no-op" {
						assert.Equal(t, ReconcileUnchanged, outcome)
					}
				}
				if invalid {
					require.Error(t, err)
					assert.NotContains(t, err.Error(), sentinel)
					assert.Empty(t, logs.String(), "rejected domain writes emit no mutation record")
				} else {
					require.NoError(t, err)
					if branch == "reconcile no-op" {
						assert.Empty(t, logs.String())
					} else {
						event := "agents.agent.updated"
						if branch == "create" || branch == "reconcile create" {
							event = "agents.agent.created"
						}
						assert.Contains(t, logs.String(), `"event":"`+event+`"`)
						assert.Contains(t, logs.String(), `"agent_id":`)
					}
				}
				assert.NotContains(t, logs.String(), sentinel)
				assert.NotContains(t, logs.String(), "icon_svg")
				assert.NotContains(t, logs.String(), "<svg")
			})
		}
	}
	parent.End()
	spanData, err := json.Marshal(tracetest.SpanStubsFromReadOnlySpans(spans.Ended()))
	require.NoError(t, err)
	assert.NotContains(t, string(spanData), sentinel, "span names, attributes, events and status cannot contain source")
	var metrics metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &metrics))
	metricData, err := json.Marshal(metrics)
	require.NoError(t, err)
	assert.NotContains(t, string(metricData), sentinel, "metric attributes cannot contain source")
	assert.Len(t, spans.Ended(), 1, "Agent writes must not add tracing beyond the test caller span")
	assert.Empty(t, metrics.ScopeMetrics, "Agent writes must not add metrics")
}
