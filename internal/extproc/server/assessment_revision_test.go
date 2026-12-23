package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	extprocv3 "github.com/envoyproxy/go-control-plane/envoy/service/ext_proc/v3"
	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/bundle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

func policyBundle(t *testing.T, revision, policy string) []byte {
	t.Helper()
	module, err := ast.ParseModuleWithOpts("policy.rego", policy, ast.ParserOptions{RegoVersion: ast.RegoV1})
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, bundle.Write(&archive, bundle.Bundle{
		Manifest: bundle.Manifest{Revision: revision},
		Modules:  []bundle.ModuleFile{{URL: "policy.rego", Path: "policy.rego", Raw: []byte(policy), Parsed: module}},
		Data:     map[string]any{},
	}))
	return archive.Bytes()
}

const revisionPolicyHeader = `package aib.extproc.authz

default result := {"action": "deny"}

result := {"action": "allow"} if input.mcp.method == "tools/list"

`

const firstRevision = revisionPolicyHeader + `marker := "first"

result := {"action": "approval_required", "approval_context": {"description": sprintf("%s %s", [marker, aib.assessment().status]), "risk_level": "low"}} if input.mcp.tool_name == "share"
`

// TestAssessment_ThePolicyChangesDuringTheModelRequest covers a policy change between the
// evaluation that stops and the evaluation with the assessment.
func TestAssessment_ThePolicyChangesDuringTheModelRequest(t *testing.T) {
	tests := map[string]struct {
		mode        extprocconfig.AssessmentMode
		second      string
		forward     bool
		description string
	}{
		"other content": {
			mode: modeGuidance,
			second: revisionPolicyHeader + `result := {"action": "approval_required", "approval_context": {"description": sprintf("second %v", [aib.assessment().answers.leaves_organization.probability]), "risk_level": "critical"}} if input.mcp.tool_name == "share"

result := {"action": "allow"} if input.mcp.tool_name == "probe"
`,
			description: "second 0.01",
		},
		"allow without the function": {
			mode: modeGuidance,
			second: revisionPolicyHeader + `result := {"action": "allow"} if input.mcp.tool_name in {"share", "probe"}
`,
			forward: true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var current atomic.Pointer[[]byte]
			current.Store(new(policyBundle(t, "first", firstRevision)))
			bundles := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(*current.Load()) }))
			t.Cleanup(bundles.Close)
			path := filepath.Join(t.TempDir(), "opa.yaml")
			require.NoError(t, os.WriteFile(path, []byte(`services:
  policy:
    url: `+bundles.URL+`
bundles:
  authz:
    service: policy
    resource: bundle.tar.gz
    polling:
      min_delay_seconds: 1
      max_delay_seconds: 1
`), 0o600))
			h := newAssessmentHarness(t, tt.mode, func(c *extprocconfig.Config) {
				c.Authorization.Policy = extprocconfig.PolicyConfig{ConfigFile: path, Package: "aib.extproc.authz", Decision: "result"}
				c.Authorization.Assessment.RequestTimeout = 30 * time.Second
			})
			action := func(input map[string]any) string {
				decision, err := h.server.authorizer.Evaluate(t.Context(), authorization.OPAInput{"mcp": input})
				if err != nil {
					return err.Error()
				}
				return decision.Action
			}
			require.Eventually(t, func() bool { return action(map[string]any{"method": "tools/list"}) == authorization.ActionAllow }, 10*time.Second, 10*time.Millisecond)
			h.list("drive", toolsListing("Listed"))

			release := make(chan struct{})
			h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
				<-release
				_, _ = io.WriteString(w, insideAnswers)
			})
			result := make(chan callResult, 1)
			go func() {
				stream := &processStream{ctx: t.Context(), messages: []*extprocv3.ProcessingRequest{h.headersMessage("drive"), requestBodyMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"share","arguments":{}}}`)}}
				if err := h.server.Process(stream); err != nil || len(stream.responses) != 2 {
					result <- callResult{body: "the stream failed"}
					return
				}
				result <- resultOf(stream.responses[1])
			}()
			requested := assert.Eventually(t, func() bool { return len(h.modelRequests()) == 1 }, 10*time.Second, 5*time.Millisecond)
			current.Store(new(policyBundle(t, "second", tt.second)))
			activated := assert.Eventually(t, func() bool { return action(map[string]any{"tool_name": "probe"}) == authorization.ActionAllow }, 20*time.Second, 20*time.Millisecond)
			close(release)
			got := <-result
			require.True(t, requested && activated)

			assert.Equal(t, tt.forward, got.forwarded)
			assert.Equal(t, !tt.forward, got.waits())
			if tt.forward {
				assert.Empty(t, h.broker.creates)
				return
			}
			require.Len(t, h.broker.creates, 1)
			assert.Equal(t, tt.description, h.broker.creates[0].Metadata.Description)
			assert.Equal(t, "critical", h.broker.creates[0].RiskLevel)
		})
	}
}
