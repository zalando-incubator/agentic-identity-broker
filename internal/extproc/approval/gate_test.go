package approval

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

type readCall struct {
	principal string
	sessions  []string
}

type createCall struct {
	subjectToken string
	request      CreateRequest
}

type brokerStub struct {
	mu sync.Mutex

	pairs      []Pair
	etag       string
	readErr    error
	createURL  string
	createErr  error
	consumeErr error

	readDelay   time.Duration
	createDelay time.Duration

	readCalls     []readCall
	createCalls   []createCall
	consumeCalls  int
	consumeTokens []string
	clientTime    time.Duration
}

func (b *brokerStub) Read(ctx context.Context, principal string, sessions []string) ([]Pair, string, error) {
	started := time.Now()
	if err := waitForBrokerDelay(ctx, b.readDelay); err != nil {
		return nil, "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clientTime += time.Since(started)
	b.readCalls = append(b.readCalls, readCall{principal: principal, sessions: append([]string(nil), sessions...)})
	return b.pairs, b.etag, b.readErr
}

func (b *brokerStub) Create(ctx context.Context, subjectToken string, request CreateRequest) (string, error) {
	started := time.Now()
	if err := waitForBrokerDelay(ctx, b.createDelay); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clientTime += time.Since(started)
	b.createCalls = append(b.createCalls, createCall{subjectToken: subjectToken, request: request})
	return b.createURL, b.createErr
}

func (b *brokerStub) Consume(_ context.Context, subjectToken, _ string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.consumeCalls++
	b.consumeTokens = append(b.consumeTokens, subjectToken)
	return b.consumeErr
}

func (b *brokerStub) calls() (reads []readCall, creates []createCall, consumes int, clientTime time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]readCall(nil), b.readCalls...), append([]createCall(nil), b.createCalls...), b.consumeCalls, b.clientTime
}

func waitForBrokerDelay(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func testInvocation() Invocation {
	return Invocation{
		Identity:       Identity{Principal: "alice", AgentID: "agent"},
		ToolName:       "create_issue",
		Arguments:      map[string]any{"repo": "acme/app"},
		AgentSessionID: "agent-session",
		MCPSessionID:   "mcp-session",
		RequestID:      "request-id",
		SubjectToken:   "subject-token",
		RiskLevel:      "medium",
	}
}

func TestGateServesCachedApprovalWithoutBrokerRoundTrip(t *testing.T) {
	cache := NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler))
	invocation := testInvocation()
	cache.Replace([]Pair{{
		Identity:  invocation.Identity,
		Approvals: []Record{approvedRecord("permanent", invocation.ToolName, map[string]string{"repo": "acme/*"}, "permanent", time.Now().UTC())},
	}}, `"v1"`)
	broker := &brokerStub{createURL: "https://broker.example/approval"}

	outcome := NewGate(cache, broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)
	assert.True(t, outcome.Proceed)
	assert.Empty(t, outcome.URL)
	assert.Empty(t, outcome.Reason)
	reads, creates, consumes, _ := broker.calls()
	assert.Empty(t, reads)
	assert.Empty(t, creates)
	assert.Zero(t, consumes)
}

func TestGatePermanentDenialBlocksToolUntilRevoked(t *testing.T) {
	evidence.ForTest(t, "tool-approvals.gateway.permanent-denial")
	tests := []struct {
		name     string
		cached   bool
		approved bool
	}{
		{name: "refreshed"},
		{name: "cached", cached: true},
		{name: "conflicting approval", cached: true, approved: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invocation := testInvocation()
			denial := Record{ID: "denied", ToolName: invocation.ToolName, ToolPattern: invocation.ToolName,
				ParamsPattern: map[string]string{"repo": "acme/app"}, Status: "denied", Persistence: new("permanent")}
			pairs := []Pair{{Identity: invocation.Identity, Approvals: []Record{denial}}}
			if test.approved {
				newerApproval := approvedRecord("approved", invocation.ToolName, map[string]string{"repo": "acme/other"}, "once", time.Now().UTC())
				pairs[0].Approvals = append([]Record{newerApproval}, pairs[0].Approvals...)
			}
			cache := NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler))
			if test.cached {
				cache.Replace(pairs, `"v2"`)
			}
			broker := &brokerStub{pairs: pairs, etag: `"v2"`, createURL: "https://broker.example/approval"}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			invocation.Arguments = map[string]any{"repo": "acme/other"}
			invocation.AgentSessionID = "different-session"
			outcome := gate.Evaluate(context.Background(), invocation)
			assert.False(t, outcome.Proceed)
			assert.Empty(t, outcome.URL)
			assert.Equal(t, "tool permanently denied", outcome.Reason)
			_, creates, consumes, _ := broker.calls()
			assert.Empty(t, creates)
			assert.Zero(t, consumes)

			cache.Replace(nil, `"v3"`)
			broker.pairs = nil
			broker.etag = `"v3"`
			outcome = gate.Evaluate(context.Background(), invocation)
			assert.False(t, outcome.Proceed)
			assert.Equal(t, broker.createURL, outcome.URL, "revoking the denial must allow a new approval request")
		})
	}
}

func TestGateDenialDoesNotBlockOtherScopes(t *testing.T) {
	evidence.ForTest(t, "tool-approvals.gateway.denial-scope")
	tests := []struct {
		name        string
		identity    Identity
		tool        string
		persistence *string
	}{
		{name: "other principal", identity: Identity{Principal: "bob", AgentID: "agent"}, tool: "create_issue", persistence: new("permanent")},
		{name: "other agent", identity: Identity{Principal: "alice", AgentID: "other"}, tool: "create_issue", persistence: new("permanent")},
		{name: "other tool", identity: testInvocation().Identity, tool: "create_issue_other", persistence: new("permanent")},
		{name: "non permanent denial", identity: testInvocation().Identity, tool: "create_issue"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invocation := testInvocation()
			cache := NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler))
			pairs := []Pair{{Identity: test.identity, Approvals: []Record{{ID: "denied", ToolName: test.tool,
				ToolPattern: "create_*", Status: "denied", Persistence: test.persistence}}}}
			cache.Replace(pairs, `"v2"`)
			broker := &brokerStub{pairs: pairs, etag: `"v2"`, createURL: "https://broker.example/approval"}
			outcome := NewGate(cache, broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)
			assert.False(t, outcome.Proceed)
			assert.Equal(t, broker.createURL, outcome.URL)
			assert.Empty(t, outcome.Reason)
		})
	}
}

func TestGateRefreshesAuthoritativelyWhenCacheIsStale(t *testing.T) {
	evidence.ForTest(t, "tool-approvals.gateway.stale-cache")
	invocation := testInvocation()
	cache := NewCache(time.Minute, 50*time.Millisecond, slog.New(slog.DiscardHandler))
	cache.Replace([]Pair{{
		Identity:  invocation.Identity,
		Approvals: []Record{approvedRecord("permanent", invocation.ToolName, map[string]string{"repo": "acme/*"}, "permanent", time.Now().UTC())},
	}}, `"v1"`)
	time.Sleep(80 * time.Millisecond)
	broker := &brokerStub{readErr: errors.New("unavailable")}

	outcome := NewGate(cache, broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)

	assert.False(t, outcome.Proceed)
	assert.Empty(t, outcome.URL)
	assert.Equal(t, "approval state could not be refreshed", outcome.Reason)
	reads, creates, consumes, _ := broker.calls()
	assert.Len(t, reads, 1)
	assert.Empty(t, creates)
	assert.Zero(t, consumes)
}

func TestGateRefreshesAuthoritativelyBeforeCreating(t *testing.T) {
	invocation := testInvocation()
	broker := &brokerStub{pairs: []Pair{{
		Identity:  invocation.Identity,
		Approvals: []Record{approvedRecord("refreshed", invocation.ToolName, map[string]string{"repo": "acme/*"}, "permanent", time.Now().UTC())},
	}}, etag: `"v2"`, createURL: "https://broker.example/approval"}

	outcome := NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)
	require.True(t, outcome.Proceed)
	reads, creates, consumes, _ := broker.calls()
	require.Len(t, reads, 1)
	assert.Equal(t, "alice", reads[0].principal)
	assert.Equal(t, []string{"agent-session"}, reads[0].sessions)
	assert.Empty(t, creates)
	assert.Zero(t, consumes)
}

func TestGateFailsClosedWhenDependenciesOrRefreshAreUnavailable(t *testing.T) {
	invocation := testInvocation()
	tests := []struct {
		name   string
		gate   *Gate
		input  Invocation
		reason string
	}{
		{
			name:   "missing identity",
			gate:   NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), &brokerStub{}, slog.New(slog.DiscardHandler)),
			input:  Invocation{ToolName: "tool", Arguments: map[string]any{}, SubjectToken: "subject"},
			reason: "approval identity unavailable",
		},
		{
			name:   "missing subject token",
			gate:   NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), &brokerStub{}, slog.New(slog.DiscardHandler)),
			input:  Invocation{Identity: invocation.Identity, ToolName: "tool", Arguments: map[string]any{}},
			reason: "approval subject token unavailable",
		},
		{
			name:   "broker read fails",
			gate:   NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), &brokerStub{readErr: errors.New("unavailable")}, slog.New(slog.DiscardHandler)),
			input:  invocation,
			reason: "approval state could not be refreshed",
		},
		{
			name:   "gate is not configured",
			gate:   NewGate(nil, nil, slog.New(slog.DiscardHandler)),
			input:  invocation,
			reason: "approval gate unavailable",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			outcome := test.gate.Evaluate(context.Background(), test.input)
			assert.False(t, outcome.Proceed)
			assert.Empty(t, outcome.URL)
			assert.Equal(t, test.reason, outcome.Reason)
		})
	}
}

func TestGateMapsRateLimitToRetryReason(t *testing.T) {
	evidence.ForTest(t, "tool-approvals.gateway.rate-limited")
	broker := &brokerStub{createErr: &StatusError{Operation: "create", StatusCode: http.StatusTooManyRequests}}

	outcome := NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), testInvocation())

	require.False(t, evidence.Fact(t, "proceed", outcome.Proceed))
	require.Empty(t, outcome.URL)
	require.Equal(t, "approval could not be initiated — broker rate limit; retry shortly", evidence.Fact(t, "reason", outcome.Reason))
}

func TestGateCreatesOnlyAfterConfirmedMiss(t *testing.T) {
	invocation := testInvocation()
	broker := &brokerStub{etag: `"v2"`, createURL: "https://broker.example/approval"}
	outcome := NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)

	require.Equal(t, "https://broker.example/approval", outcome.URL)
	assert.False(t, outcome.Proceed)
	reads, creates, consumes, _ := broker.calls()
	require.Len(t, reads, 1)
	require.Len(t, creates, 1)
	assert.Zero(t, consumes)
	assert.Equal(t, invocation.SubjectToken, creates[0].subjectToken)
	assert.Equal(t, invocation.ToolName, creates[0].request.ToolName)
	assert.Equal(t, invocation.Arguments, creates[0].request.Arguments)
	assert.Equal(t, invocation.MCPSessionID, creates[0].request.Metadata.MCPSessionID)
	assert.Equal(t, invocation.AgentSessionID, creates[0].request.Metadata.AgentSessionID)
	assert.Equal(t, invocation.RequestID, creates[0].request.Metadata.InvocationID)
	assert.Equal(t, invocation.RiskLevel, creates[0].request.RiskLevel)
	assert.Equal(t, "Approval required for create_issue", creates[0].request.Metadata.Description)
}

func TestGateNeverFabricatesElicitation(t *testing.T) {
	invocation := testInvocation()
	for _, test := range []struct {
		name   string
		broker *brokerStub
	}{
		{name: "create fails", broker: &brokerStub{createErr: errors.New("invalid subject token")}},
		{name: "create returns no URL", broker: &brokerStub{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			outcome := NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), test.broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)
			assert.False(t, outcome.Proceed)
			assert.Empty(t, outcome.URL)
			assert.Equal(t, "approval could not be initiated", outcome.Reason)
			_, creates, _, _ := test.broker.calls()
			assert.Len(t, creates, 1)
		})
	}
}

func TestGateReliesOnBrokerDedupForStaleCacheMisses(t *testing.T) {
	invocation := testInvocation()
	broker := &brokerStub{createURL: "https://broker.example/approval"}
	gate := NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), broker, slog.New(slog.DiscardHandler))

	first := gate.Evaluate(context.Background(), invocation)
	second := gate.Evaluate(context.Background(), invocation)
	assert.Equal(t, first.URL, second.URL)
	reads, creates, _, _ := broker.calls()
	assert.Len(t, reads, 2)
	assert.Len(t, creates, 2)
}

func TestGateConsumesOnceApprovalBeforeProceedingAndReleasesOnFailure(t *testing.T) {
	invocation := testInvocation()
	cache := NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler))
	cache.Replace([]Pair{{
		Identity:  invocation.Identity,
		Approvals: []Record{approvedRecord("once", invocation.ToolName, map[string]string{}, "once", time.Now().UTC())},
	}}, `"v1"`)
	broker := &brokerStub{consumeErr: errors.New("broker unavailable")}
	gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))

	outcome := gate.Evaluate(context.Background(), invocation)
	assert.False(t, outcome.Proceed)
	assert.Equal(t, "approval could not be consumed", outcome.Reason)

	broker.mu.Lock()
	broker.consumeErr = nil
	broker.mu.Unlock()
	outcome = gate.Evaluate(context.Background(), invocation)
	assert.True(t, outcome.Proceed)
	_, _, consumes, _ := broker.calls()
	assert.Equal(t, 2, consumes)
	_, matched := cache.Match(invocation.Identity, invocation.AgentSessionID, invocation.ToolName, invocation.Arguments)
	assert.False(t, matched, "a confirmed consume must make the once approval permanently unmatchable")
}

func TestGateProcessingExcludesControllableBrokerDuration(t *testing.T) {
	invocation := testInvocation()
	broker := &brokerStub{
		createURL:   "https://broker.example/approval",
		readDelay:   25 * time.Millisecond,
		createDelay: 25 * time.Millisecond,
	}
	started := time.Now()
	outcome := NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), broker, slog.New(slog.DiscardHandler)).Evaluate(context.Background(), invocation)
	elapsed := time.Since(started)
	_, _, _, clientTime := broker.calls()

	require.Equal(t, "https://broker.example/approval", outcome.URL)
	processingTime := elapsed - clientTime
	assert.Less(t, processingTime, 500*time.Millisecond)
}

func TestGateEvaluateEmitsDecisionTelemetry(t *testing.T) {
	metricReader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(metricReader))
	previousMeterProvider := otel.GetMeterProvider()
	otel.SetMeterProvider(meterProvider)
	t.Cleanup(func() {
		otel.SetMeterProvider(previousMeterProvider)
		_ = meterProvider.Shutdown(context.Background())
	})

	spanExporter := tracetest.NewInMemoryExporter()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spanExporter))
	previousTracerProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(tracerProvider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previousTracerProvider)
		_ = tracerProvider.Shutdown(context.Background())
	})

	cachedInvocation := testInvocation()
	cached := NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler))
	cached.Replace([]Pair{{
		Identity:  cachedInvocation.Identity,
		Approvals: []Record{approvedRecord("permanent", cachedInvocation.ToolName, map[string]string{"repo": "acme/*"}, "permanent", time.Now().UTC())},
	}}, `"v1"`)

	tests := []struct {
		name        string
		wantOutcome string
		gate        *Gate
		invocation  Invocation
	}{
		{
			name:        "proceed",
			wantOutcome: "proceed",
			gate:        NewGate(cached, &brokerStub{}, slog.New(slog.DiscardHandler)),
			invocation:  cachedInvocation,
		},
		{
			name:        "elicit",
			wantOutcome: "elicit",
			gate:        NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), &brokerStub{etag: `"v1"`, createURL: "https://broker.example/approval"}, slog.New(slog.DiscardHandler)),
			invocation:  testInvocation(),
		},
		{
			name:        "deny",
			wantOutcome: "deny",
			gate:        NewGate(NewCache(time.Minute, time.Minute, slog.New(slog.DiscardHandler)), &brokerStub{}, slog.New(slog.DiscardHandler)),
			invocation:  Invocation{SubjectToken: "subject-token"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			outcome := test.gate.Evaluate(context.Background(), test.invocation)
			switch test.wantOutcome {
			case "proceed":
				assert.True(t, outcome.Proceed)
			case "elicit":
				assert.NotEmpty(t, outcome.URL)
			case "deny":
				assert.NotEmpty(t, outcome.Reason)
			}
		})
	}

	var resourceMetrics metricdata.ResourceMetrics
	require.NoError(t, metricReader.Collect(context.Background(), &resourceMetrics))
	counterOutcomes := make(map[string]int64)
	var counterFound bool
	for _, scopeMetrics := range resourceMetrics.ScopeMetrics {
		for _, metric := range scopeMetrics.Metrics {
			if metric.Name != "extproc.approval.decisions" {
				continue
			}
			counterFound = true
			assert.Equal(t, "Approval gate decisions on tool calls, by outcome", metric.Description)
			assert.Equal(t, "{decision}", metric.Unit)
			sum, ok := metric.Data.(metricdata.Sum[int64])
			require.True(t, ok, "gate decisions must be an Int64 counter")
			for _, point := range sum.DataPoints {
				outcome := attributeValue(point.Attributes.ToSlice(), "outcome")
				assert.Equal(t, attribute.NewSet(attribute.String("outcome", outcome)), point.Attributes, "outcome must be the only attribute")
				counterOutcomes[outcome] += point.Value
			}
		}
	}
	assert.True(t, counterFound, "gate decision counter must be exported with its exact name")
	assert.Equal(t, map[string]int64{"proceed": 1, "elicit": 1, "deny": 1}, counterOutcomes)

	require.NoError(t, tracerProvider.ForceFlush(context.Background()))
	spanOutcomes := make(map[string]int)
	for _, span := range spanExporter.GetSpans() {
		if span.Name == "extproc.approval.gate" {
			spanOutcomes[attributeValue(span.Attributes, "approval.outcome")]++
		}
	}
	assert.Equal(t, map[string]int{"proceed": 1, "elicit": 1, "deny": 1}, spanOutcomes)
}

func attributeValue(attributes []attribute.KeyValue, key string) string {
	for _, attribute := range attributes {
		if string(attribute.Key) == key {
			return attribute.Value.AsString()
		}
	}
	return ""
}
