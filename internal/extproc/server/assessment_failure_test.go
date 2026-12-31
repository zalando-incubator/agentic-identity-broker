package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const (
	validPredicateAnswer = `{"type":"predicate","name":"leaves_organization","probability":0.01}`
	validScoreAnswer     = `{"type":"score","name":"effect","probabilities":[` + validScoreLevels + `]}`
	validScoreLevels     = `{"value":0,"label":"None","probability":0.9},{"value":1,"label":"Lasting","probability":0.1}`
)

func answersOf(answers ...string) string {
	return `{"model":"jev-1.14.0","answers":[` + strings.Join(answers, ",") + `]}`
}

func scoreOf(levels string) string {
	return answersOf(validPredicateAnswer, `{"type":"score","name":"effect","probabilities":[`+levels+`]}`)
}

func predicateOf(fields string) string {
	return answersOf(`{"type":"predicate","name":"leaves_organization"`+fields+`}`, validScoreAnswer)
}

// TestAssessment_NoFailureLetsACallProceed uses a policy that allows the call for each status.
func TestAssessment_NoFailureLetsACallProceed(t *testing.T) {
	answer := func(body string) http.HandlerFunc { return writeAnswers(body) }
	const pending, denied, unavailable = http.StatusOK, http.StatusForbidden, http.StatusServiceUnavailable
	tests := []struct {
		name       string
		answer     http.HandlerFunc
		status     string
		tool       string
		noListing  bool
		arguments  string
		change     func(*extprocconfig.Config)
		wantStatus int
	}{
		{name: "timeout", answer: func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, status: "timeout", change: func(c *extprocconfig.Config) { c.Authorization.Assessment.RequestTimeout = 50 * time.Millisecond }},
		{name: "refusal", answer: answer(answersOf(`{"type":"refusal","name":"leaves_organization"}`, validScoreAnswer)), status: "incomplete"},
		{name: "missing answer", answer: answer(answersOf(validPredicateAnswer)), status: "incomplete"},
		{name: "empty answer list", answer: answer(answersOf()), status: "incomplete"},
		{name: "malformed body", answer: answer(`{"model":`), status: "incomplete"},
		{name: "wrong answer type", answer: answer(answersOf(`{"type":"score","name":"leaves_organization","probability":0.01}`, validScoreAnswer)), status: "incomplete"},
		{name: "probability out of range", answer: answer(predicateOf(`,"probability":-0.01`)), status: "incomplete"},
		{name: "omitted probability", answer: answer(predicateOf(``)), status: "incomplete"},
		{name: "null probability", answer: answer(predicateOf(`,"probability":null`)), status: "incomplete"},
		{name: "omitted level probability", answer: answer(scoreOf(`{"value":0,"label":"None"},{"value":1,"label":"Lasting","probability":1}`)), status: "incomplete"},
		{name: "null level probability", answer: answer(scoreOf(`{"value":0,"label":"None","probability":null},{"value":1,"label":"Lasting","probability":1}`)), status: "incomplete"},
		{name: "omitted level value", answer: answer(scoreOf(`{"label":"None","probability":0.9},{"value":1,"label":"Lasting","probability":0.1}`)), status: "incomplete"},
		{name: "null level value", answer: answer(scoreOf(`{"value":null,"label":"None","probability":0.9},{"value":1,"label":"Lasting","probability":0.1}`)), status: "incomplete"},
		{name: "wrong level count", answer: answer(scoreOf(`{"value":0,"label":"None","probability":1}`)), status: "incomplete"},
		{name: "wrong level label", answer: answer(scoreOf(`{"value":0,"label":"Lasting","probability":0.9},{"value":1,"label":"Lasting","probability":0.1}`)), status: "incomplete"},
		{name: "missing level value", answer: answer(scoreOf(`{"value":1,"label":"Lasting","probability":0.9},{"value":1,"label":"Lasting","probability":0.1}`)), status: "incomplete"},
		{name: "wrong total", answer: answer(scoreOf(`{"value":0,"label":"None","probability":0.9},{"value":1,"label":"Lasting","probability":0.2}`)), status: "incomplete"},
		{name: "unknown answer name", answer: answer(answersOf(validPredicateAnswer, validScoreAnswer, `{"type":"predicate","name":"other","probability":0.01}`)), status: "incomplete"},
		{name: "duplicate answer name", answer: answer(answersOf(validPredicateAnswer, validPredicateAnswer, validScoreAnswer)), status: "incomplete"},
		{name: "invalid UTF-8", answer: answer(strings.Replace(insideAnswers, "1.14.0", "1.14.\xff", 1)), status: "incomplete"},
		{name: "invalid UTF-8 in an unknown member", answer: answer(strings.Replace(insideAnswers, `{"model"`, "{\"x\":\"\xff\",\"model\"", 1)), status: "incomplete"},
		{name: "invalid Unicode escape", answer: answer(strings.Replace(insideAnswers, "1.14.0", `1.14.\ud800`, 1)), status: "incomplete"},
		{name: "two probabilities", answer: answer(predicateOf(`,"probability":0.99,"probability":0.01`)), status: "incomplete"},
		{name: "two level probabilities", answer: answer(scoreOf(`{"value":0,"label":"None","probability":0.1,"probability":0.9},{"value":1,"label":"Lasting","probability":0.1}`)), status: "incomplete"},
		{name: "two answer lists", answer: answer(`{"model":"jev-1.14.0","answers":[],"answers":[` + validPredicateAnswer + `,` + validScoreAnswer + `]}`), status: "incomplete"},
		{name: "absent model", answer: answer(`{"answers":[` + validPredicateAnswer + `,` + validScoreAnswer + `]}`), status: "incomplete"},
		{name: "HTTP error", answer: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, insideAnswers)
		}, status: "unavailable"},
		{name: "redirect", answer: func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/redirected" {
				_, _ = io.WriteString(w, insideAnswers)
				return
			}
			http.Redirect(w, r, "/redirected", http.StatusTemporaryRedirect)
		}, status: "unavailable"},
		{name: "closed connection", answer: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, status: "unavailable"},
		{name: "response is too large", answer: answer(insideAnswers + strings.Repeat(" ", 256*1024)), status: "unavailable"},
		{name: "missing definition", answer: answer(insideAnswers), status: "definition_missing", noListing: true},
		{name: "oversized context", answer: answer(insideAnswers), status: "context_too_large", arguments: `{"text":"` + strings.Repeat("a", 20000) + `"}`},
		{name: "second evaluation fails", answer: answer(insideAnswers), status: "complete", tool: "conflict", wantStatus: denied},
		{name: "second evaluation times out", answer: answer(insideAnswers), status: "complete", tool: "slow", wantStatus: denied, change: func(c *extprocconfig.Config) { c.Authorization.EvaluationTimeout = 100 * time.Millisecond }},
	}
	require.GreaterOrEqual(t, len(tests), 20)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAssessmentHarness(t, modeAutoApprove, tt.change)
			h.setAnswer(tt.answer)
			if !tt.noListing {
				h.list("drive", toolsListing("Listed"))
			}
			tool, arguments, want := "always", `{}`, pending
			if tt.tool != "" {
				tool, want = tt.tool, tt.wantStatus
			}
			if tt.arguments != "" {
				arguments = tt.arguments
			}
			got := h.call(tool, arguments)
			assert.False(t, got.forwarded)
			assert.Equal(t, want, got.status)
			assert.Equal(t, want == pending, got.waits())
			assert.Len(t, h.logs.records(t, "assessment_status", tt.status), 1)
		})
	}

	t.Run("limit of requests in progress", func(t *testing.T) {
		h := newAssessmentHarness(t, modeAutoApprove, func(c *extprocconfig.Config) { c.Authorization.Assessment.RequestTimeout = 30 * time.Second })
		h.list("drive", toolsListing("Listed"))
		release := make(chan struct{})
		h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
			<-release
			_, _ = io.WriteString(w, insideAnswers)
		})
		result, err := h.Exchange(t.Context(), h.subject, "")
		require.NoError(t, err)
		partition := toolPartition(&requestState{principal: result.Principal, agentID: result.AgentID, subjectCategory: result.SubjectCategory, resourceURI: "https://gateway.example.com/drive", exchangeHandle: result.handle})
		var running sync.WaitGroup
		for range 64 {
			running.Go(func() {
				h.server.assessor.Assess(context.Background(), assessment.Call{Partition: partition, TargetServer: "drive", Tool: "always"}).Finish(assessment.OutcomeHumanReview)
			})
		}
		require.Eventually(t, func() bool { return len(h.modelRequests()) == 64 }, 10*time.Second, 5*time.Millisecond)
		got := h.call("always", `{}`)
		close(release)
		running.Wait()
		assert.True(t, got.waits())
		assert.Len(t, h.modelRequests(), 64)
		assert.Len(t, h.logs.records(t, "assessment_status", "unavailable"), 1)
	})

	t.Run("permit expires during the model request", func(t *testing.T) {
		h := newAssessmentHarness(t, modeAutoApprove, nil)
		clock := &settableClock{now: time.Unix(1000, 0)}
		h.server.SetClock(clock.Now)
		h.server.WithPermitResolver(&switchingResolver{permit: assessmentPermit("capability-1", time.Unix(1030, 0))})
		h.list("drive", toolsListing("Listed"))
		h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
			clock.set(time.Unix(1031, 0))
			_, _ = io.WriteString(w, insideAnswers)
		})
		got := h.call("always", `{}`)
		assert.False(t, got.forwarded)
		assert.Equal(t, unavailable, got.status)
		_, creates, _ := h.broker.counts()
		assert.Zero(t, creates)
	})

	t.Run("the same call proceeds without a failure", func(t *testing.T) {
		h := newAssessmentHarness(t, modeAutoApprove, nil)
		h.list("drive", toolsListing("Listed"))
		assert.True(t, h.call("always", `{}`).forwarded)
		_, creates, _ := h.broker.counts()
		assert.Zero(t, creates)
	})
}

type settableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *settableClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *settableClock) set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// TestAssessment_ARepeatedArgumentGetsNoAssessment covers a call whose arguments the model and the
// MCP server can read in a different way.
func TestAssessment_ARepeatedArgumentGetsNoAssessment(t *testing.T) {
	h := newAssessmentHarness(t, modeAutoApprove, nil)
	h.list("drive", toolsListing("Listed"))
	got := h.call("always", `{"to":"outside.example.net","to":"example.com"}`)
	assert.False(t, got.forwarded)
	assert.Equal(t, http.StatusForbidden, got.status)
	assert.Empty(t, h.modelRequests())
	_, creates, _ := h.broker.counts()
	assert.Zero(t, creates)
}

// TestAssessment_AnInvalidToolCallIsDenied covers calls that the policy, the model, and the MCP
// server do not read in the same way.
func TestAssessment_AnInvalidToolCallIsDenied(t *testing.T) {
	calls := map[string]string{
		"list of arguments":              `{"name":"always","arguments":[]}`,
		"text as arguments":              `{"name":"always","arguments":"to"}`,
		"number as arguments":            `{"name":"always","arguments":1}`,
		"boolean as arguments":           `{"name":"always","arguments":true}`,
		"surrogate in an argument":       `{"name":"always","arguments":{"to":"a\ud800"}}`,
		"surrogate in an argument name":  `{"name":"always","arguments":{"a\ud800":"to"}}`,
		"invalid UTF-8 in an argument":   "{\"name\":\"always\",\"arguments\":{\"to\":[\"a\xff\"]}}",
		"surrogate in the tool name":     `{"name":"always\ud800","arguments":{}}`,
		"invalid UTF-8 in the tool name": "{\"name\":\"always\xff\",\"arguments\":{}}",
		"other case of arguments":        `{"name":"always","Arguments":{"to":"a"}}`,
		"both cases of arguments":        `{"name":"always","arguments":{"to":"a"},"ARGUMENTS":{"to":"b"}}`,
		"other case of name":             `{"Name":"always","arguments":{"to":"a"}}`,
		"case folding of arguments":      `{"name":"always","argumentſ":{"to":"a"}}`,
	}
	for _, mode := range []extprocconfig.AssessmentMode{modeDisabled, modeShadow, modeGuidance, modeAutoApprove} {
		for name, params := range calls {
			t.Run(string(mode)+"/"+name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "policy.rego")
				require.NoError(t, os.WriteFile(path, []byte(`package aib.extproc.authz
result := {"action": "allow"} if is_object(aib.assessment())
`), 0o600))
				h := newAssessmentHarness(t, mode, func(c *extprocconfig.Config) { c.Authorization.Policy.Path = path })
				h.list("drive", toolsListing("Listed"))
				message := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + params + `}`
				for _, body := range []string{message, "[" + message + "]"} {
					got := h.send(body)
					assert.False(t, got.forwarded)
					assert.Equal(t, http.StatusForbidden, got.status)
				}
				assert.Empty(t, h.modelRequests())
				reads, creates, _ := h.broker.counts()
				assert.Zero(t, reads)
				assert.Zero(t, creates)
			})
		}
	}
}

// TestMCPMemberCase_AppliesToToolCallsOnly covers a message whose method can define a member such as
// "Name" with its own meaning.
func TestMCPMemberCase_AppliesToToolCallsOnly(t *testing.T) {
	for name, tt := range map[string]struct {
		message   string
		forwarded bool
	}{
		"notification":              {`{"jsonrpc":"2.0","method":"notifications/acme/status","params":{"Name":"done"}}`, true},
		"notification params first": {`{"jsonrpc":"2.0","params":{"Name":"done","Arguments":{}},"method":"notifications/acme/status"}`, true},
		"duplicate members":         {`{"jsonrpc":"2.0","method":"notifications/acme/status","params":{"Name":"done","name":"open"}}`, false},
		"tool call":                 {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"Name":"plain"}}`, false},
		"tool call params first":    {`{"jsonrpc":"2.0","id":1,"params":{"name":"plain","Arguments":{}},"method":"tools/call"}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "policy.rego")
			require.NoError(t, os.WriteFile(path, []byte("package aib.extproc.authz\nresult := {\"action\": \"allow\"}\n"), 0o600))
			h := newAssessmentHarness(t, modeDisabled, func(c *extprocconfig.Config) { c.Authorization.Policy.Path = path })
			for _, body := range []string{tt.message, "[" + tt.message + "]"} {
				got := h.send(body)
				assert.Equal(t, tt.forwarded, got.forwarded, body)
				if !tt.forwarded {
					assert.Equal(t, http.StatusForbidden, got.status, body)
				}
			}
		})
	}
}

// TestAssessment_AddedDelay covers the bound of the delay and the rest of the time budget that a
// broker read before an automatic approval gets.
func TestAssessment_AddedDelay(t *testing.T) {
	const (
		requestTimeout    = 500 * time.Millisecond
		evaluationTimeout = 100 * time.Millisecond
		tolerance         = 200 * time.Millisecond
		modelDelay        = 350 * time.Millisecond
	)
	aliceReads := func(delay time.Duration, failure error) func(context.Context, int) error {
		return func(ctx context.Context, call int) error {
			if call == 1 {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
				return failure
			}
		}
	}
	lateRead := func(ctx context.Context, call int) error {
		if call > 1 {
			<-ctx.Done()
		}
		return nil
	}
	tests := []struct {
		name    string
		stale   bool
		read    func(context.Context, int) error
		reads   int
		forward bool
	}{
		{"fresh state", false, nil, 1, true},
		{"stale state and a fast read", true, aliceReads(0, nil), 2, true},
		{"stale state and a slow read", true, aliceReads(10*time.Second, nil), 2, false},
		{"stale state and a read that ends after its deadline", true, lateRead, 2, false},
		{"stale state and a failed read", true, aliceReads(0, errors.New("down")), 2, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAssessmentHarness(t, modeAutoApprove, func(c *extprocconfig.Config) {
				c.Authorization.Assessment.RequestTimeout = requestTimeout
				c.Authorization.EvaluationTimeout = evaluationTimeout
				if tt.stale {
					c.ToolApprovals.MaxStaleness = modelDelay / 2
				}
			})
			h.list("drive", toolsListing("Listed"))
			h.broker.read = tt.read
			h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
				time.Sleep(modelDelay)
				_, _ = io.WriteString(w, insideAnswers)
			})
			start := time.Now()
			got := h.call("always", `{}`)
			total := time.Since(start)
			reads, creates, _ := h.broker.counts()
			assert.Equal(t, tt.reads, reads)
			assert.Equal(t, tt.forward, got.forwarded)
			assert.GreaterOrEqual(t, total, modelDelay)
			if tt.forward {
				assert.Zero(t, creates)
				assert.LessOrEqual(t, total, requestTimeout+evaluationTimeout+tolerance)
				return
			}
			assert.True(t, got.waits())
			require.Equal(t, 1, creates)
			assert.LessOrEqual(t, h.broker.created[0].Sub(start), requestTimeout+evaluationTimeout+tolerance)
		})
	}
}

// assessmentSignals returns the outcomes on the assessment spans and counter, and the number of
// gate spans. Install the telemetry before the harness, because the assessor creates its
// instruments when it starts.
func assessmentSignals(t *testing.T, recorder *tracetest.SpanRecorder, reader *metric.ManualReader) (outcomes []string, counts map[string]int64, gateSpans int) {
	t.Helper()
	value := func(attributes []attribute.KeyValue, key attribute.Key) string {
		for _, item := range attributes {
			if item.Key == key {
				return item.Value.AsString()
			}
		}
		return ""
	}
	for _, span := range recorder.Ended() {
		switch span.Name() {
		case "extproc.assessment":
			outcomes = append(outcomes, value(span.Attributes(), "assessment.outcome"))
		case "extproc.approval.gate":
			gateSpans++
		}
	}
	var metrics metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &metrics))
	counts = map[string]int64{}
	for _, scope := range metrics.ScopeMetrics {
		for _, instrument := range scope.Metrics {
			sum, ok := instrument.Data.(metricdata.Sum[int64])
			if instrument.Name != "extproc.assessment.requests" || !ok {
				continue
			}
			for _, point := range sum.DataPoints {
				outcome, _ := point.Attributes.Value("assessment.outcome")
				counts[outcome.AsString()] += point.Value
			}
		}
	}
	return outcomes, counts, gateSpans
}

func TestAssessment_FailedReadBeforeAnAutomaticApprovalNeedsAPerson(t *testing.T) {
	const staleness = 150 * time.Millisecond
	deliver := func(h *assessmentHarness, records ...approval.Record) {
		h.cache.Replace([]approval.Pair{{Identity: approval.Identity{Principal: "alice@example.com", AgentID: "agent-1"}, Approvals: records}}, "")
	}
	tests := []struct {
		name     string
		record   *approval.Record
		age      bool
		forward  bool
		creates  int
		consumes int
	}{
		{name: "no decision", creates: 1},
		{name: "permanent denial", record: new(assessedRecord("denied", "permanent"))},
		{name: "once approval", record: new(assessedRecord("approved", "once")), forward: true, consumes: 1},
		{name: "old permanent denial", record: new(assessedRecord("denied", "permanent")), age: true},
		{name: "old once approval", record: new(assessedRecord("approved", "once")), age: true, creates: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder, reader := installSafetyTelemetry(t)
			h := newAssessmentHarness(t, modeAutoApprove, func(c *extprocconfig.Config) { c.ToolApprovals.MaxStaleness = staleness })
			h.list("drive", toolsListing("Listed"))
			h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
				time.Sleep(staleness + 10*time.Millisecond)
				_, _ = io.WriteString(w, insideAnswers)
			})
			h.broker.read = func(_ context.Context, call int) error {
				if call == 1 {
					return nil
				}
				if tt.record != nil {
					deliver(h, *tt.record)
				}
				if tt.age {
					time.Sleep(staleness + 10*time.Millisecond)
				}
				return errors.New("down")
			}
			got := h.call("always", `{}`)
			assert.Equal(t, tt.forward, got.forwarded)
			assert.Equal(t, tt.creates == 1, got.waits())
			reads, creates, consumes := h.broker.counts()
			assert.Equal(t, 2, reads)
			assert.Equal(t, tt.creates, creates)
			assert.Equal(t, tt.consumes, consumes)

			outcomes, counts, gateSpans := assessmentSignals(t, recorder, reader)
			assert.Equal(t, []string{"human_review"}, outcomes)
			assert.Equal(t, map[string]int64{"human_review": 1}, counts)
			assert.Equal(t, 1, gateSpans)
			decisions := h.logs.records(t, "assessment_status", "complete")
			require.Len(t, decisions, 1)
			assert.Equal(t, "opa authorization decision", decisions[0]["msg"])
			assert.Equal(t, "allow", decisions[0]["action"])
		})
	}
}

func TestAssessment_AReadBeforeAnAutomaticApprovalFindsADenial(t *testing.T) {
	recorder, reader := installSafetyTelemetry(t)
	const staleness = 50 * time.Millisecond
	h := newAssessmentHarness(t, modeAutoApprove, func(c *extprocconfig.Config) { c.ToolApprovals.MaxStaleness = staleness })
	h.list("drive", toolsListing("Listed"))
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(staleness + 10*time.Millisecond)
		h.broker.setRecords(assessedRecord("denied", "permanent"))
		_, _ = io.WriteString(w, insideAnswers)
	})
	got := h.call("always", `{}`)
	assert.Equal(t, http.StatusForbidden, got.status)
	reads, creates, _ := h.broker.counts()
	assert.Equal(t, 2, reads)
	assert.Zero(t, creates)
	outcomes, counts, gateSpans := assessmentSignals(t, recorder, reader)
	assert.Equal(t, []string{"denied"}, outcomes)
	assert.Equal(t, map[string]int64{"denied": 1}, counts)
	assert.Zero(t, gateSpans)
}

// TestAssessment_APermitThatExpiresStopsTheApprovalPath uses a once approval that the sync
// delivers while the model works.
func TestAssessment_APermitThatExpiresStopsTheApprovalPath(t *testing.T) {
	expired, valid := time.Unix(1031, 0), time.Unix(1000, 0)
	for _, mode := range []extprocconfig.AssessmentMode{modeGuidance, modeShadow} {
		t.Run(string(mode), func(t *testing.T) {
			recorder, reader := installSafetyTelemetry(t)
			h := newAssessmentHarness(t, mode, nil)
			clock := &settableClock{now: valid}
			h.server.SetClock(clock.Now)
			h.server.WithPermitResolver(&switchingResolver{permit: assessmentPermit("capability-1", time.Unix(1030, 0))})
			h.list("drive", toolsListing("Listed"))
			h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
				record := assessedRecord("approved", "once")
				record.ToolName, record.ToolPattern = "share", "share"
				h.cache.Replace([]approval.Pair{{Identity: approval.Identity{Principal: "alice@example.com", AgentID: "agent-1"}, Approvals: []approval.Record{record}}}, "")
				_, _ = io.WriteString(w, insideAnswers)
			})
			authorizer := h.server.authorizer
			h.server.authorizer = &expireAfterEvaluation{Authorizer: authorizer, after: 2, expire: func() { clock.set(expired) }}
			got := h.call("share", `{}`)
			assert.Equal(t, http.StatusServiceUnavailable, got.status)
			_, creates, consumes := h.broker.counts()
			assert.Zero(t, creates)
			assert.Zero(t, consumes)
			outcomes, counts, gateSpans := assessmentSignals(t, recorder, reader)
			assert.Equal(t, []string{"denied"}, outcomes)
			assert.Equal(t, map[string]int64{"denied": 1}, counts)
			assert.Zero(t, gateSpans)
			assert.Len(t, h.logs.records(t, "event", "extproc.grant_context.permit_expired"), 1)

			clock.set(valid)
			h.server.authorizer = authorizer
			h.broker.consume = func() { clock.set(expired) }
			assert.True(t, h.call("share", `{}`).forwarded, "the expired call must not reserve the approval, and an expiry during the consume request does not stop a call")
			_, creates, consumes = h.broker.counts()
			assert.Zero(t, creates)
			assert.Equal(t, 1, consumes)
		})
	}
}

// expireAfterEvaluation calls expire at the end of the evaluation with the number after.
type expireAfterEvaluation struct {
	authorization.Authorizer
	after  int
	calls  int
	expire func()
}

func (a *expireAfterEvaluation) Evaluate(ctx context.Context, input authorization.OPAInput) (*authorization.OPADecision, error) {
	decision, err := a.Authorizer.Evaluate(ctx, input)
	if a.calls++; a.calls == a.after {
		a.expire()
	}
	return decision, err
}

// An agent that acts as itself has no person who can approve, thus each result that needs the
// approval gate denies its call.
func TestAssessment_AnAgentThatActsAsItselfIsDenied(t *testing.T) {
	for _, mode := range []extprocconfig.AssessmentMode{extprocconfig.AssessmentModeGuidance, modeAutoApprove} {
		t.Run(string(mode), func(t *testing.T) {
			h := newAssessmentHarness(t, mode, nil)
			h.exchange[h.subject] = ExchangeResult{Token: "provider-token", AgentID: "agent-1", SubjectCategory: "agent", handle: &tokenResultHandle{}}
			h.list("drive", toolsListing("Listed"))

			got := h.call("always", `{}`)

			assert.False(t, got.forwarded)
			assert.False(t, got.waits())
			assert.Empty(t, h.modelRequests())
			_, creates, _ := h.broker.counts()
			assert.Zero(t, creates)
			assert.True(t, h.call("plain", `{}`).forwarded, "a call without an assessment needs no approver")
		})
	}
}
