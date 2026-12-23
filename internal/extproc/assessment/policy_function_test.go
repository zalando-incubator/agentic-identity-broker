package assessment

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"
	opasdk "github.com/open-policy-agent/opa/v1/sdk"
	sdktest "github.com/open-policy-agent/opa/v1/sdk/test"
	"github.com/open-policy-agent/opa/v1/topdown/builtins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const functionPolicy = `package aib.extproc.authz

default result := {"action": "deny"}

assessment := aib.assessment()

assessed if assessment.status == "complete"

result := {"action": "allow"} if input.tool == "read"

result := {"action": "approval_required", "status": assessment.status} if {
	input.tool == "share"
	not assessed
}

result := {"action": "deny", "model": assessment.model} if {
	input.tool == "share"
	assessed
	assessment.answers.leaves.probability >= 0.7
}

result := {"action": "allow", "model": assessment.model} if {
	input.tool == "share"
	assessed
	assessment.answers.leaves.probability < 0.7
}
`

type evaluate func(ctx context.Context, tool string) (map[string]any, error)

type decisionLog struct {
	mu      sync.Mutex
	entries []map[string]any
}

func (l *decisionLog) find(model string) map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, entry := range l.entries {
		if result, ok := entry["result"].(map[string]any); ok && result["model"] == model {
			return entry
		}
	}
	return nil
}

func queryEvaluation(t *testing.T) evaluate {
	t.Helper()
	query, err := rego.New(rego.Query("data.aib.extproc.authz.result"), rego.Module("policy.rego", functionPolicy)).PrepareForEval(context.Background())
	require.NoError(t, err)
	return func(ctx context.Context, tool string) (map[string]any, error) {
		results, err := query.Eval(ctx, rego.EvalInput(map[string]any{"tool": tool}))
		if err != nil {
			return nil, err
		}
		require.Len(t, results, 1)
		result, ok := results[0].Expressions[0].Value.(map[string]any)
		require.True(t, ok)
		return result, nil
	}
}

func sdkEvaluation(t *testing.T) (evaluate, *decisionLog) {
	t.Helper()
	bundles := sdktest.MustNewServer(sdktest.MockBundle("/bundles/bundle.tar.gz", map[string]string{"policy.rego": functionPolicy}))
	t.Cleanup(bundles.Stop)
	log := &decisionLog{}
	logs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := gzip.NewReader(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var entries []map[string]any
		if err := json.NewDecoder(reader).Decode(&entries); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		log.mu.Lock()
		log.entries = append(log.entries, entries...)
		log.mu.Unlock()
	}))
	t.Cleanup(logs.Close)
	settings := `{"services": {"bundles": {"url": "` + bundles.URL() + `"}, "logs": {"url": "` + logs.URL + `"}},
		"bundles": {"authz": {"service": "bundles", "resource": "/bundles/bundle.tar.gz"}},
		"decision_logs": {"service": "logs", "reporting": {"min_delay_seconds": 1, "max_delay_seconds": 1}}}`
	opa, err := opasdk.New(context.Background(), opasdk.Options{Config: bytes.NewReader([]byte(settings))})
	require.NoError(t, err)
	t.Cleanup(func() { opa.Stop(context.Background()) })
	return func(ctx context.Context, tool string) (map[string]any, error) {
		decision, err := opa.Decision(ctx, opasdk.DecisionOptions{
			Path: "/aib/extproc/authz/result", Input: map[string]any{"tool": tool}, NDBCache: builtins.NDBCache{},
		})
		if err != nil {
			return nil, err
		}
		result, ok := decision.Result.(map[string]any)
		require.True(t, ok)
		return result, nil
	}, log
}

func testAssessor(t *testing.T, mode config.AssessmentMode) *Assessor {
	t.Helper()
	cfg := testConfig("http://127.0.0.1:1/v1/decisions")
	cfg.Authorization.Assessment.Mode = mode
	assessor, err := NewAssessor(context.Background(), cfg, discardLogger())
	require.NoError(t, err)
	return assessor
}

func leavesAssessment(model string, probability float64) Assessment {
	return Assessment{Status: StatusComplete, Model: model, Answers: map[string]Answer{
		"leaves": {Type: config.AssessmentQuestionPredicate, Status: AnswerAnswered, Probability: probability},
	}}
}

func TestPolicyFunction(t *testing.T) {
	sdk, log := sdkEvaluation(t)
	assessor := testAssessor(t, config.AssessmentModeGuidance)
	for name, eval := range map[string]evaluate{"prepared query": queryEvaluation(t), "sdk": sdk} {
		t.Run(name, func(t *testing.T) {
			result, err := eval(context.Background(), "share")
			require.NoError(t, err)
			assert.Equal(t, "disabled", result["status"], "the function has no state in the disabled mode")

			result, err = eval(WithEvaluation(context.Background(), assessor.NewDisabledEvaluation()), "share")
			require.NoError(t, err)
			assert.Equal(t, "disabled", result["status"])

			result, err = eval(WithEvaluation(context.Background(), assessor.NewNotApplicableEvaluation()), "share")
			require.NoError(t, err)
			assert.Equal(t, "not_applicable", result["status"])

			result, err = eval(WithEvaluation(context.Background(), assessor.NewEvaluation(assessor.NotRequired())), "share")
			require.NoError(t, err)
			assert.Equal(t, "not_required", result["status"])

			unused := assessor.NewRequestingEvaluation()
			result, err = eval(WithEvaluation(context.Background(), unused), "read")
			require.NoError(t, err)
			assert.Equal(t, "allow", result["action"])
			assert.False(t, unused.Called())

			stopped := assessor.NewRequestingEvaluation()
			_, err = eval(WithEvaluation(context.Background(), stopped), "share")
			require.Error(t, err)
			assert.True(t, Requested(err))
			assert.True(t, stopped.Called())

			for model, want := range map[string]struct {
				probability float64
				action      string
			}{name + " high": {0.9, "deny"}, name + " low": {0.1, "allow"}} {
				evaluation := assessor.NewEvaluation(leavesAssessment(model, want.probability))
				result, err = eval(WithEvaluation(context.Background(), evaluation), "share")
				require.NoError(t, err)
				assert.Equal(t, want.action, result["action"])
				assert.Equal(t, model, result["model"])
				assert.EqualValues(t, 1, evaluation.calls.Load(), "each rule reads the same result")
			}
		})
	}

	for model, probability := range map[string]float64{"sdk high": 0.9, "sdk low": 0.1} {
		require.Eventually(t, func() bool { return log.find(model) != nil }, 10*time.Second, 20*time.Millisecond)
		recorded, err := json.Marshal(log.find(model)["nd_builtin_cache"])
		require.NoError(t, err)
		want, err := json.Marshal(leavesAssessment(model, probability).Object())
		require.NoError(t, err)
		assert.JSONEq(t, `{"aib.assessment": {"[]": `+string(want)+`}}`, string(recorded))
	}
}

func TestRequested_OnlyForTheStopOfTheFunction(t *testing.T) {
	assert.False(t, Requested(nil))
	assert.False(t, Requested(errors.New("assessment requested")))
	assert.False(t, Requested(rego.NewHaltError(errors.New("a different stop"))))
	assert.True(t, Requested(fmt.Errorf("wrapped: %w", errRequested)))
}

func TestEvaluation_Recorded(t *testing.T) {
	assessor := testAssessor(t, config.AssessmentModeShadow)
	recorded := func(evaluation *Evaluation, calls int32) bool {
		if evaluation != nil {
			evaluation.calls.Store(calls)
		}
		_, _, ok := evaluation.Recorded()
		return ok
	}
	assert.False(t, recorded(nil, 0))
	assert.False(t, recorded(assessor.NewDisabledEvaluation(), 1))
	assert.False(t, recorded(assessor.NewRequestingEvaluation(), 1))
	assert.False(t, recorded(assessor.NewEvaluation(leavesAssessment("m", 0.1)), 0))
	assert.True(t, recorded(assessor.NewEvaluation(leavesAssessment("m", 0.1)), 1))

	evaluation := assessor.NewEvaluation(leavesAssessment("m", 0.1))
	evaluation.calls.Store(1)
	mode, assessed, _ := evaluation.Recorded()
	assert.Equal(t, config.AssessmentModeShadow, mode)
	assert.Equal(t, leavesAssessment("m", 0.1), assessed)
}
