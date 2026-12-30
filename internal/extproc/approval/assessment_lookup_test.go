package approval

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval/toolpattern"
)

const testStaleness = time.Minute

type testClock struct{ time.Time }

func (c *testClock) advance(d time.Duration) { c.Time = c.Add(d) }

func clockedCache(idleTTL time.Duration) (*Cache, *testClock) {
	clock := &testClock{time.Now()}
	cache := NewCache(idleTTL, testStaleness, slog.New(slog.DiscardHandler))
	cache.now = func() time.Time { return clock.Time }
	return cache, clock
}

func denialRecord(tool string) Record {
	persistence := "permanent"
	return Record{ID: "denial", ToolName: tool, ToolPattern: tool, Status: "denied", Persistence: &persistence}
}

func pendingRecord(invocation Invocation) Record {
	return Record{ID: "pending", ToolName: invocation.ToolName, ToolPattern: invocation.ToolName, Status: "pending",
		ParamsPattern: map[string]string{"repo": "acme/app"}, ArgumentsHash: toolpattern.ArgumentsHash(invocation.Arguments)}
}

func onceRecord(invocation Invocation) Record {
	return approvedRecord("once", invocation.ToolName, map[string]string{"repo": "acme/*"}, "once", time.Now().UTC())
}

func TestCacheDenial(t *testing.T) {
	invocation := testInvocation()
	identity, tool := invocation.Identity, invocation.ToolName
	pair := func(records ...Record) []Pair { return []Pair{{Identity: identity, Approvals: records}} }

	t.Run("no state", func(t *testing.T) {
		cache, _ := clockedCache(time.Hour)
		assert.Equal(t, DenialUnknown, cache.Denial(identity, tool, invocation.Arguments))
	})
	t.Run("denial applies in fresh and stale state", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		cache.Replace(pair(denialRecord(tool)), `"v1"`)
		assert.Equal(t, DenialPermanent, cache.Denial(identity, tool, invocation.Arguments))
		assert.Equal(t, DenialAbsent, cache.Denial(identity, "other_tool", invocation.Arguments))
		clock.advance(testStaleness + time.Second)
		assert.Equal(t, DenialPermanent, cache.Denial(identity, tool, invocation.Arguments))
		assert.Equal(t, DenialUnknown, cache.Denial(identity, "other_tool", invocation.Arguments))
	})
	t.Run("other records are no denial", func(t *testing.T) {
		cache, _ := clockedCache(time.Hour)
		cache.Replace(pair(pendingRecord(invocation), onceRecord(invocation)), `"v1"`)
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, invocation.Arguments))
	})
	t.Run("a denied call applies to the identical call", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		single := denialRecord(tool)
		single.Persistence, single.ArgumentsHash = nil, toolpattern.ArgumentsHash(invocation.Arguments)
		cache.Replace(pair(single), `"v1"`)
		assert.Equal(t, DenialOfCall, cache.Denial(identity, tool, invocation.Arguments))
		assert.Equal(t, DenialAbsent, cache.Denial(identity, "other_tool", invocation.Arguments))
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, map[string]any{"repo": "acme/other"}))
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, nil))
		cache.Replace(pair(single, denialRecord(tool)), `"v2"`)
		assert.Equal(t, DenialPermanent, cache.Denial(identity, tool, invocation.Arguments))
		cache.Replace(pair(single), `"v3"`)
		clock.advance(testStaleness + time.Second)
		assert.Equal(t, DenialUnknown, cache.Denial(identity, tool, invocation.Arguments), "stale state can miss a permanent denial")
	})
	t.Run("pair without records uses the read of its principal", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		require.True(t, cache.ReplaceForPrincipal(identity.Principal, nil, `"v1"`))
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, invocation.Arguments))
		assert.Equal(t, DenialUnknown, cache.Denial(Identity{Principal: "bob", AgentID: identity.AgentID}, tool, invocation.Arguments))
		clock.advance(testStaleness)
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, invocation.Arguments))
		clock.advance(time.Second)
		assert.Equal(t, DenialUnknown, cache.Denial(identity, tool, invocation.Arguments))
		cache.EvictIdle()
		assert.Empty(t, cache.principalReads)
	})
	t.Run("rejected read does not refresh", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		cache.Replace(nil, `"v5"`)
		clock.advance(testStaleness + time.Second)
		require.False(t, cache.ReplaceForPrincipal(identity.Principal, nil, `"v4"`))
		assert.Equal(t, DenialUnknown, cache.Denial(identity, tool, invocation.Arguments))
	})
	t.Run("evicted pair is unknown until the next snapshot", func(t *testing.T) {
		cache, clock := clockedCache(time.Second)
		cache.Replace(pair(denialRecord(tool)), `"v1"`)
		clock.advance(2 * time.Second)
		cache.EvictIdle()
		assert.Equal(t, DenialUnknown, cache.Denial(identity, tool, invocation.Arguments))
		require.True(t, cache.ReplaceForPrincipal(identity.Principal, nil, `"v2"`))
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, invocation.Arguments))
	})
	t.Run("the lookup reserves nothing", func(t *testing.T) {
		cache, _ := clockedCache(time.Hour)
		cache.Replace(pair(onceRecord(invocation)), `"v1"`)
		assert.Equal(t, DenialAbsent, cache.Denial(identity, tool, invocation.Arguments))
		_, matched := cache.Peek(identity, "", tool, invocation.Arguments)
		assert.True(t, matched)
		_, matched = cache.Match(identity, "", tool, invocation.Arguments)
		assert.True(t, matched, "the approval is still free")
		_, matched = cache.Peek(identity, "", tool, invocation.Arguments)
		assert.False(t, matched, "Match reserved the approval")
	})
}

func TestCacheHasPending(t *testing.T) {
	invocation := testInvocation()
	invocation.Arguments = map[string]any{"repo": "acme/app", "count": json.Number("1.0")}
	cache, clock := clockedCache(time.Hour)
	record := pendingRecord(invocation)
	record.ArgumentsHash = toolpattern.ArgumentsHash(map[string]any{"repo": "acme/app", "count": 1.0})
	empty := pendingRecord(Invocation{ToolName: "no_arguments", Arguments: map[string]any{}})
	cache.Replace([]Pair{{Identity: invocation.Identity, Approvals: []Record{record, empty}}}, `"v1"`)

	assert.True(t, cache.HasPending(invocation.Identity, invocation.ToolName, invocation.Arguments))
	assert.True(t, cache.HasPending(invocation.Identity, "no_arguments", nil))
	assert.False(t, cache.HasPending(invocation.Identity, "other_tool", invocation.Arguments))
	assert.False(t, cache.HasPending(Identity{Principal: "bob", AgentID: "agent"}, invocation.ToolName, invocation.Arguments))
	assert.False(t, cache.HasPending(Identity{Principal: "alice", AgentID: "other"}, invocation.ToolName, invocation.Arguments))
	assert.False(t, cache.HasPending(invocation.Identity, invocation.ToolName, map[string]any{"repo": "acme/app", "count": 1, "added": true}))
	_, matched := cache.Match(invocation.Identity, invocation.AgentSessionID, invocation.ToolName, invocation.Arguments)
	assert.False(t, matched, "a pending approval lets no call proceed")
	clock.advance(testStaleness + time.Second)
	assert.False(t, cache.HasPending(invocation.Identity, invocation.ToolName, invocation.Arguments))
}

func TestGateFind(t *testing.T) {
	invocation := testInvocation()
	pair := func(records ...Record) []Pair { return []Pair{{Identity: invocation.Identity, Approvals: records}} }
	tests := map[string]struct {
		held, read  []Pair
		readErr     error
		exists      bool
		failed      bool
		wantReads   int
		wantApplied Outcome
	}{
		"held approval":           {held: pair(onceRecord(invocation)), exists: true, wantApplied: Outcome{Proceed: true}},
		"held permanent denial":   {held: pair(denialRecord(invocation.ToolName)), exists: true, wantApplied: Outcome{Reason: reasonPermanentlyDenied}},
		"approval after the read": {read: pair(onceRecord(invocation)), exists: true, wantReads: 1, wantApplied: Outcome{Proceed: true}},
		"pending after the read":  {read: pair(pendingRecord(invocation)), exists: true, wantReads: 1, wantApplied: Outcome{URL: "https://broker.example/approval"}},
		"miss":                    {wantReads: 1, wantApplied: Outcome{URL: "https://broker.example/approval"}},
		"failed read":             {readErr: errors.New("down"), failed: true, wantReads: 1, wantApplied: Outcome{Reason: "approval state could not be refreshed"}},
		"rate limit": {readErr: &StatusError{StatusCode: 429}, failed: true, wantReads: 1,
			wantApplied: Outcome{Reason: "approval state could not be refreshed — broker rate limit; retry shortly"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cache, _ := clockedCache(time.Hour)
			cache.Replace(tt.held, `"v1"`)
			broker := &brokerStub{pairs: tt.read, etag: `"v2"`, readErr: tt.readErr, createURL: "https://broker.example/approval"}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))

			finding := gate.Find(context.Background(), invocation)
			assert.Equal(t, tt.exists, finding.Exists)
			assert.Equal(t, tt.failed, finding.Failed())
			reads, creates, consumes, _ := broker.calls()
			assert.Len(t, reads, tt.wantReads)
			assert.Empty(t, creates)
			assert.Zero(t, consumes, "Find applies nothing")

			assert.Equal(t, tt.wantApplied, gate.Apply(context.Background(), invocation, finding))
			reads, creates, consumes, _ = broker.calls()
			assert.Len(t, reads, tt.wantReads, "Apply reads nothing")
			assert.Equal(t, tt.wantApplied.URL != "", len(creates) == 1)
			assert.Equal(t, tt.wantApplied.Proceed, consumes == 1)
		})
	}

	invocation.SubjectToken = ""
	finding := NewGate(NewCache(time.Hour, time.Hour, slog.New(slog.DiscardHandler)), &brokerStub{}, slog.New(slog.DiscardHandler)).Find(context.Background(), invocation)
	assert.True(t, finding.Failed())
	assert.True(t, (*Gate)(nil).Find(context.Background(), invocation).Failed())
}

func TestGateApply_MatchesTheStateThatTheSyncDelivered(t *testing.T) {
	invocation := testInvocation()
	invocation.Description, invocation.RiskLevel = "Share outside", "critical"
	tests := map[string]struct {
		delivered []Record
		stale     bool
		want      Outcome
		consumes  int
	}{
		"nothing":                 {nil, false, Outcome{URL: "https://broker.example/approval"}, 0},
		"permanent denial":        {[]Record{denialRecord(invocation.ToolName)}, false, Outcome{Reason: reasonPermanentlyDenied}, 0},
		"once approval":           {[]Record{onceRecord(invocation)}, false, Outcome{Proceed: true}, 1},
		"stale permanent denial":  {[]Record{denialRecord(invocation.ToolName)}, true, Outcome{Reason: reasonPermanentlyDenied}, 0},
		"stale approval":          {[]Record{onceRecord(invocation)}, true, Outcome{URL: "https://broker.example/approval"}, 0},
		"denial and an approval":  {[]Record{onceRecord(invocation), denialRecord(invocation.ToolName)}, false, Outcome{Reason: reasonPermanentlyDenied}, 0},
		"pending approval exists": {[]Record{pendingRecord(invocation)}, false, Outcome{URL: "https://broker.example/approval"}, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			recorder := tracetest.NewSpanRecorder()
			previous := otel.GetTracerProvider()
			otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
			t.Cleanup(func() { otel.SetTracerProvider(previous) })

			cache, clock := clockedCache(time.Hour)
			broker := &brokerStub{etag: `"v1"`, createURL: "https://broker.example/approval"}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			finding := gate.Find(context.Background(), invocation)
			require.False(t, finding.Exists)
			require.False(t, finding.Failed())
			require.Empty(t, recorder.Ended(), "Find has no gate span")

			cache.Replace([]Pair{{Identity: invocation.Identity, Approvals: tt.delivered}}, `"v2"`)
			if tt.stale {
				clock.advance(testStaleness + time.Second)
			}
			assert.Equal(t, tt.want, gate.Apply(context.Background(), invocation, finding))
			reads, creates, consumes, _ := broker.calls()
			assert.Len(t, reads, 1)
			assert.Equal(t, tt.consumes, consumes)
			if tt.want.URL == "" {
				assert.Empty(t, creates)
			} else {
				require.Len(t, creates, 1)
				assert.Equal(t, "Share outside", creates[0].request.Metadata.Description)
				assert.Equal(t, "critical", creates[0].request.RiskLevel)
			}
			spans := recorder.Ended()
			require.Len(t, spans, 1)
			assert.Equal(t, "extproc.approval.gate", spans[0].Name())
		})
	}
}

// A match in the held state is no broker read, so a pending approval still needs one.
func TestGateApply_ReadsTheBrokerBeforeItCreatesWithoutAConfirmedMiss(t *testing.T) {
	invocation := testInvocation()
	pair := func(records ...Record) []Pair { return []Pair{{Identity: invocation.Identity, Approvals: records}} }
	approved := pair(approvedRecord("permanent", invocation.ToolName, map[string]string{"repo": "acme/*"}, "permanent", time.Now().UTC()))
	elicited := Outcome{URL: "https://broker.example/approval"}
	tests := map[string]struct {
		change  func(*Cache, *testClock)
		read    []Pair
		readErr error
		want    Outcome
	}{
		"revoked":                {func(c *Cache, _ *testClock) { c.Replace(nil, `"v2"`) }, nil, nil, elicited},
		"stale":                  {func(_ *Cache, c *testClock) { c.advance(testStaleness + time.Second) }, nil, nil, elicited},
		"stale and still valid":  {func(_ *Cache, c *testClock) { c.advance(testStaleness + time.Second) }, approved, nil, Outcome{Proceed: true}},
		"denied in the meantime": {func(c *Cache, _ *testClock) { c.Replace(nil, `"v2"`) }, pair(denialRecord(invocation.ToolName)), nil, Outcome{Reason: reasonPermanentlyDenied}},
		"failed read":            {func(c *Cache, _ *testClock) { c.Replace(nil, `"v2"`) }, nil, errors.New("down"), Outcome{Reason: "approval state could not be refreshed"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cache, clock := clockedCache(time.Hour)
			cache.Replace(approved, `"v1"`)
			broker := &brokerStub{pairs: tt.read, etag: `"v3"`, readErr: tt.readErr, createURL: elicited.URL}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			finding := gate.Find(context.Background(), invocation)
			require.True(t, finding.Exists)

			tt.change(cache, clock)
			assert.Equal(t, tt.want, gate.Apply(context.Background(), invocation, finding))
			reads, creates, _, _ := broker.calls()
			assert.Len(t, reads, 1)
			assert.Equal(t, tt.want.URL != "", len(creates) == 1)
		})
	}
}

func TestGateDenial(t *testing.T) {
	invocation := testInvocation()
	denied := []Pair{{Identity: invocation.Identity, Approvals: []Record{denialRecord(invocation.ToolName)}}}
	tests := map[string]struct {
		stale     bool
		read      []Pair
		readErr   error
		readDelay time.Duration
		budget    time.Duration
		want      Denial
		wantReads int
	}{
		"fresh state":                  {false, denied, nil, 0, time.Second, DenialAbsent, 0},
		"stale state without a denial": {true, nil, nil, 0, time.Second, DenialAbsent, 1},
		"stale state with a denial":    {true, denied, nil, 0, time.Second, DenialPermanent, 1},
		"failed read":                  {true, nil, errors.New("down"), 0, time.Second, DenialUnknown, 1},
		"slow read":                    {true, nil, nil, time.Minute, 10 * time.Millisecond, DenialUnknown, 0},
		"no budget":                    {true, denied, nil, 0, 0, DenialUnknown, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cache, clock := clockedCache(time.Hour)
			cache.Replace(nil, `"v1"`)
			if tt.stale {
				clock.advance(testStaleness + time.Second)
			}
			broker := &brokerStub{pairs: tt.read, etag: `"v2"`, readErr: tt.readErr, readDelay: tt.readDelay}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			started := time.Now()
			assert.Equal(t, tt.want, gate.Denial(context.Background(), invocation, tt.budget))
			assert.Less(t, time.Since(started), 5*time.Second)
			reads, creates, consumes, _ := broker.calls()
			assert.Len(t, reads, tt.wantReads)
			assert.Empty(t, creates)
			assert.Zero(t, consumes)
		})
	}
}

func TestGateDenial_AReadThatEndsAfterItsDeadline(t *testing.T) {
	invocation := testInvocation()
	for name, tt := range map[string]struct {
		read []Pair
		want Denial
	}{
		"without a denial": {nil, DenialUnknown},
		"with a denial":    {[]Pair{{Identity: invocation.Identity, Approvals: []Record{denialRecord(invocation.ToolName)}}}, DenialPermanent},
	} {
		t.Run(name, func(t *testing.T) {
			cache, clock := clockedCache(time.Hour)
			cache.Replace(nil, `"v1"`)
			clock.advance(testStaleness + time.Second)
			broker := &brokerStub{pairs: tt.read, etag: `"v2"`, readAfterDeadline: true}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			assert.Equal(t, tt.want, gate.Denial(context.Background(), invocation, 10*time.Millisecond))
			reads, _, _, _ := broker.calls()
			assert.Len(t, reads, 1)
		})
	}
}

// lateTimerContext has a deadline that never cancels it, as in the time before the timer runs.
type lateTimerContext struct {
	context.Context
	deadline time.Time
}

func (c lateTimerContext) Deadline() (time.Time, bool) { return c.deadline, true }

func TestGateDenial_AReadThatEndsBeforeTheDeadlineTimerRuns(t *testing.T) {
	invocation := testInvocation()
	denied := []Pair{{Identity: invocation.Identity, Approvals: []Record{denialRecord(invocation.ToolName)}}}
	for name, tt := range map[string]struct {
		read     []Pair
		deadline time.Duration
		want     Denial
	}{
		"elapsed deadline without a denial": {nil, 0, DenialUnknown},
		"elapsed deadline with a denial":    {denied, 0, DenialPermanent},
		"open deadline without a denial":    {nil, time.Minute, DenialAbsent},
	} {
		t.Run(name, func(t *testing.T) {
			cache, clock := clockedCache(time.Hour)
			cache.Replace(nil, `"v1"`)
			clock.advance(testStaleness + time.Second)
			broker := &brokerStub{pairs: tt.read, etag: `"v2"`}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			ctx := lateTimerContext{Context: context.Background(), deadline: time.Now().Add(tt.deadline)}
			assert.Equal(t, tt.want, gate.Denial(ctx, invocation, time.Hour))
			reads, _, _, _ := broker.calls()
			assert.Len(t, reads, 1)
		})
	}
}
