package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validAssessmentConfig(t *testing.T) *config.Config {
	t.Helper()
	policyPath := filepath.Join(t.TempDir(), "policy.rego")
	require.NoError(t, os.WriteFile(policyPath, []byte("package aib.extproc.authz\nresult := {\"action\": \"deny\"}\n"), 0o600))
	cfg := validConfig()
	cfg.Authorization = config.AuthorizationConfig{
		Enabled:           true,
		Policy:            config.PolicyConfig{Path: policyPath, Package: "aib.extproc.authz", Decision: "result"},
		DefaultDecision:   "deny",
		EvaluationTimeout: 100 * time.Millisecond,
		MaxBodySize:       1 << 20,
		Assessment: config.AssessmentConfig{
			Mode:            config.AssessmentModeGuidance,
			Endpoint:        "https://agentgateway.internal.example.com/v1/decisions",
			Model:           "jev-1.14.0",
			RequestTimeout:  500 * time.Millisecond,
			MaxContextBytes: 16384,
			MaxListingBytes: 1048576,
			Organization: config.AssessmentOrganizationConfig{
				Name:            "Example Corp",
				Description:     "Employees of Example Corp.",
				InternalDomains: []string{"example.com"},
			},
			Questions: config.DefaultAssessmentQuestions(),
		},
	}
	cfg.ToolApprovals = config.ToolApprovalsConfig{Enabled: true, URL: "https://broker.example.com", LongPollTimeoutSeconds: 30, ApprovalCacheIdleTTL: time.Minute, RequestTimeout: time.Second, MaxStaleness: time.Minute}
	return cfg
}

func writeCredential(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestValidateAssessment_AcceptsValidValues(t *testing.T) {
	tests := map[string]func(*testing.T, *config.Config){
		"guidance": func(*testing.T, *config.Config) {},
		"shadow":   func(_ *testing.T, c *config.Config) { c.Authorization.Assessment.Mode = config.AssessmentModeShadow },
		"auto_approve": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment.Mode = config.AssessmentModeAutoApprove
		},
		"minimum sizes": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment.MaxContextBytes, c.Authorization.Assessment.MaxListingBytes = 1024, 1024
		},
		"maximum sizes": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment.MaxContextBytes, c.Authorization.Assessment.MaxListingBytes = 262144, 8388608
			c.Authorization.Assessment.RequestTimeout = 2 * time.Second
		},
		"maximum organization texts": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment.Organization.Name = strings.Repeat("ü", 200)
			c.Authorization.Assessment.Organization.Description = strings.Repeat("ü", 1000)
		},
		"development HTTP endpoint": func(_ *testing.T, c *config.Config) {
			c.OAuth2.TLS.AllowHTTP = true
			c.Authorization.Assessment.Endpoint = "http://agentgateway:4000/v1/decisions"
		},
		"endpoint with an escaped number sign": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment.Endpoint = "https://gateway.example.com/v1/decisions%23test"
		},
		"IPv6 endpoint": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment.Endpoint = "https://[::1]:8443/v1/decisions"
		},
		"credential with a trailing newline": func(t *testing.T, c *config.Config) {
			c.Authorization.Assessment.CredentialFile = writeCredential(t, "synthetic-token\n")
		},
		"credential of 4 KiB": func(t *testing.T, c *config.Config) {
			c.Authorization.Assessment.CredentialFile = writeCredential(t, strings.Repeat("a", 4096))
		},
		"disabled without other values": func(_ *testing.T, c *config.Config) {
			c.Authorization.Assessment = config.AssessmentConfig{Mode: config.AssessmentModeDisabled}
			c.Authorization.Enabled, c.Authorization.Policy.Path, c.ToolApprovals.Enabled = false, "", false
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := validAssessmentConfig(t)
			mutate(t, cfg)
			require.NoError(t, config.Validate(cfg))
		})
	}
}

func TestValidateAssessment_RejectsInvalidValues(t *testing.T) {
	const prefix = "authorization.assessment."
	set := func(mutate func(*config.AssessmentConfig)) func(*testing.T, *config.Config) {
		return func(_ *testing.T, c *config.Config) { mutate(&c.Authorization.Assessment) }
	}
	credential := func(content string) func(*testing.T, *config.Config) {
		return func(t *testing.T, c *config.Config) {
			c.Authorization.Assessment.CredentialFile = writeCredential(t, content)
		}
	}
	domains := func(entries ...string) func(*testing.T, *config.Config) {
		return set(func(a *config.AssessmentConfig) { a.Organization.InternalDomains = entries })
	}
	tests := []struct {
		name     string
		mutate   func(*testing.T, *config.Config)
		contains string
	}{
		{"unknown mode", set(func(a *config.AssessmentConfig) { a.Mode = "recommend" }), prefix + "mode must be one of"},
		{"authorization disabled", func(_ *testing.T, c *config.Config) { c.Authorization.Enabled = false }, "requires authorization.enabled"},
		{"tool approvals disabled", func(_ *testing.T, c *config.Config) { c.ToolApprovals.Enabled = false }, "requires tool_approvals.enabled"},
		{"missing endpoint", set(func(a *config.AssessmentConfig) { a.Endpoint = "" }), prefix + "endpoint must not be empty"},
		{"relative endpoint", set(func(a *config.AssessmentConfig) { a.Endpoint = "/v1/decisions" }), prefix + "endpoint must be an absolute"},
		{"endpoint with port and no host", set(func(a *config.AssessmentConfig) { a.Endpoint = "https://:8443/v1/decisions" }), prefix + "endpoint must be an absolute"},
		{"endpoint with empty IPv6 host", set(func(a *config.AssessmentConfig) { a.Endpoint = "https://[]/v1/decisions" }), prefix + "endpoint must be an absolute"},
		{"endpoint with user information", set(func(a *config.AssessmentConfig) { a.Endpoint = "https://user:synthetic@gateway.example.com/" }), prefix + "endpoint must be an absolute"},
		{"endpoint with a fragment", set(func(a *config.AssessmentConfig) { a.Endpoint = "https://gateway.example.com/v1/decisions#test" }), prefix + "endpoint must be an absolute"},
		{"endpoint with an empty fragment", set(func(a *config.AssessmentConfig) { a.Endpoint = "https://gateway.example.com/v1/decisions#" }), prefix + "endpoint must be an absolute"},
		{"plaintext endpoint", set(func(a *config.AssessmentConfig) { a.Endpoint = "http://gateway.example.com/v1/decisions" }), prefix + "endpoint must use https"},
		{"missing model", set(func(a *config.AssessmentConfig) { a.Model = " " }), prefix + "model must not be empty"},
		{"credential path traversal", set(func(a *config.AssessmentConfig) { a.CredentialFile = "/etc/../token" }), prefix + "credential_file must not contain path traversal"},
		{"absent credential file", set(func(a *config.AssessmentConfig) { a.CredentialFile = "/nonexistent/assessment/token" }), prefix + "credential_file"},
		{"credential directory", func(t *testing.T, c *config.Config) { c.Authorization.Assessment.CredentialFile = t.TempDir() }, prefix + "credential_file"},
		{"large credential", credential(strings.Repeat("a", 4097)), "at most 4096 bytes"},
		{"empty credential", credential(""), "credential file must not be empty"},
		{"whitespace credential", credential(" \t\r\n"), "credential file must not be empty"},
		{"credential with LF", credential("first\nsecond"), "credential file must contain one line"},
		{"credential with CR", credential("first\rsecond"), "credential file must contain one line"},
		{"zero request timeout", set(func(a *config.AssessmentConfig) { a.RequestTimeout = 0 }), prefix + "request_timeout"},
		{"long request timeout", set(func(a *config.AssessmentConfig) { a.RequestTimeout = 2*time.Second + 1 }), prefix + "request_timeout"},
		{"small context", set(func(a *config.AssessmentConfig) { a.MaxContextBytes = 1023 }), prefix + "max_context_bytes"},
		{"large context", set(func(a *config.AssessmentConfig) { a.MaxContextBytes = 262145 }), prefix + "max_context_bytes"},
		{"small listing", set(func(a *config.AssessmentConfig) { a.MaxListingBytes = 1023 }), prefix + "max_listing_bytes"},
		{"large listing", set(func(a *config.AssessmentConfig) { a.MaxListingBytes = 8388609 }), prefix + "max_listing_bytes"},
		{"missing organization name", set(func(a *config.AssessmentConfig) { a.Organization.Name = "" }), prefix + "organization.name must not be empty"},
		{"long organization name", set(func(a *config.AssessmentConfig) { a.Organization.Name = strings.Repeat("a", 201) }), prefix + "organization.name must have at most 200"},
		{"missing organization description", set(func(a *config.AssessmentConfig) { a.Organization.Description = "" }), prefix + "organization.description must not be empty"},
		{"long organization description", set(func(a *config.AssessmentConfig) { a.Organization.Description = strings.Repeat("a", 1001) }), prefix + "organization.description must have at most 1000"},
		{"no internal domain", domains(), prefix + "organization.internal_domains must have 1 to 50"},
		{"51 internal domains", domains(strings.Split(strings.Repeat("example.com,", 50)+"example.com", ",")...), prefix + "organization.internal_domains must have 1 to 50"},
		{"uppercase domain", domains("Example.com"), "lowercase DNS names"},
		{"wildcard domain", domains("*.example.com"), "lowercase DNS names"},
		{"domain with a space", domains(" example.com"), "lowercase DNS names"},
		{"domain with a trailing dot", domains("example.com."), "lowercase DNS names"},
		{"IP address", domains("192.0.2.1"), "lowercase DNS names"},
		{"empty domain", domains(""), "lowercase DNS names"},
		{"long domain", domains(strings.Repeat("a.", 126) + "ab"), "lowercase DNS names"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validAssessmentConfig(t)
			tt.mutate(t, cfg)
			assert.ErrorContains(t, config.Validate(cfg), tt.contains)
		})
	}
}
