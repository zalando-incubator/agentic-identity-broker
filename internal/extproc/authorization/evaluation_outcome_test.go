package authorization_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	sdktest "github.com/open-policy-agent/opa/v1/sdk/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// lockedBuffer collects log output. The SDK writes records from its own goroutines.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func (b *lockedBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buffer.Reset()
}

const outcomePolicy = `package aib.extproc.authz

result := {"action": "allow"} if input.case == "result"

result := {"action": "allow"} if input.case == "error"

result := {"action": "deny"} if input.case == "error"

result := {"action": "allow"} if {
	input.case == "timeout"
	count([1 | some a in numbers.range(1, 5000); some b in numbers.range(1, 5000); a == b + 5000]) == 0
}

result := {"action": "approval_required", "approval_context": {"description": aib.assessment().status, "risk_level": "medium"}} if input.case == "assessment"
`

// outcomeAuthorizers returns an authorizer with the prepared query and one with the OPA SDK.
func outcomeAuthorizers(t *testing.T, policy string, logger *slog.Logger) map[string]*authorization.OPAAuthorizer {
	t.Helper()
	bundles := sdktest.MustNewServer(sdktest.MockBundle("/bundles/bundle.tar.gz", map[string]string{"policy.rego": policy}))
	t.Cleanup(bundles.Stop)
	authorizers := map[string]*authorization.OPAAuthorizer{}
	for name, cfg := range map[string]*config.AuthorizationConfig{
		"prepared query": authzConfig(writePolicy(t, policy)),
		"sdk":            authzSDKConfig(writeOPAConfigFile(t, bundles.URL())),
	} {
		cfg.EvaluationTimeout = 500 * time.Millisecond
		authorizer, err := authorization.NewOPAAuthorizer(cfg, logger)
		require.NoError(t, err)
		t.Cleanup(func() { authorizer.Stop(context.Background()) })
		require.Eventually(t, func() bool {
			decision, err := authorizer.Evaluate(context.Background(), authorization.OPAInput{"case": "result"})
			return err == nil && decision.Outcome == authorization.EvaluationResult
		}, 10*time.Second, 5*time.Millisecond, "the bundle must be active")
		authorizers[name] = authorizer
	}
	return authorizers
}

func newAssessor(t *testing.T, mode config.AssessmentMode) *assessment.Assessor {
	t.Helper()
	assessor, err := assessment.NewAssessor(context.Background(), &config.Config{Authorization: config.AuthorizationConfig{
		Assessment: config.AssessmentConfig{Mode: mode, Endpoint: "http://127.0.0.1:1/v1/decisions", Questions: config.DefaultAssessmentQuestions()},
	}}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return assessor
}

func TestOPAAuthorizer_EvaluationOutcome(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	var output lockedBuffer
	assessor := newAssessor(t, config.AssessmentModeGuidance)
	tests := []struct {
		input, action string
		outcome       authorization.EvaluationOutcome
		resultCode    string
		records       int
	}{
		{"result", "allow", authorization.EvaluationResult, "ok", 1},
		{"undefined", "deny", authorization.EvaluationUndefined, "undefined", 1},
		{"error", "deny", authorization.EvaluationError, "error", 1},
		{"timeout", "deny", authorization.EvaluationTimeout, "error", 1},
		{"assessment", "deny", authorization.EvaluationAssessmentRequested, "assessment_requested", 0},
	}
	for name, authorizer := range outcomeAuthorizers(t, outcomePolicy, slog.New(slog.NewJSONHandler(&output, nil))) {
		for _, tt := range tests {
			t.Run(name+" "+tt.input, func(t *testing.T) {
				output.Reset()
				recorder.Reset()
				ctx := assessment.WithEvaluation(context.Background(), assessor.NewRequestingEvaluation())
				decision, err := authorizer.Evaluate(ctx, authorization.OPAInput{"type": "mcp_tool_call", "case": tt.input})
				require.NoError(t, err)
				assert.Equal(t, tt.action, decision.Action)
				assert.Equal(t, tt.outcome, decision.Outcome)
				assert.Equal(t, tt.records, strings.Count(output.String(), `"msg":"opa authorization decision"`))
				assert.NotContains(t, output.String(), "assessment_")

				spans := recorder.Ended()
				require.Len(t, spans, 1)
				attributes := attributeMap(spans[0].Attributes())
				assert.Equal(t, tt.resultCode, attributes["authorization.result_code"])
				_, hasAction := attributes["authorization.action"]
				assert.Equal(t, tt.records == 1, hasAction)
				if tt.outcome == authorization.EvaluationAssessmentRequested {
					assert.Equal(t, codes.Unset, spans[0].Status().Code)
					assert.NotContains(t, output.String(), "ERROR")
				}
			})
		}
	}
}

// decisionRecord returns the only decision record of output. The SDK writes other records.
func decisionRecord(t *testing.T, output string) map[string]any {
	t.Helper()
	var found map[string]any
	for line := range strings.Lines(output) {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if record["msg"] == "opa authorization decision" {
			require.Nil(t, found, "one decision record")
			found = record
		}
	}
	require.NotNil(t, found)
	return found
}

func TestOPAAuthorizer_RecordHasTheAssessment(t *testing.T) {
	var output lockedBuffer
	enabled, shadow := newAssessor(t, config.AssessmentModeAutoApprove), newAssessor(t, config.AssessmentModeShadow)
	assessed := assessment.Assessment{Status: assessment.StatusIncomplete, Model: "answering-model", Answers: map[string]assessment.Answer{
		"leaves": {Type: config.AssessmentQuestionPredicate, Status: assessment.AnswerAnswered, Probability: 0.25},
		"effect": {Type: config.AssessmentQuestionScore, Status: assessment.AnswerAnswered, Probabilities: []float64{0.1, 0.9}},
		"other":  {Type: config.AssessmentQuestionPredicate, Status: assessment.AnswerRefused},
	}}
	tests := map[string]struct {
		input      string
		evaluation *assessment.Evaluation
		mode       string
	}{
		"assessment in auto approve":         {"assessment", enabled.NewEvaluation(assessed), "auto_approve"},
		"assessment in shadow":               {"assessment", shadow.NewEvaluation(assessed), "shadow"},
		"first evaluation in shadow":         {"assessment", shadow.NewDisabledEvaluation(), ""},
		"disabled mode":                      {"assessment", nil, ""},
		"evaluation without a function call": {"result", enabled.NewEvaluation(assessed), ""},
	}
	for name, authorizer := range outcomeAuthorizers(t, outcomePolicy, slog.New(slog.NewJSONHandler(&output, nil))) {
		for testName, tt := range tests {
			t.Run(name+" "+testName, func(t *testing.T) {
				output.Reset()
				ctx := assessment.WithEvaluation(context.Background(), tt.evaluation)
				_, err := authorizer.Evaluate(ctx, authorization.OPAInput{
					"type": "mcp_tool_call", "case": tt.input,
					"mcp": map[string]any{"tool_name": "drive.share_file", "arguments": map[string]any{"synthetic_name": "synthetic_value"}},
				})
				require.NoError(t, err)
				record := decisionRecord(t, output.String())
				if tt.mode == "" {
					assert.NotContains(t, output.String(), "assessment_")
				} else {
					assert.Equal(t, tt.mode, record["assessment_mode"])
					assert.Equal(t, "incomplete", record["assessment_status"])
					assert.Equal(t, map[string]any{"leaves": 0.25, "effect": []any{0.1, 0.9}, "other": "refused"}, record["assessment_answers"])
				}
				for _, absent := range []string{"synthetic_name", "synthetic_value", "answering-model"} {
					assert.NotContains(t, output.String(), absent)
				}
			})
		}
	}
}
