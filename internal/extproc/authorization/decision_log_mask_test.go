package authorization

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/plugins"
	"github.com/open-policy-agent/opa/v1/plugins/logs"
	opasdk "github.com/open-policy-agent/opa/v1/sdk"
	sdktest "github.com/open-policy-agent/opa/v1/sdk/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/assessment"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const maskedLogPolicy = `package aib.extproc.authz

assessment := aib.assessment()

# The operands and the result of this function are also in the cache for non-deterministic functions.
bucket := rand.intn(input.mcp.arguments.file_id, 5)

result := {"action": "approval_required"} if {
	bucket >= 0
	assessment.status == "complete"
}

result := {"action": "allow"} if {
	bucket >= 0
	assessment.status == "disabled"
}
`

type decisionLogCapture struct {
	manager *plugins.Manager

	mu     sync.Mutex
	events []logs.EventV1
}

// Start reports the plugin as ready, because the SDK waits for each plugin.
func (c *decisionLogCapture) Start(context.Context) error {
	c.manager.UpdatePluginStatus("capture", &plugins.Status{State: plugins.StateOK})
	return nil
}

func (c *decisionLogCapture) Stop(context.Context)                           {}
func (c *decisionLogCapture) Reconfigure(context.Context, any)               {}
func (c *decisionLogCapture) Validate(*plugins.Manager, []byte) (any, error) { return nil, nil }

func (c *decisionLogCapture) New(manager *plugins.Manager, _ any) plugins.Plugin {
	c.manager = manager
	return c
}

func (c *decisionLogCapture) Log(_ context.Context, event logs.EventV1) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, event)
	return nil
}

// publishedMask returns the mask policy of the operator guide.
func publishedMask(t *testing.T) string {
	t.Helper()
	guide, err := os.ReadFile("../../../docs/guides/assess-tool-calls.md")
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(guide), "```rego\npackage system.log\n")
	require.True(t, found, "the guide must have the mask policy")
	mask, _, found := strings.Cut(rest, "```")
	require.True(t, found)
	return "package system.log\n" + mask
}

type loggedEvaluation struct {
	mode    config.AssessmentMode
	state   func(*assessment.Assessor) *assessment.Evaluation
	action  string
	outcome EvaluationOutcome
}

var (
	stoppedEvaluation  = loggedEvaluation{config.AssessmentModeGuidance, (*assessment.Assessor).NewRequestingEvaluation, ActionDeny, EvaluationAssessmentRequested}
	assessedEvaluation = loggedEvaluation{config.AssessmentModeGuidance, func(a *assessment.Assessor) *assessment.Evaluation {
		return a.NewEvaluation(assessment.Assessment{Status: assessment.StatusComplete})
	}, ActionApprovalRequired, EvaluationResult}
	shadowEvaluation   = loggedEvaluation{config.AssessmentModeShadow, (*assessment.Assessor).NewDisabledEvaluation, ActionAllow, EvaluationResult}
	disabledEvaluation = loggedEvaluation{config.AssessmentModeDisabled, nil, ActionAllow, EvaluationResult}
)

func decisionLogEvents(t *testing.T, modules map[string]string, evaluations ...loggedEvaluation) []map[string]any {
	t.Helper()
	server := sdktest.MustNewServer(sdktest.MockBundle("/bundles/bundle.tar.gz", modules))
	t.Cleanup(server.Stop)
	capture := &decisionLogCapture{}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	engine, err := opasdk.New(ctx, opasdk.Options{
		Config: strings.NewReader(`{"services": {"bundles": {"url": "` + server.URL() + `"}},` +
			`"bundles": {"app": {"service": "bundles", "resource": "/bundles/bundle.tar.gz"}},` +
			`"decision_logs": {"plugin": "capture"}, "plugins": {"capture": {}}}`),
		V1Compatible: true,
		Plugins:      map[string]plugins.Factory{"capture": capture},
	})
	require.NoError(t, err)
	authorizer := &OPAAuthorizer{
		sdkOPA: engine, stopCh: make(chan struct{}), logger: slog.New(slog.DiscardHandler),
		cfg: &config.AuthorizationConfig{EvaluationTimeout: 5 * time.Second, Policy: config.PolicyConfig{Package: "aib.extproc.authz", Decision: "result"}},
	}
	t.Cleanup(func() { authorizer.Stop(context.Background()) })

	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"drive.share_file","arguments":{"file_id":"argument-marker"}}}`)
	var parsed map[string]any
	require.NoError(t, json.Unmarshal(body, &parsed))
	builder, err := NewInputBuilder("mcp", map[string]string{":method": "POST", ":path": "/mcp"}, "google-drive-mcp", ContextInput{})
	require.NoError(t, err)
	input, err := builder.Build(body, parsed)
	require.NoError(t, err)

	for _, evaluation := range evaluations {
		evaluationCtx := t.Context()
		if evaluation.state != nil {
			assessor, err := assessment.NewAssessor(t.Context(), &config.Config{Authorization: config.AuthorizationConfig{
				Assessment: config.AssessmentConfig{Mode: evaluation.mode, Questions: config.DefaultAssessmentQuestions(), RequestTimeout: time.Second},
			}}, slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			evaluationCtx = assessment.WithEvaluation(evaluationCtx, evaluation.state(assessor))
		}
		decision, err := authorizer.Evaluate(evaluationCtx, input)
		require.NoError(t, err)
		require.Equal(t, evaluation.outcome, decision.Outcome)
		require.Equal(t, evaluation.action, decision.Action)
	}

	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Len(t, capture.events, len(evaluations))
	events := make([]map[string]any, 0, len(capture.events))
	for _, event := range capture.events {
		encoded, err := json.Marshal(event)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		decoded["encoded"] = string(encoded)
		events = append(events, decoded)
	}
	return events
}

func TestDecisionLogMask_RemovesTheArgumentsFromEachEvaluation(t *testing.T) {
	events := decisionLogEvents(t, map[string]string{"policy.rego": maskedLogPolicy, "mask.rego": publishedMask(t)},
		stoppedEvaluation, assessedEvaluation, shadowEvaluation, disabledEvaluation)

	for _, event := range events {
		assert.NotContains(t, event["encoded"], "argument-marker")
		assert.ElementsMatch(t, []any{
			"/input/mcp/arguments", "/input/parsed_body/params/arguments", "/input/attributes/request/http/body",
		}, event["erased"])
	}
	assert.NotContains(t, events[0], "result")
	assert.Contains(t, events[0], "error")
	assert.Empty(t, events[0]["nd_builtin_cache"])
	for index, status := range map[int]string{1: "complete", 2: "disabled"} {
		assert.Equal(t, map[string]any{
			"aib.assessment": map[string]any{"[]": map[string]any{"status": status, "answers": map[string]any{}}},
		}, events[index]["nd_builtin_cache"])
	}
	assert.Nil(t, events[3]["nd_builtin_cache"])
}

func TestDecisionLog_HasTheArgumentsWithoutTheMask(t *testing.T) {
	for _, event := range decisionLogEvents(t, map[string]string{"policy.rego": maskedLogPolicy}, stoppedEvaluation, assessedEvaluation, shadowEvaluation, disabledEvaluation) {
		assert.Equal(t, 3, strings.Count(event["encoded"].(string), "argument-marker"))
	}
}
