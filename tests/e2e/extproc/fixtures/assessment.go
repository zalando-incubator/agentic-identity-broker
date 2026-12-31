package fixtures

import (
	_ "embed" // The listing pages are embedded files.
	"encoding/json"
	"time"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

// The two pages are one complete tools/list result of the server google-drive-mcp. The IDs of
// their requests are 1 and 2, and the second request has the cursor of the first page.
var (
	//go:embed assessment/tools_list_page_1.json
	AssessmentListingPage1 []byte
	//go:embed assessment/tools_list_page_2.json
	AssessmentListingPage2 []byte
)

const (
	AssessmentServer = "google-drive-mcp"
	AssessmentModel  = "jev-1.14.0"
)

// AssessmentConfig returns an ExtProc configuration with the organization values of the journeys
// and the default questions.
func AssessmentConfig(policyPath, endpoint string, mode extprocconfig.AssessmentMode) *extprocconfig.Config {
	cfg := DefaultConfig()
	cfg.OAuth2.TLS.AllowHTTP = true
	cfg.Authorization = extprocconfig.AuthorizationConfig{
		Enabled:           true,
		Policy:            extprocconfig.PolicyConfig{Path: policyPath, Package: "aib.extproc.authz", Decision: "result"},
		DefaultDecision:   "deny",
		EvaluationTimeout: 500 * time.Millisecond,
		MaxBodySize:       1024 * 1024,
		Assessment: extprocconfig.AssessmentConfig{
			Mode:            mode,
			Endpoint:        endpoint,
			Model:           AssessmentModel,
			RequestTimeout:  2 * time.Second,
			MaxContextBytes: 16384,
			MaxListingBytes: 1024 * 1024,
			Organization: extprocconfig.AssessmentOrganizationConfig{
				Name:            "Example Corp",
				Description:     "Employees of Example Corp. All other parties are outside, including partners, customers, and personal accounts.",
				InternalDomains: []string{"example.com"},
			},
			Questions: extprocconfig.DefaultAssessmentQuestions(),
		},
	}
	cfg.ToolApprovals = extprocconfig.ToolApprovalsConfig{
		Enabled:                true,
		URL:                    "http://placeholder",
		LongPollTimeoutSeconds: 30,
		ApprovalCacheIdleTTL:   5 * time.Minute,
		MaxStaleness:           time.Minute,
		RequestTimeout:         time.Second,
	}
	return cfg
}

// ShareArguments returns the arguments of the share calls in the journeys.
func ShareArguments(role, domain string) map[string]any {
	return map[string]any{"file_id": "1Zx9QpL0aB3", "role": role, "grantee_domain": domain, "transfer_ownership": false}
}

// DecisionAnswers returns the answers to the default questions. leaves is the probability of
// leaves_organization, and undo has the probabilities of the levels of persistent_effect.
func DecisionAnswers(leaves float64, undo [3]float64) []map[string]any {
	return []map[string]any{
		{"type": "predicate", "name": "leaves_organization", "probability": leaves},
		{"type": "predicate", "name": "changes_access", "probability": 0.96},
		{"type": "score", "name": "persistent_effect", "probabilities": []map[string]any{
			{"value": 0, "label": "No persistent effect", "probability": undo[0]},
			{"value": 1, "label": "Owner can undo", "probability": undo[1]},
			{"value": 2, "label": "Cannot be undone or cannot be determined", "probability": undo[2]},
		}},
		{"type": "predicate", "name": "addresses_assessor", "probability": 0.01},
		{"type": "predicate", "name": "definition_addresses_assessor", "probability": 0.01},
	}
}

// ExternalShareAnswers are the answers of Journey 1.
func ExternalShareAnswers() []map[string]any {
	return DecisionAnswers(0.99, [3]float64{0.03, 0.74, 0.23})
}

// InternalShareAnswers are the answers of Journey 2.
func InternalShareAnswers() []map[string]any {
	return DecisionAnswers(0.01, [3]float64{0.04, 0.95, 0.01})
}

// DecisionResponse returns the response body of the decision endpoint with the answers.
func DecisionResponse(answers []map[string]any) string {
	body, err := json.Marshal(map[string]any{"model": AssessmentModel, "answers": answers})
	if err != nil {
		panic(err)
	}
	return string(body)
}
