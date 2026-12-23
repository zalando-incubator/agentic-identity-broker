package assessment

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const shareFileTool = `{
  "name": "drive.share_file",
  "description": "Share a file with a user, group, or domain. The grantee gets access at once and receives a notification email.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "file_id": {"type": "string", "description": "ID of the file to share."},
      "role": {"type": "string", "enum": ["reader", "commenter", "editor"], "description": "Access level to grant."},
      "grantee_domain": {"type": "string", "description": "Email domain of the grantee."},
      "transfer_ownership": {"type": "boolean", "description": "Make the grantee the owner. The previous owner cannot revert this."}
    },
    "required": ["file_id", "role"]
  },
  "annotations": {"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true, "openWorldHint": true}
}`

const journeyContext = `{"organization":{"name":"Example Corp","description":"Employees of Example Corp. All other parties are outside, including partners, customers, and personal accounts.","internal_domains":["example.com"]},"server":{"name":"google-drive-mcp"},"tool":{"name":"drive.share_file","description":"Share a file with a user, group, or domain. The grantee gets access at once and receives a notification email.","inputSchema":{"properties":{"file_id":{"description":"ID of the file to share.","type":"string"},"grantee_domain":{"description":"Email domain of the grantee.","type":"string"},"role":{"description":"Access level to grant.","enum":["reader","commenter","editor"],"type":"string"},"transfer_ownership":{"description":"Make the grantee the owner. The previous owner cannot revert this.","type":"boolean"}},"required":["file_id","role"],"type":"object"},"annotations":{"destructiveHint":false,"idempotentHint":true,"openWorldHint":true,"readOnlyHint":false}},"call":{"name":"drive.share_file","arguments":{"file_id":"1Zx9QpL0aB3","grantee_domain":"thirdparty.example.net","role":"editor","transfer_ownership":false}}}`

const journeyResponse = `{"model":"jev-1.14.0","answers":[
  {"type":"predicate","name":"leaves_organization","probability":0.99},
  {"type":"predicate","name":"changes_access","probability":0.96},
  {"type":"score","name":"persistent_effect","score":1.2,"confidence":0.6,"probabilities":[
    {"value":0,"label":"No persistent effect","probability":0.03},
    {"value":1,"label":"Owner can undo","probability":0.74},
    {"value":2,"label":"Cannot be undone or cannot be determined","probability":0.23}]},
  {"type":"predicate","name":"addresses_assessor","probability":0.01},
  {"type":"predicate","name":"definition_addresses_assessor","probability":0.01}]}`

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func testConfig(endpoint string) *config.Config {
	return &config.Config{
		OAuth2: config.OAuth2Config{TLS: config.TLSConfig{AllowHTTP: true}},
		Authorization: config.AuthorizationConfig{
			Enabled:           true,
			EvaluationTimeout: 100 * time.Millisecond,
			MaxBodySize:       1 << 20,
			Assessment: config.AssessmentConfig{
				Mode:            config.AssessmentModeGuidance,
				Endpoint:        endpoint,
				Model:           "jev-1.14.0",
				RequestTimeout:  2 * time.Second,
				MaxContextBytes: 16384,
				MaxListingBytes: 1 << 20,
				Organization: config.AssessmentOrganizationConfig{
					Name:            "Example Corp",
					Description:     "Employees of Example Corp. All other parties are outside, including partners, customers, and personal accounts.",
					InternalDomains: []string{"example.com"},
				},
				Questions: config.DefaultAssessmentQuestions(),
			},
		},
	}
}

func shareArguments() map[string]any {
	return map[string]any{"file_id": "1Zx9QpL0aB3", "role": "editor", "grantee_domain": "thirdparty.example.net", "transfer_ownership": false}
}

func listingBody(tools ...string) []byte {
	return []byte(`{"jsonrpc":"2.0","id":7,"result":{"tools":[` + strings.Join(tools, ",") + `]}}`)
}

func tool(name, description string) string {
	encoded, _ := json.Marshal(map[string]any{"name": name, "description": description, "inputSchema": map[string]any{"type": "object"}})
	return string(encoded)
}

func parseTools(t *testing.T, tools ...string) listing {
	t.Helper()
	parsed, err := parseListing("application/json", listingBody(tools...), json.Number("7"), false)
	require.NoError(t, err)
	return parsed
}

func testPartition(principal string) Partition {
	return NewPartition(PartitionSource{Principal: principal, AgentID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", ResourceURI: "https://gateway.example.com/drive", ExchangeID: "1"})
}
