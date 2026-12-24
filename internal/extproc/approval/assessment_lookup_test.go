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

func TestCachePermanentDenial(t *testing.T) {
	invocation := testInvocation()
	identity, tool := invocation.Identity, invocation.ToolName
	pair := func(records ...Record) []Pair { return []Pair{{Identity: identity, Approvals: records}} }

	t.Run("no state", func(t *testing.T) {
		cache, _ := clockedCache(time.Hour)
		assert.Equal(t, DenialUnknown, cache.PermanentDenial(identity, tool))
	})
	t.Run("denial applies in fresh and stale state", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		cache.Replace(pair(denialRecord(tool)), `"v1"`)
		assert.Equal(t, DenialPresent, cache.PermanentDenial(identity, tool))
		assert.Equal(t, DenialAbsent, cache.PermanentDenial(identity, "other_tool"))
		clock.advance(testStaleness + time.Second)
		assert.Equal(t, DenialPresent, cache.PermanentDenial(identity, tool))
		assert.Equal(t, DenialUnknown, cache.PermanentDenial(identity, "other_tool"))
	})
	t.Run("other records are no denial", func(t *testing.T) {
		cache, _ := clockedCache(time.Hour)
		single := denialRecord(tool)
		once := "once"
		single.Persistence = &once
		cache.Replace(pair(single, pendingRecord(invocation), onceRecord(invocation)), `"v1"`)
		assert.Equal(t, DenialAbsent, cache.PermanentDenial(identity, tool))
	})
	t.Run("pair without records uses the read of its principal", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		require.True(t, cache.ReplaceForPrincipal(identity.Principal, nil, `"v1"`))
		assert.Equal(t, DenialAbsent, cache.PermanentDenial(identity, tool))
		assert.Equal(t, DenialUnknown, cache.PermanentDenial(Identity{Principal: "bob", AgentID: identity.AgentID}, tool))
		clock.advance(testStaleness)
		assert.Equal(t, DenialAbsent, cache.PermanentDenial(identity, tool))
		clock.advance(time.Second)
		assert.Equal(t, DenialUnknown, cache.PermanentDenial(identity, tool))
		cache.EvictIdle()
		assert.Empty(t, cache.principalReads)
	})
	t.Run("rejected read does not refresh", func(t *testing.T) {
		cache, clock := clockedCache(time.Hour)
		cache.Replace(nil, `"v5"`)
		clock.advance(testStaleness + time.Second)
		require.False(t, cache.ReplaceForPrincipal(identity.Principal, nil, `"v4"`))
		assert.Equal(t, DenialUnknown, cache.PermanentDenial(identity, tool))
	})
	t.Run("evicted pair is unknown until the next snapshot", func(t *testing.T) {
		cache, clock := clockedCache(time.Second)
		cache.Replace(pair(denialRecord(tool)), `"v1"`)
		clock.advance(2 * time.Second)
		cache.EvictIdle()
		assert.Equal(t, DenialUnknown, cache.PermanentDenial(identity, tool))
		require.True(t, cache.ReplaceForPrincipal(identity.Principal, nil, `"v2"`))
		assert.Equal(t, DenialAbsent, cache.PermanentDenial(identity, tool))
	})
	t.Run("the lookup reserves nothing", func(t *testing.T) {
		cache, _ := clockedCache(time.Hour)
		cache.Replace(pair(onceRecord(invocation)), `"v1"`)
		assert.Equal(t, DenialAbsent, cache.PermanentDenial(identity, tool))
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

func TestGatePermanentDenial(t *testing.T) {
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
		"stale state with a denial":    {true, denied, nil, 0, time.Second, DenialPresent, 1},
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
			assert.Equal(t, tt.want, gate.PermanentDenial(context.Background(), invocation, tt.budget))
			assert.Less(t, time.Since(started), 5*time.Second)
			reads, creates, consumes, _ := broker.calls()
			assert.Len(t, reads, tt.wantReads)
			assert.Empty(t, creates)
			assert.Zero(t, consumes)
		})
	}
}

func TestGatePermanentDenial_AReadThatEndsAfterItsDeadline(t *testing.T) {
	invocation := testInvocation()
	for name, tt := range map[string]struct {
		read []Pair
		want Denial
	}{
		"without a denial": {nil, DenialUnknown},
		"with a denial":    {[]Pair{{Identity: invocation.Identity, Approvals: []Record{denialRecord(invocation.ToolName)}}}, DenialPresent},
	} {
		t.Run(name, func(t *testing.T) {
			cache, clock := clockedCache(time.Hour)
			cache.Replace(nil, `"v1"`)
			clock.advance(testStaleness + time.Second)
			broker := &brokerStub{pairs: tt.read, etag: `"v2"`, readAfterDeadline: true}
			gate := NewGate(cache, broker, slog.New(slog.DiscardHandler))
			assert.Equal(t, tt.want, gate.PermanentDenial(context.Background(), invocation, 10*time.Millisecond))
			reads, _, _, _ := broker.calls()
			assert.Len(t, reads, 1)
		})
	}
}
