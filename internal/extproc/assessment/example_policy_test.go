package assessment

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/rego"
	"github.com/open-policy-agent/opa/v1/tester"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const (
	examplePolicy       = "../../../examples/config/assessment-policy.rego"
	examplePolicyTests  = "../../../examples/config/assessment-policy_test.rego"
	exampleCapabilities = "../../../examples/config/assessment-capabilities.json"
)

const internalResponse = `{"model":"jev-1.14.0","answers":[
  {"type":"predicate","name":"leaves_organization","probability":0.01},
  {"type":"predicate","name":"changes_access","probability":0.97},
  {"type":"score","name":"persistent_effect","score":0.97,"confidence":0.93,"probabilities":[
    {"value":0,"label":"No persistent effect","probability":0.04},
    {"value":1,"label":"Owner can undo","probability":0.95},
    {"value":2,"label":"Cannot be undone or cannot be determined","probability":0.01}]},
  {"type":"predicate","name":"addresses_assessor","probability":0.01},
  {"type":"predicate","name":"definition_addresses_assessor","probability":0.01}]}`

const (
	constantDescription = "Share a Drive file"
	outsideDescription  = "Share a Drive file with a party outside the organization"
	insideDescription   = "Share a Drive file inside the organization"
)

func evaluateExample(t *testing.T, arguments map[string]any, assessment Assessment) (action, description, risk string) {
	t.Helper()
	query, err := rego.New(rego.Query("data.aib.extproc.authz.result"), rego.Load([]string{examplePolicy}, nil)).PrepareForEval(context.Background())
	require.NoError(t, err)
	evaluation := &Evaluation{mode: config.AssessmentModeAutoApprove, assessment: &assessment}
	results, err := query.Eval(WithEvaluation(context.Background(), evaluation), rego.EvalInput(map[string]any{
		"type": "mcp_tool_call",
		"mcp":  map[string]any{"method": "tools/call", "tool_name": "drive.share_file", "target_server_name": "google-drive-mcp", "arguments": arguments},
	}))
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.True(t, evaluation.Called())
	encoded, err := json.Marshal(results[0].Expressions[0].Value)
	require.NoError(t, err)
	var result struct {
		Action          string `json:"action"`
		ApprovalContext struct {
			Description string `json:"description"`
			RiskLevel   string `json:"risk_level"`
		} `json:"approval_context"`
	}
	require.NoError(t, json.Unmarshal(encoded, &result))
	return result.Action, result.ApprovalContext.Description, result.ApprovalContext.RiskLevel
}

func internalReaderShare(change map[string]any, remove ...string) map[string]any {
	arguments := map[string]any{"file_id": "1Zx9QpL0aB3", "role": "reader", "grantee_domain": "example.com", "transfer_ownership": false}
	maps.Copy(arguments, change)
	for _, name := range remove {
		delete(arguments, name)
	}
	return arguments
}

func TestExamplePolicy_Journeys(t *testing.T) {
	questions := config.DefaultAssessmentQuestions()
	outside, inside := parseAnswers([]byte(journeyResponse), questions), parseAnswers([]byte(internalResponse), questions)
	require.Equal(t, StatusComplete, outside.Status)
	require.Equal(t, StatusComplete, inside.Status)
	external := internalReaderShare(map[string]any{"role": "editor", "grantee_domain": "thirdparty.example.net"})
	tests := map[string]struct {
		arguments                 map[string]any
		assessment                Assessment
		action, description, risk string
	}{
		"journey 1":            {external, outside, "approval_required", outsideDescription, "critical"},
		"journey 1, disabled":  {external, Assessment{Status: statusDisabled}, "approval_required", constantDescription, "medium"},
		"journey 2":            {internalReaderShare(nil), inside, "allow", insideDescription, "low"},
		"journey 3":            {internalReaderShare(nil), Assessment{Status: StatusTimeout}, "approval_required", constantDescription, "medium"},
		"journey 3, decided":   {internalReaderShare(nil), Assessment{Status: statusNotRequired}, "approval_required", constantDescription, "medium"},
		"disabled and private": {internalReaderShare(nil), Assessment{Status: statusDisabled}, "approval_required", constantDescription, "medium"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			action, description, risk := evaluateExample(t, tt.arguments, tt.assessment)
			assert.Equal(t, tt.action, action)
			assert.Equal(t, tt.description, description)
			assert.Equal(t, tt.risk, risk)
		})
	}
}

// TestExamplePolicy_ChecksTheFactsOfTheArguments covers a complete assessment that is wrong.
func TestExamplePolicy_ChecksTheFactsOfTheArguments(t *testing.T) {
	inside := parseAnswers([]byte(internalResponse), config.DefaultAssessmentQuestions())
	tests := map[string]struct {
		arguments map[string]any
		proceeds  bool
	}{
		"subdomain":                {internalReaderShare(map[string]any{"grantee_domain": "eng.example.com"}), true},
		"uppercase":                {internalReaderShare(map[string]any{"grantee_domain": "Example.COM"}), true},
		"other domain":             {internalReaderShare(map[string]any{"grantee_domain": "thirdparty.example.net"}), false},
		"internal name as a label": {internalReaderShare(map[string]any{"grantee_domain": "example.com.attacker.test"}), false},
		"internal name as an end":  {internalReaderShare(map[string]any{"grantee_domain": "notexample.com"}), false},
		"absent domain":            {internalReaderShare(nil, "grantee_domain"), false},
		"domain is not a string":   {internalReaderShare(map[string]any{"grantee_domain": 5}), false},
		"absent transfer":          {internalReaderShare(nil, "transfer_ownership"), false},
		"transfer":                 {internalReaderShare(map[string]any{"transfer_ownership": true}), false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			action, description, risk := evaluateExample(t, tt.arguments, inside)
			if tt.proceeds {
				assert.Equal(t, []string{"allow", insideDescription, "low"}, []string{action, description, risk})
				return
			}
			assert.Equal(t, []string{"approval_required", constantDescription, "medium"}, []string{action, description, risk})
		})
	}
}

func loadCapabilities(t *testing.T) *ast.Capabilities {
	t.Helper()
	content, err := os.ReadFile(exampleCapabilities)
	require.NoError(t, err)
	capabilities, err := ast.LoadCapabilitiesJSON(bytes.NewReader(content))
	require.NoError(t, err)
	return capabilities
}

func TestCapabilitiesFile_DeclaresThePolicyFunction(t *testing.T) {
	split := func(content []byte) (functions []any, other map[string]any) {
		require.NoError(t, json.Unmarshal(content, &other))
		builtins, _ := other["builtins"].([]any)
		other["builtins"] = slices.DeleteFunc(builtins, func(item any) bool {
			builtin, _ := item.(map[string]any)
			if builtin["name"] == PolicyFunctionName {
				functions = append(functions, item)
				return true
			}
			return false
		})
		return functions, other
	}
	content, err := os.ReadFile(exampleCapabilities)
	require.NoError(t, err)
	functions, other := split(content)
	require.Len(t, functions, 1)
	got, err := json.Marshal(functions[0])
	require.NoError(t, err)
	want, err := json.Marshal(PolicyFunctionDeclaration())
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got))

	encoded, err := json.Marshal(ast.CapabilitiesForThisVersion())
	require.NoError(t, err)
	_, current := split(encoded)
	assert.True(t, reflect.DeepEqual(current, other), "%s does not match the OPA release in go.mod. Make it again from the output of `opa capabilities --current` of that release, and add the declaration of %s.", exampleCapabilities, PolicyFunctionName)
}

func TestExamplePolicy_UnitTestsPassWithTheCapabilitiesFile(t *testing.T) {
	modules := map[string]*ast.Module{}
	for _, path := range []string{examplePolicy, examplePolicyTests} {
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		module, err := ast.ParseModuleWithOpts(path, string(content), ast.ParserOptions{RegoVersion: ast.RegoV1})
		require.NoError(t, err)
		modules[path] = module
	}
	compiler := ast.NewCompiler().WithCapabilities(loadCapabilities(t))
	results, err := tester.NewRunner().SetCompiler(compiler).SetModules(modules).RunTests(context.Background(), nil)
	require.NoError(t, err)
	count := 0
	for result := range results {
		count++
		assert.True(t, result.Pass(), "%s: %v", result.Name, result.Error)
	}
	assert.Equal(t, 8, count)

	calls := 0
	ast.WalkTerms(modules[examplePolicy], func(term *ast.Term) bool {
		if call, ok := term.Value.(ast.Call); ok && call[0].String() == PolicyFunctionName {
			calls++
		}
		return false
	})
	assert.Equal(t, 1, calls)
	content, err := os.ReadFile(examplePolicyTests)
	require.NoError(t, err)
	assert.NotContains(t, string(content), "with "+PolicyFunctionName)
	assert.Equal(t, 1, strings.Count(string(content), PolicyFunctionName+"()"), "only the comment names the function")
}
