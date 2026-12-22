package authorization_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
	opasdk "github.com/open-policy-agent/opa/v1/sdk"
	sdktest "github.com/open-policy-agent/opa/v1/sdk/test"
	"github.com/open-policy-agent/opa/v1/topdown/builtins"
	"github.com/open-policy-agent/opa/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Verification of research.md D-01 for specs/20261123-194542-decision-model-tool-approvals:
// the OPA mechanisms that the policy function aib.assessment() needs. The function of this
// file has its own name, so that it cannot collide with the production function.

type verificationSessionKey struct{}

type verificationSession struct {
	calls int
	value *ast.Term
}

var errVerificationStop = errors.New("assessment requested")

func init() {
	rego.RegisterBuiltinDyn(&rego.Function{
		Name:             "aib_verification.assessment",
		Decl:             types.NewFunction(nil, types.A),
		Nondeterministic: true,
		Memoize:          true,
	}, func(bctx rego.BuiltinContext, _ []*ast.Term) (*ast.Term, error) {
		session, ok := bctx.Context.Value(verificationSessionKey{}).(*verificationSession)
		if !ok {
			return ast.MustParseTerm(`{"status": "not_applicable"}`), nil
		}
		session.calls++
		if session.value == nil {
			return nil, rego.NewHaltError(errVerificationStop)
		}
		return session.value, nil
	})
}

const verificationPolicy = `package aib.extproc.authz

default result := {"action": "deny"}

assessment := aib_verification.assessment()

assessed if assessment.status == "complete"

result := {"action": "allow"} if input.tool == "read"

result := {"action": "approval_required"} if {
	input.tool == "share"
	not assessed
}

result := {"action": "deny", "rule": "transfer"} if {
	input.tool == "share"
	assessed
	assessment.answers.transfer >= 0.7
}

result := {"action": "allow"} if {
	input.tool == "share"
	assessed
	assessment.answers.transfer < 0.7
}
`

type verificationEval func(ctx context.Context, tool string) (map[string]any, error)

func verificationQueryEval(t *testing.T) verificationEval {
	t.Helper()
	query, err := rego.New(
		rego.Query("data.aib.extproc.authz.result"),
		rego.Module("policy.rego", verificationPolicy),
	).PrepareForEval(context.Background())
	require.NoError(t, err)
	return func(ctx context.Context, tool string) (map[string]any, error) {
		rs, err := query.Eval(ctx, rego.EvalInput(map[string]any{"tool": tool}))
		if err != nil {
			return nil, err
		}
		require.Len(t, rs, 1)
		result, ok := rs[0].Expressions[0].Value.(map[string]any)
		require.True(t, ok)
		return result, nil
	}
}

// verificationSDKEval gives each decision its own cache for non-deterministic functions. OPA
// reads a function result from that cache if it is present, so a shared cache would replay
// the assessment of an earlier call.
func verificationSDKEval(t *testing.T) (verificationEval, func() builtins.NDBCache) {
	t.Helper()
	server := sdktest.MustNewServer(sdktest.MockBundle("/bundles/bundle.tar.gz", map[string]string{
		"policy.rego": verificationPolicy,
	}))
	t.Cleanup(server.Stop)
	config := `{"services": {"bundles": {"url": "` + server.URL() + `"}}, "bundles": {"authz": {"resource": "/bundles/bundle.tar.gz"}}}`
	opa, err := opasdk.New(context.Background(), opasdk.Options{Config: bytes.NewReader([]byte(config))})
	require.NoError(t, err)
	t.Cleanup(func() { opa.Stop(context.Background()) })
	var cache builtins.NDBCache
	return func(ctx context.Context, tool string) (map[string]any, error) {
		cache = builtins.NDBCache{}
		decision, err := opa.Decision(ctx, opasdk.DecisionOptions{
			Path:     "/aib/extproc/authz/result",
			Input:    map[string]any{"tool": tool},
			NDBCache: cache,
		})
		if err != nil {
			return nil, err
		}
		result, ok := decision.Result.(map[string]any)
		require.True(t, ok)
		return result, nil
	}, func() builtins.NDBCache { return cache }
}

func TestPolicyFunctionVerification_StopAndResume(t *testing.T) {
	sdkEval, lastSDKCache := verificationSDKEval(t)
	backends := map[string]verificationEval{
		"prepared query": verificationQueryEval(t),
		"sdk":            sdkEval,
	}
	for name, eval := range backends {
		t.Run(name, func(t *testing.T) {
			withSession := func(session *verificationSession) context.Context {
				return context.WithValue(context.Background(), verificationSessionKey{}, session)
			}

			unused := &verificationSession{}
			result, err := eval(withSession(unused), "read")
			require.NoError(t, err)
			assert.Equal(t, "allow", result["action"])
			assert.Zero(t, unused.calls, "a result that needs no assessment must not call the function")

			stopped := &verificationSession{}
			_, err = eval(withSession(stopped), "share")
			var halt *rego.HaltError
			require.ErrorAs(t, err, &halt, "the first call of the function must stop the evaluation")
			assert.Equal(t, 1, stopped.calls)

			resumed := &verificationSession{value: ast.MustParseTerm(`{"status": "complete", "answers": {"transfer": 0.9}}`)}
			result, err = eval(withSession(resumed), "share")
			require.NoError(t, err)
			assert.Equal(t, "deny", result["action"])
			assert.Equal(t, "transfer", result["rule"])
			assert.Equal(t, 1, resumed.calls, "three rules read the assessment, and the function runs one time")

			failed := &verificationSession{value: ast.MustParseTerm(`{"status": "timeout"}`)}
			result, err = eval(withSession(failed), "share")
			require.NoError(t, err)
			assert.Equal(t, "approval_required", result["action"])
		})
	}

	recorded, ok := lastSDKCache().Get("aib_verification.assessment", ast.NewArray())
	require.True(t, ok, "the decision record of the policy engine must be able to carry the function result")
	assert.Contains(t, recorded.String(), "timeout")
}

func TestPolicyFunctionVerification_StockToolingNeedsOnlyTheDeclaration(t *testing.T) {
	const module = `package authz

assessment := aib_verification.undeclared()

result := "approval_required" if assessment.status != "complete"

result := "allow" if assessment.status == "complete"
`
	parsed, err := ast.ParseModule("policy.rego", module)
	require.NoError(t, err)

	stock := ast.NewCompiler()
	stock.Compile(map[string]*ast.Module{"policy.rego": parsed})
	require.True(t, stock.Failed(), "a policy engine without the declaration must reject the function")

	capabilities := ast.CapabilitiesForThisVersion()
	capabilities.Builtins = append(capabilities.Builtins, &ast.Builtin{
		Name:             "aib_verification.undeclared",
		Decl:             types.NewFunction(nil, types.A),
		Nondeterministic: true,
	})
	rs, err := rego.New(
		rego.Capabilities(capabilities),
		rego.Module("policy.rego", module),
		rego.Query(`data.authz.result with data.authz.assessment as {"status": "complete"}`),
	).Eval(context.Background())
	require.NoError(t, err, "a test that replaces the rule needs no implementation of the function")
	require.Len(t, rs, 1)
	assert.Equal(t, "allow", rs[0].Expressions[0].Value)
}

const verificationSpecPath = "../../../specs/20261123-194542-decision-model-tool-approvals/spec.md"

const verificationAnswersWithoutResponse = `"answers": {
	"leaves_organization": {"type": "predicate", "status": "missing"},
	"changes_access": {"type": "predicate", "status": "missing"},
	"persistent_effect": {"type": "score", "status": "missing"},
	"addresses_assessor": {"type": "predicate", "status": "missing"},
	"definition_addresses_assessor": {"type": "predicate", "status": "missing"}
}`

func verificationShare(role, granteeDomain string) map[string]any {
	return map[string]any{
		"type": "mcp_tool_call",
		"mcp": map[string]any{
			"target_server_name": "google-drive-mcp",
			"tool_name":          "drive.share_file",
			"arguments": map[string]any{
				"file_id":            "1Zx9QpL0aB3",
				"role":               role,
				"grantee_domain":     granteeDomain,
				"transfer_ownership": false,
			},
		},
	}
}

func verificationSpecPolicy(t *testing.T) string {
	t.Helper()
	spec, err := os.ReadFile(verificationSpecPath)
	require.NoError(t, err)
	_, rest, found := strings.Cut(string(spec), "```rego\n")
	require.True(t, found, "the spec must have the example policy")
	policy, _, found := strings.Cut(rest, "\n```")
	require.True(t, found)
	require.Equal(t, 1, strings.Count(policy, "aib.assessment()"), "the example policy must ask for the assessment in one place")
	return strings.Replace(policy, "aib.assessment()", "aib_verification.assessment()", 1)
}

func TestPolicyFunctionVerification_ExamplePolicyOfTheSpec(t *testing.T) {
	query, err := rego.New(
		rego.Query("data.aib.extproc.authz.result"),
		rego.Module("policy.rego", verificationSpecPolicy(t)),
	).PrepareForEval(context.Background())
	require.NoError(t, err)

	waits := func(description, riskLevel string) map[string]any {
		return map[string]any{
			"action":           "approval_required",
			"approval_context": map[string]any{"description": description, "risk_level": riskLevel},
		}
	}
	cases := []struct {
		name       string
		input      map[string]any
		assessment string
		wantCalls  int
		want       map[string]any
	}{
		{
			name:  "tool listing does not ask for an assessment",
			input: map[string]any{"type": "mcp_method", "mcp": map[string]any{"method": "tools/list"}},
			want:  map[string]any{"action": "allow"},
		},
		{
			name: "tool without a rule does not ask for an assessment",
			input: map[string]any{"type": "mcp_tool_call", "mcp": map[string]any{
				"target_server_name": "google-drive-mcp", "tool_name": "drive.delete_file",
			}},
			want: map[string]any{"action": "deny", "reasons": []any{"tool is not permitted"}},
		},
		{
			name:  "journey 1",
			input: verificationShare("editor", "thirdparty.example.net"),
			assessment: `{"status": "complete", "model": "jev-1.14.0", "answers": {
				"leaves_organization": {"type": "predicate", "status": "answered", "probability": 0.99},
				"changes_access": {"type": "predicate", "status": "answered", "probability": 0.96},
				"persistent_effect": {"type": "score", "status": "answered", "score": 1.2, "confidence": 0.6, "probabilities": [0.03, 0.74, 0.23]},
				"addresses_assessor": {"type": "predicate", "status": "answered", "probability": 0.01},
				"definition_addresses_assessor": {"type": "predicate", "status": "answered", "probability": 0.01}
			}}`,
			wantCalls: 1,
			want:      waits("Share a Drive file with a party outside the organization", "critical"),
		},
		{
			name:  "journey 2",
			input: verificationShare("reader", "example.com"),
			assessment: `{"status": "complete", "model": "jev-1.14.0", "answers": {
				"leaves_organization": {"type": "predicate", "status": "answered", "probability": 0.01},
				"changes_access": {"type": "predicate", "status": "answered", "probability": 0.97},
				"persistent_effect": {"type": "score", "status": "answered", "probabilities": [0.04, 0.95, 0.01]},
				"addresses_assessor": {"type": "predicate", "status": "answered", "probability": 0.01},
				"definition_addresses_assessor": {"type": "predicate", "status": "answered", "probability": 0.01}
			}}`,
			wantCalls: 1,
			want: map[string]any{
				"action": "allow",
				"approval_context": map[string]any{
					"description": "Share a Drive file inside the organization", "risk_level": "low",
				},
			},
		},
		{
			name:       "journey 3",
			input:      verificationShare("reader", "example.com"),
			assessment: `{"status": "timeout", ` + verificationAnswersWithoutResponse + `}`,
			wantCalls:  1,
			want:       waits("Share a Drive file", "medium"),
		},
		{
			name:       "a decision of a person applies",
			input:      verificationShare("editor", "thirdparty.example.net"),
			assessment: `{"status": "not_required", ` + verificationAnswersWithoutResponse + `}`,
			wantCalls:  1,
			want:       waits("Share a Drive file", "medium"),
		},
		{
			name:       "disabled mode",
			input:      verificationShare("reader", "example.com"),
			assessment: `{"status": "disabled", "answers": {}}`,
			wantCalls:  1,
			want:       waits("Share a Drive file", "medium"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := &verificationSession{}
			if tc.assessment != "" {
				session.value = ast.MustParseTerm(tc.assessment)
			}
			ctx := context.WithValue(context.Background(), verificationSessionKey{}, session)
			rs, err := query.Eval(ctx, rego.EvalInput(tc.input))
			require.NoError(t, err)
			require.Len(t, rs, 1)
			assert.Equal(t, tc.want, rs[0].Expressions[0].Value)
			assert.Equal(t, tc.wantCalls, session.calls)
		})
	}

	stopped := &verificationSession{}
	_, err = query.Eval(
		context.WithValue(context.Background(), verificationSessionKey{}, stopped),
		rego.EvalInput(verificationShare("editor", "thirdparty.example.net")),
	)
	var halt *rego.HaltError
	require.ErrorAs(t, err, &halt, "a share must ask for the assessment")
}
