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

result := {"action": "approval_required"} if assessment.status == "complete"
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

func decisionLogEvents(t *testing.T, modules map[string]string) []map[string]any {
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

	assessor, err := assessment.NewAssessor(t.Context(), &config.Config{Authorization: config.AuthorizationConfig{
		Assessment: config.AssessmentConfig{Mode: config.AssessmentModeGuidance, Questions: config.DefaultAssessmentQuestions(), RequestTimeout: time.Second},
	}}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	stopped, err := authorizer.Evaluate(assessment.WithEvaluation(t.Context(), assessor.NewRequestingEvaluation()), input)
	require.NoError(t, err)
	require.Equal(t, EvaluationAssessmentRequested, stopped.Outcome)
	decided, err := authorizer.Evaluate(assessment.WithEvaluation(t.Context(), assessor.NewEvaluation(assessment.Assessment{Status: assessment.StatusComplete})), input)
	require.NoError(t, err)
	require.Equal(t, ActionApprovalRequired, decided.Action)

	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Len(t, capture.events, 2)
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
	events := decisionLogEvents(t, map[string]string{"policy.rego": maskedLogPolicy, "mask.rego": publishedMask(t)})

	for _, event := range events {
		assert.NotContains(t, event["encoded"], "argument-marker")
		assert.ElementsMatch(t, []any{
			"/input/mcp/arguments", "/input/parsed_body/params/arguments", "/input/attributes/request/http/body",
		}, event["erased"])
	}
	assert.NotContains(t, events[0], "result")
	assert.Contains(t, events[0], "error")
	cache, _ := events[1]["nd_builtin_cache"].(map[string]any)
	require.Contains(t, cache, assessment.PolicyFunctionDeclaration().Name)
	encoded, err := json.Marshal(cache)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"status":"complete"`)
}

func TestDecisionLog_HasTheArgumentsWithoutTheMask(t *testing.T) {
	for _, event := range decisionLogEvents(t, map[string]string{"policy.rego": maskedLogPolicy}) {
		assert.Equal(t, 3, strings.Count(event["encoded"].(string), "argument-marker"))
	}
}
