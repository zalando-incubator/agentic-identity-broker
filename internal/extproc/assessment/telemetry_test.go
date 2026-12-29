package assessment

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

func useMeter(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(previous) })
	return reader
}

type point struct {
	value      float64
	attributes map[string]string
}

func collect(t *testing.T, reader *sdkmetric.ManualReader) map[string][]point {
	t.Helper()
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &data))
	points := map[string][]point{}
	values := func(set attribute.Set) map[string]string {
		result := map[string]string{}
		for _, item := range set.ToSlice() {
			result[string(item.Key)] = item.Value.AsString()
		}
		return result
	}
	for _, scope := range data.ScopeMetrics {
		require.Equal(t, "extproc", scope.Scope.Name)
		for _, instrument := range scope.Metrics {
			require.NotEmpty(t, instrument.Description)
			require.NotEmpty(t, instrument.Unit)
			switch series := instrument.Data.(type) {
			case metricdata.Sum[int64]:
				for _, item := range series.DataPoints {
					points[instrument.Name] = append(points[instrument.Name], point{float64(item.Value), values(item.Attributes)})
				}
			case metricdata.Gauge[int64]:
				for _, item := range series.DataPoints {
					points[instrument.Name] = append(points[instrument.Name], point{float64(item.Value), values(item.Attributes)})
				}
			case metricdata.Histogram[float64]:
				for _, item := range series.DataPoints {
					points[instrument.Name] = append(points[instrument.Name], point{float64(item.Count), values(item.Attributes)})
				}
			default:
				t.Fatalf("instrument %s has an unknown kind", instrument.Name)
			}
		}
	}
	return points
}

func TestNewAssessor_WritesTheStartupEventInEachMode(t *testing.T) {
	for _, mode := range []config.AssessmentMode{"", config.AssessmentModeDisabled, config.AssessmentModeShadow, config.AssessmentModeGuidance, config.AssessmentModeAutoApprove} {
		var output bytes.Buffer
		cfg := testConfig("http://127.0.0.1:1/v1/decisions")
		cfg.Authorization.Assessment.Mode = mode
		assessor, err := NewAssessor(context.Background(), cfg, slog.New(slog.NewJSONHandler(&output, nil)))
		require.NoError(t, err)

		want := mode
		if mode == "" {
			want = config.AssessmentModeDisabled
		}
		assert.Equal(t, want != config.AssessmentModeDisabled, assessor.Enabled())
		var record map[string]any
		require.NoError(t, json.Unmarshal(output.Bytes(), &record), "one record")
		delete(record, "time")
		assert.Equal(t, map[string]any{
			"level": "INFO", "msg": "assessment question set loaded", "event": "assessment.question_set.loaded",
			"question_count": 5.0, "mode": string(want),
		}, record)
	}
	_, err := NewAssessor(context.Background(), testConfig(""), nil)
	require.Error(t, err)
	assert.False(t, (*Assessor)(nil).Enabled())
}

// Each sentinel is caller, server, operator, or endpoint text that no signal may contain.
var signalSentinels = []string{"sentinel-argument", "sentinel_name", "sentinel-definition", "sentinel-question", "sentinel-body", "sentinel-principal", "sentinel-credential"}

func TestAttempt_Telemetry(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	useTelemetry(t, sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	tests := map[string]struct {
		prepare func(*Assessor)
		handler http.HandlerFunc
		timeout time.Duration
		status  string
		reason  string
		failure string
		sent    bool
	}{
		"complete":   {nil, answerJourney, time.Second, "complete", "", "", true},
		"incomplete": {nil, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `"sentinel-body"`) }, time.Second, "incomplete", "", "", true},
		"endpoint failure": {nil, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "sentinel-body")
		}, time.Second, "unavailable", "endpoint", "endpoint", true},
		"timeout": {nil, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, 30 * time.Millisecond, "timeout", "", "timeout", true},
		"saturation": {func(a *Assessor) {
			for range maxModelRequests {
				a.client.inProgress <- struct{}{}
			}
		}, answerJourney, time.Second, "unavailable", "concurrency_limited", "concurrency_limited", false},
		"credential":         {func(a *Assessor) { _ = os.Remove(a.settings.CredentialFile) }, answerJourney, time.Second, "unavailable", "credential", "credential", false},
		"definition missing": {func(a *Assessor) { a.store.remove(testPartition("sentinel-principal"), testServer) }, answerJourney, time.Second, "definition_missing", "", "", false},
		"context too large":  {func(a *Assessor) { a.settings.MaxContextBytes = 1 }, answerJourney, time.Second, "context_too_large", "", "", false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			reader := useMeter(t)
			double := newDecisionDouble(t, tt.handler)
			credentialFile := filepath.Join(t.TempDir(), "credential")
			require.NoError(t, os.WriteFile(credentialFile, []byte("sentinel-credential"), 0o600))
			assessor := newAssessorFor(t, double.URL, func(c *config.AssessmentConfig) {
				c.RequestTimeout = tt.timeout
				c.Questions[0].Instructions = "sentinel-question"
				c.CredentialFile = credentialFile
			})
			partition := testPartition("sentinel-principal")
			assessor.store.apply(partition, testServer, parseTools(t, tool("sentinel_name", "sentinel-definition")))
			var logs bytes.Buffer
			assessor.logger = slog.New(slog.NewJSONHandler(&logs, nil))
			if tt.prepare != nil {
				tt.prepare(assessor)
			}
			ctx, parent := otel.Tracer("test").Start(context.Background(), "request")
			attempt := assessor.Assess(ctx, Call{partition, testServer, "sentinel_name", map[string]any{"a": "sentinel-argument"}})
			attempt.Finish(OutcomeHumanReview)
			attempt.Finish(OutcomeDenied)
			parent.End()

			var span, request sdktrace.ReadOnlySpan
			for _, ended := range recorder.Ended() {
				if ended.SpanContext().TraceID() != parent.SpanContext().TraceID() {
					continue
				}
				switch ended.Name() {
				case "extproc.assessment":
					require.Nil(t, span, "one span for each assessed call")
					span = ended
				case "http.request":
					request = ended
				}
				for _, sentinel := range signalSentinels {
					for _, item := range ended.Attributes() {
						assert.NotContains(t, item.Value.String(), sentinel)
					}
				}
			}
			require.NotNil(t, span)
			assert.Equal(t, trace.SpanKindInternal, span.SpanKind())
			assert.Equal(t, "extproc", span.InstrumentationScope().Name)
			assert.Equal(t, parent.SpanContext().SpanID(), span.Parent().SpanID())
			assert.Empty(t, span.Events())
			want := map[string]string{"assessment.status": tt.status, "assessment.outcome": "human_review"}
			counted := map[string]string{"assessment.status": tt.status, "assessment.outcome": "human_review"}
			if tt.reason != "" {
				want["assessment.unavailable_reason"], counted["assessment.unavailable_reason"] = tt.reason, tt.reason
			}
			if tt.failure != "" {
				want["error.type"] = tt.failure
			}
			got := map[string]string{}
			for _, item := range span.Attributes() {
				got[string(item.Key)] = item.Value.AsString()
			}
			assert.Equal(t, want, got)
			assert.Equal(t, tt.failure != "", span.Status().Code == codes.Error)

			if tt.failure == "" {
				assert.Empty(t, logs.String())
			} else {
				var record map[string]any
				require.NoError(t, json.Unmarshal(logs.Bytes(), &record), "one record")
				delete(record, "time")
				assert.Equal(t, map[string]any{"level": "WARN", "msg": "assessment model request failed",
					"event": "assessment.model_request.failed", "error_kind": tt.failure}, record)
			}

			points := collect(t, reader)
			assert.Equal(t, []point{{1, counted}}, points["extproc.assessment.requests"])
			if tt.sent {
				require.NotNil(t, request)
				sent := double.recorded()
				require.Len(t, sent, 1)
				assert.Equal(t, "Bearer sentinel-credential", sent[0].header.Get("Authorization"))
				assert.Equal(t, span.SpanContext().SpanID(), request.Parent().SpanID())
				assert.Equal(t, []point{{1, map[string]string{"assessment.status": tt.status}}}, points["extproc.assessment.model_request_duration"])
			} else {
				assert.Nil(t, request)
				assert.Empty(t, points["extproc.assessment.model_request_duration"])
			}
		})
	}
}

func TestAttempt_ACanceledCallIsNoFailure(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	useTelemetry(t, sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	reader := useMeter(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	double := newDecisionDouble(t, func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	assessor := newAssessorFor(t, double.URL, nil)
	var logs bytes.Buffer
	assessor.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	assessor.store.apply(testPartition("alice"), testServer, parseTools(t, tool("share", "Shares")))
	assessor.Assess(ctx, Call{testPartition("alice"), testServer, "share", nil}).Finish(OutcomeDenied)

	assert.Empty(t, logs.String())
	want := map[string]string{"assessment.status": "unavailable", "assessment.outcome": "denied", "assessment.unavailable_reason": "canceled"}
	ended := recorder.Ended()
	require.Len(t, ended, 2)
	span := ended[1]
	require.Equal(t, "extproc.assessment", span.Name())
	got := map[string]string{}
	for _, item := range span.Attributes() {
		got[string(item.Key)] = item.Value.AsString()
	}
	assert.Equal(t, want, got)
	assert.Equal(t, codes.Unset, span.Status().Code)
	assert.Equal(t, []point{{1, want}}, collect(t, reader)["extproc.assessment.requests"])
}

func TestListingTelemetry(t *testing.T) {
	reader := useMeter(t)
	assessor := newAssessorFor(t, "http://127.0.0.1:1", func(c *config.AssessmentConfig) { c.MaxListingBytes = 200 })
	observe := func(server, body string) {
		recorder := assessor.RecordListing(ListingRequest{Partition: testPartition("alice@example.com"), TargetServer: server, RequestID: json.Number("7")})
		recorder.Headers("200", "application/json", "")
		recorder.Write([]byte(body))
		assessor.FinishListing(context.Background(), recorder, true)
	}
	observe("drive", "no")
	observe("drive", strings.Repeat("a", 201))
	observe("", string(listingBody(`{"name":"a"}`)))
	observe("drive", string(listingBody(`{"name":"a"}`, `{"name":"b"}`)))

	points := collect(t, reader)
	assert.ElementsMatch(t, []point{
		{1, map[string]string{"assessment.listing_result": "not_parsed"}},
		{1, map[string]string{"assessment.listing_result": "too_large"}},
		{1, map[string]string{"assessment.listing_result": "ignored"}},
		{1, map[string]string{"assessment.listing_result": "stored"}},
	}, points["extproc.assessment.listings"])
	assert.Equal(t, []point{{2, map[string]string{}}}, points["extproc.assessment.tool_definitions"])
}
