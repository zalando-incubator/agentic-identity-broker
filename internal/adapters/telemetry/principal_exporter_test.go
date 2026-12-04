package telemetry

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

// usePrincipalPolicy replaces the principal policy for one test. Tests that call it must not run
// in parallel.
func usePrincipalPolicy(t *testing.T, policy func(string) string) {
	t.Helper()
	previous := principalPolicy
	principalPolicy = policy
	t.Cleanup(func() { principalPolicy = previous })
}

func exportedAttributes(span tracetest.SpanStub) map[attribute.Key]attribute.Value {
	attrs := make(map[attribute.Key]attribute.Value, len(span.Attributes))
	for _, kv := range span.Attributes {
		attrs[kv.Key] = kv.Value
	}
	return attrs
}

func TestPrincipalSpanExporter_RendersReservedKeysInABatch(t *testing.T) {
	t.Parallel()

	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(newPrincipalSpanExporter(exporter, redactPolicy)))
	tracer := provider.Tracer("test")
	ctx := context.Background()

	_, first := tracer.Start(ctx, "first")
	first.SetAttributes(
		attribute.String("approval.principal", "alice@example.com"),
		attribute.String("approval.id", "approval-1"),
		attribute.String("subject.principal", "carol@example.com"),
		attribute.String("principal", "unreserved@example.com"),
		attribute.String("approval.principal_hint", "unreserved@example.com"),
		attribute.Int("count.principal", 3),
	)
	first.End()
	_, second := tracer.Start(ctx, "second")
	second.SetAttributes(attribute.String("approval.principal", "bob@example.com"))
	second.End()
	_, third := tracer.Start(ctx, "third")
	third.SetAttributes(attribute.String("approval.id", "approval-3"))
	third.End()
	require.NoError(t, provider.ForceFlush(ctx))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	spans := exporter.GetSpans()
	require.Len(t, spans, 3)
	assert.Equal(t, map[attribute.Key]attribute.Value{
		"approval.principal":      attribute.StringValue("redacted:alice@example.com"),
		"approval.id":             attribute.StringValue("approval-1"),
		"subject.principal":       attribute.StringValue("redacted:carol@example.com"),
		"principal":               attribute.StringValue("unreserved@example.com"),
		"approval.principal_hint": attribute.StringValue("unreserved@example.com"),
		"count.principal":         attribute.IntValue(3),
	}, exportedAttributes(spans[0]), "only string values under a key that ends in .principal are rendered")
	assert.Equal(t, attribute.StringValue("redacted:bob@example.com"), exportedAttributes(spans[1])["approval.principal"])
	assert.Equal(t, map[attribute.Key]attribute.Value{
		"approval.id": attribute.StringValue("approval-3"),
	}, exportedAttributes(spans[2]))
}

func TestPrincipalSpanExporter_IdentityPolicyExportsTheRecordedSpans(t *testing.T) {
	t.Parallel()

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	_, span := provider.Tracer("test").Start(context.Background(), "span")
	span.SetAttributes(attribute.String("approval.principal", "alice@example.com"))
	span.End()
	recorded := recorder.Ended()

	next := tracetest.NewInMemoryExporter()
	var received []sdktrace.ReadOnlySpan
	capture := exporterFunc(func(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
		received = spans
		return next.ExportSpans(ctx, spans)
	})
	require.NoError(t, newPrincipalSpanExporter(capture, identityPrincipalPolicy).ExportSpans(context.Background(), recorded))

	require.Len(t, received, 1)
	assert.Same(t, &recorded[0], &received[0], "the identity policy must pass the batch on without a copy")
}

// Other span processors share the recorded span, so rendering must copy its attributes.
func TestPrincipalSpanExporter_LeavesTheRecordedSpanUnchanged(t *testing.T) {
	t.Parallel()

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	_, span := provider.Tracer("test").Start(context.Background(), "span")
	span.SetAttributes(attribute.String("approval.principal", "alice@example.com"))
	span.End()
	recorded := recorder.Ended()

	exporter := tracetest.NewInMemoryExporter()
	require.NoError(t, newPrincipalSpanExporter(exporter, redactPolicy).ExportSpans(context.Background(), recorded))

	require.Len(t, exporter.GetSpans(), 1)
	assert.Equal(t, attribute.StringValue("redacted:alice@example.com"), exportedAttributes(exporter.GetSpans()[0])["approval.principal"])
	assert.Equal(t, []attribute.KeyValue{attribute.String("approval.principal", "alice@example.com")}, recorded[0].Attributes())
}

// exporterFunc is a span exporter that calls a function.
type exporterFunc func(context.Context, []sdktrace.ReadOnlySpan) error

func (f exporterFunc) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	return f(ctx, spans)
}

func (exporterFunc) Shutdown(context.Context) error { return nil }

// The OTLP trace exporters of the broker and ExtProc both reach the collector through
// buildTracerProvider, so the principal policy applies to both.
func TestBuildHTTPProviders_ExportsPrincipalsThroughThePolicy(t *testing.T) {
	usePrincipalPolicy(t, redactPolicy)

	bodies := make(chan []byte, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/v1/traces" {
			bodies <- body
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()

	cfg := minimalEnabledConfig("http")
	cfg.Exporter.Endpoint = collector.URL
	cfg.Metrics.Enabled = false
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tp, mp, lp, err := buildHTTPProviders(ctx, cfg, resource.Empty(), newTestLogger(new(bytes.Buffer)))
	require.NoError(t, err)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		assert.NoError(t, buildShutdown(tp, mp, lp)(shutdownCtx))
	}()

	_, span := tp.Tracer("test").Start(ctx, "approval.review")
	span.SetAttributes(attribute.String("approval.principal", "alice@example.com"))
	span.End()
	require.NoError(t, tp.ForceFlush(ctx))

	traces := new(coltracepb.ExportTraceServiceRequest)
	require.NoError(t, proto.Unmarshal(<-bodies, traces))
	require.Len(t, traces.ResourceSpans, 1)
	require.Len(t, traces.ResourceSpans[0].ScopeSpans, 1)
	require.Len(t, traces.ResourceSpans[0].ScopeSpans[0].Spans, 1)
	exported := traces.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes
	require.Len(t, exported, 1)
	assert.Equal(t, "approval.principal", exported[0].Key)
	assert.Equal(t, "redacted:alice@example.com", exported[0].Value.GetStringValue())
}
