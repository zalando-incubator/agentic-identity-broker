package assessment

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

type recordedRequest struct {
	method, path string
	header       http.Header
	body         []byte
}

type decisionDouble struct {
	*httptest.Server
	mu       sync.Mutex
	requests []recordedRequest
}

func newDecisionDouble(t *testing.T, handler http.HandlerFunc) *decisionDouble {
	t.Helper()
	double := &decisionDouble{}
	double.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		double.mu.Lock()
		double.requests = append(double.requests, recordedRequest{r.Method, r.URL.Path, r.Header.Clone(), body})
		double.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(double.Close)
	return double
}

func (d *decisionDouble) recorded() []recordedRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]recordedRequest(nil), d.requests...)
}

func answerJourney(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, journeyResponse)
}

func newTestClient(t *testing.T, endpoint string, change func(*config.AssessmentConfig)) *modelClient {
	t.Helper()
	cfg := testConfig(endpoint + "/v1/decisions")
	if change != nil {
		change(&cfg.Authorization.Assessment)
	}
	client, err := newModelClient(cfg)
	require.NoError(t, err)
	t.Cleanup(client.http.CloseIdleConnections)
	return client
}

func TestClient_RequestShape(t *testing.T) {
	useTelemetry(t, tracenoop.NewTracerProvider())
	double := newDecisionDouble(t, answerJourney)
	client := newTestClient(t, double.URL, nil)
	result := client.ask(context.Background(), []byte(journeyContext))
	assert.Equal(t, StatusComplete, result.assessment.Status)
	assert.True(t, result.sent)

	requests := double.recorded()
	require.Len(t, requests, 1)
	assert.Equal(t, http.MethodPost, requests[0].method)
	assert.Equal(t, "/v1/decisions", requests[0].path)
	var names []string
	for name := range requests[0].header {
		names = append(names, name)
	}
	assert.ElementsMatch(t, []string{"Content-Type", "Accept", "Content-Length", "User-Agent", "Accept-Encoding"}, names)
	assert.Equal(t, "application/json", requests[0].header.Get("Content-Type"))
	assert.Equal(t, "application/json", requests[0].header.Get("Accept"))

	var body struct {
		Model string `json:"model"`
		Input []struct {
			Role    string              `json:"role"`
			Content []map[string]string `json:"content"`
		} `json:"input"`
		Questions []json.RawMessage `json:"questions"`
	}
	require.NoError(t, json.Unmarshal(requests[0].body, &body))
	assert.Equal(t, "jev-1.14.0", body.Model)
	require.Len(t, body.Input, 1)
	assert.Equal(t, "user", body.Input[0].Role)
	assert.Equal(t, []map[string]string{
		{"type": "input_text", "text": framing},
		{"type": "input_text", "text": journeyContext},
	}, body.Input[0].Content)

	questions := config.DefaultAssessmentQuestions()
	require.Len(t, body.Questions, len(questions))
	for index, question := range questions {
		want := map[string]any{"type": string(question.Type), "name": question.Name, "instructions": question.Instructions}
		if question.Type == config.AssessmentQuestionPredicate {
			want["instructions"] = question.Instructions + " Yes: " + question.YesWhen + " No: " + question.NoWhen
		} else {
			levels := []any{}
			for _, level := range question.Levels {
				levels = append(levels, map[string]any{"label": level.Label, "description": level.Description})
			}
			want["levels"] = levels
		}
		var got map[string]any
		require.NoError(t, json.Unmarshal(body.Questions[index], &got))
		assert.Equal(t, want, got)
	}
}

func TestClient_UnusableResponses(t *testing.T) {
	tests := map[string]struct {
		handler http.HandlerFunc
		status  Status
		reason  UnavailableReason
	}{
		"server error": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }, StatusUnavailable, ReasonEndpoint},
		"other success status": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, journeyResponse)
		}, StatusUnavailable, ReasonEndpoint},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
		}, StatusUnavailable, ReasonEndpoint},
		"closed connection": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, StatusUnavailable, ReasonEndpoint},
		"cut body": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = io.WriteString(w, `{"model":`)
		}, StatusUnavailable, ReasonEndpoint},
		"invalid body": {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "no") }, StatusIncomplete, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			double := newDecisionDouble(t, tt.handler)
			result := newTestClient(t, double.URL, nil).ask(context.Background(), []byte("{}"))
			assert.Equal(t, tt.status, result.assessment.Status)
			assert.Equal(t, tt.reason, result.reason)
			assert.True(t, result.sent)
			assert.Len(t, double.recorded(), 1, "ExtProc makes one attempt")
			assert.Len(t, result.assessment.Answers, 5)
			for _, answer := range result.assessment.Answers {
				assert.Equal(t, AnswerMissing, answer.Status)
			}
		})
	}
}

func TestClient_ResponseSizeLimit(t *testing.T) {
	for size, status := range map[int]Status{maxResponseBytes: StatusComplete, maxResponseBytes + 1: StatusUnavailable} {
		double := newDecisionDouble(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, journeyResponse+strings.Repeat(" ", size-len(journeyResponse)))
		})
		result := newTestClient(t, double.URL, nil).ask(context.Background(), []byte("{}"))
		assert.Equal(t, status, result.assessment.Status, "%d bytes", size)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClient_Deadline(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	beforeHeaders := func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}
	tests := map[string]http.HandlerFunc{
		"before the headers": beforeHeaders,
		"inside the body": func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"model":`)
			_ = http.NewResponseController(w).Flush()
			beforeHeaders(w, r)
		},
	}
	for name, handler := range tests {
		t.Run(name, func(t *testing.T) {
			double := newDecisionDouble(t, handler)
			client := newTestClient(t, double.URL, func(c *config.AssessmentConfig) { c.RequestTimeout = 50 * time.Millisecond })
			result := client.ask(context.Background(), []byte("{}"))
			assert.Equal(t, StatusTimeout, result.assessment.Status)
			assert.Empty(t, result.reason)
			assert.Len(t, double.recorded(), 1)
		})
	}

	t.Run("answers after the deadline", func(t *testing.T) {
		client := newTestClient(t, "http://decisions.example", func(c *config.AssessmentConfig) { c.RequestTimeout = 10 * time.Millisecond })
		client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(journeyResponse)), Request: r}, nil
		})
		result := client.ask(context.Background(), []byte("{}"))
		assert.Equal(t, newAssessment(StatusTimeout, client.settings.Questions), result.assessment)
		assert.Empty(t, result.reason)
		assert.True(t, result.sent)
	})

	t.Run("answers validated past the deadline", func(t *testing.T) {
		client := newTestClient(t, "http://decisions.example", func(c *config.AssessmentConfig) { c.RequestTimeout = 2 * time.Millisecond })
		client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			require.True(t, ok)
			for time.Now().Before(deadline) {
				time.Sleep(100 * time.Microsecond)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(journeyResponse)), Request: r}, nil
		})
		result := client.ask(context.Background(), []byte("{}"))
		assert.Equal(t, newAssessment(StatusTimeout, client.settings.Questions), result.assessment)
		assert.Empty(t, result.reason)
		assert.True(t, result.sent)
	})

	t.Run("canceled call", func(t *testing.T) {
		double := newDecisionDouble(t, beforeHeaders)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		result := newTestClient(t, double.URL, nil).ask(ctx, []byte("{}"))
		assert.Equal(t, StatusUnavailable, result.assessment.Status)
		assert.Equal(t, ReasonCanceled, result.reason)
	})
}

func TestClient_ReadsTheCredentialForEachRequest(t *testing.T) {
	double := newDecisionDouble(t, answerJourney)
	path := filepath.Join(t.TempDir(), "credential")
	client := newTestClient(t, double.URL, func(c *config.AssessmentConfig) { c.CredentialFile = path })
	ask := func(content string) modelResult {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return client.ask(context.Background(), []byte("{}"))
	}

	for content, want := range map[string]string{"first\n": "Bearer first", " \tsecond\r\n": "Bearer second", strings.Repeat("a", 4096): "Bearer " + strings.Repeat("a", 4096)} {
		require.Equal(t, StatusComplete, ask(content).assessment.Status)
		requests := double.recorded()
		assert.Equal(t, want, requests[len(requests)-1].header.Get("Authorization"))
	}

	sent := len(double.recorded())
	unusable := map[string]func() modelResult{
		"empty":     func() modelResult { return ask(" \n") },
		"two lines": func() modelResult { return ask("first\nsecond") },
		"large":     func() modelResult { return ask(strings.Repeat("a", 4097)) },
		"missing": func() modelResult {
			_ = os.Remove(path)
			return client.ask(context.Background(), []byte("{}"))
		},
	}
	for name, request := range unusable {
		t.Run(name, func(t *testing.T) {
			result := request()
			assert.Equal(t, StatusUnavailable, result.assessment.Status)
			assert.Equal(t, ReasonCredential, result.reason)
			assert.False(t, result.sent)
			assert.Len(t, double.recorded(), sent)
		})
	}
}

func TestClient_LimitsTheRequestsInProgress(t *testing.T) {
	var arrived sync.WaitGroup
	arrived.Add(maxModelRequests)
	release := make(chan struct{})
	double := newDecisionDouble(t, func(w http.ResponseWriter, r *http.Request) {
		arrived.Done()
		<-release
		answerJourney(w, r)
	})
	client := newTestClient(t, double.URL, func(c *config.AssessmentConfig) { c.RequestTimeout = 30 * time.Second })

	var complete atomic.Int32
	var done sync.WaitGroup
	for range maxModelRequests {
		done.Go(func() {
			if client.ask(context.Background(), []byte("{}")).assessment.Status == StatusComplete {
				complete.Add(1)
			}
		})
	}
	arrived.Wait()
	result := client.ask(context.Background(), []byte("{}"))
	assert.Equal(t, StatusUnavailable, result.assessment.Status)
	assert.Equal(t, ReasonConcurrencyLimited, result.reason)
	assert.False(t, result.sent)

	arrived.Add(1)
	close(release)
	done.Wait()
	assert.EqualValues(t, maxModelRequests, complete.Load())
	assert.Equal(t, StatusComplete, client.ask(context.Background(), []byte("{}")).assessment.Status, "a finished request frees its place")
}

// callerContext returns the context that ExtProc extracts from a request with vendor state and baggage.
func callerContext(t *testing.T) context.Context {
	t.Helper()
	propagator := propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})
	ctx := propagator.Extract(context.Background(), propagation.MapCarrier{
		"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
		"tracestate":  "vendor=synthetic-state",
		"baggage":     "user=synthetic-baggage",
	})
	require.Equal(t, "synthetic-state", trace.SpanContextFromContext(ctx).TraceState().Get("vendor"))
	require.Equal(t, 1, baggage.FromContext(ctx).Len())
	return ctx
}

func useTelemetry(t *testing.T, provider trace.TracerProvider) {
	t.Helper()
	previousProvider, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	t.Cleanup(func() {
		otel.SetTracerProvider(previousProvider)
		otel.SetTextMapPropagator(previousPropagator)
	})
}

func assertNoCallerData(t *testing.T, header http.Header) {
	t.Helper()
	for name, values := range header {
		lower := strings.ToLower(name)
		assert.NotContains(t, []string{"tracestate", "baggage", "b3"}, lower)
		assert.False(t, strings.HasPrefix(lower, "ot-") || strings.HasPrefix(lower, "x-b3-"), lower)
		assert.NotContains(t, strings.Join(values, ","), "synthetic")
	}
}

func TestClient_WritesOnlyItsOwnTraceparent(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	useTelemetry(t, sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	double := newDecisionDouble(t, answerJourney)
	newTestClient(t, double.URL, nil).ask(callerContext(t), []byte("{}"))

	header := double.recorded()[0].header
	assertNoCallerData(t, header)
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	span := spans[0].SpanContext()
	assert.Equal(t, "00-0af7651916cd43dd8448eb211c80319c-"+span.SpanID().String()+"-01", header.Get("Traceparent"))
}

func TestClient_WritesNoTraceHeaderWithoutTelemetry(t *testing.T) {
	useTelemetry(t, tracenoop.NewTracerProvider())
	double := newDecisionDouble(t, answerJourney)
	newTestClient(t, double.URL, nil).ask(callerContext(t), []byte("{}"))
	header := double.recorded()[0].header
	assertNoCallerData(t, header)
	assert.Empty(t, header.Values("Traceparent"))
}
