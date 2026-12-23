package grantcontext

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const agentPermitContextJSON = `{
	"subject_category": "agent",
	"agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "triage-bot"},
	"resource": {"service_id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "platform",
		"resource_uri": "https://mcp.platform.example.com/issues", "scopes": ["read"]},
	"grant": {"id": "aa0e8400-e29b-41d4-a716-446655440030", "version": 1, "updated_at": "2026-12-18T09:00:00Z"},
	"permission_sets": [{"id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-reader",
		"services": [{"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "platform", "scopes": ["read"]}]}],
	"granted_capabilities": [{"id": "660e8400-e29b-41d4-a716-446655440001", "canonical_id": "platform-read"}]
}`

func evaluateBody(t *testing.T, body string) (Result, error) {
	t.Helper()
	broker := &brokerStub{status: 200, cacheControl: []string{"private, max-age=60"}, body: body}
	return newTestClient(t, broker.server(t), time.Minute).Evaluate(context.Background(), testSubject, testResource)
}

func TestClient_AgentPermitHasNoPrincipalAndCarriesTheGrantVersion(t *testing.T) {
	t.Parallel()
	result, err := evaluateBody(t, `{"decision":true,"context":`+agentPermitContextJSON+`}`)
	require.NoError(t, err)
	assert.Equal(t, SubjectCategoryAgent, result.Context.SubjectCategory)
	assert.Empty(t, result.Context.Principal, "an agent permit never yields a principal")
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440000", result.Context.Agent.ID)
	assert.Equal(t, int64(1), result.Context.Grant.Version)
	assert.Equal(t, "aa0e8400-e29b-41d4-a716-446655440030", result.Context.Grant.ID)
}

func TestClient_HumanPermitCategoryIsOptionalAndPassedThrough(t *testing.T) {
	t.Parallel()
	result, err := evaluateBody(t, `{"decision":true,"context":`+permitContextJSON+`}`)
	require.NoError(t, err)
	assert.Empty(t, result.Context.SubjectCategory, "an older broker states no category, and none is derived")
	assert.Equal(t, "alice@example.com", result.Context.Principal)

	human := strings.Replace(permitContextJSON, `"subject": {"id": "alice@example.com"},`, `"subject_category": "human", "subject": {"id": "alice@example.com"},`, 1)
	result, err = evaluateBody(t, `{"decision":true,"context":`+human+`}`)
	require.NoError(t, err)
	assert.Equal(t, SubjectCategoryHuman, result.Context.SubjectCategory)
	assert.Zero(t, result.Context.Grant.Version)
}

func TestClient_AgentPermitShapeIsValidated(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"invalid category":               strings.Replace(agentPermitContextJSON, `"subject_category": "agent"`, `"subject_category": "machine"`, 1),
		"human permit without subject":   strings.Replace(agentPermitContextJSON, `"subject_category": "agent"`, `"subject_category": "human"`, 1),
		"older permit without subject":   strings.Replace(agentPermitContextJSON, `"subject_category": "agent",`, ``, 1),
		"agent permit without version":   strings.Replace(agentPermitContextJSON, `"version": 1, `, ``, 1),
		"agent permit with version 0":    strings.Replace(agentPermitContextJSON, `"version": 1`, `"version": 0`, 1),
		"agent permit with text version": strings.Replace(agentPermitContextJSON, `"version": 1`, `"version": "1"`, 1),
		"agent permit naming a subject":  strings.Replace(agentPermitContextJSON, `"subject_category": "agent",`, `"subject_category": "agent", "subject": {"id": "550e8400-e29b-41d4-a716-446655440000"},`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := evaluateBody(t, `{"decision":true,"context":`+body+`}`)
			var resolveErr *Error
			require.ErrorAs(t, err, &resolveErr)
			assert.Equal(t, CategoryInvalidResponse, resolveErr.Category)
		})
	}
}

func TestClient_AgentDenialWithoutConsentURL(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"grant_missing", "grant_expired", "grant_stale", "account_link_missing", "account_ceiling_exceeded", "account_kind_unsupported", "grant_scope_intersection_empty"} {
		t.Run(code, func(t *testing.T) {
			_, err := evaluateBody(t, `{"decision":false,"context":{"subject_category":"agent","reason_admin":{"code":"`+code+`"}}}`)
			var denied *DeniedError
			require.ErrorAs(t, err, &denied)
			assert.Equal(t, &DeniedError{Code: code, SubjectCategory: SubjectCategoryAgent}, denied)
		})
	}
	for name, body := range map[string]string{
		"human denial without consent URL": `{"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"grant_missing"}}}`,
		"older denial without consent URL": `{"decision":false,"context":{"reason_admin":{"code":"grant_missing"}}}`,
		"invalid category":                 `{"decision":false,"context":{"subject_category":"robot","reason_admin":{"code":"grant_missing"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := evaluateBody(t, body)
			var resolveErr *Error
			require.ErrorAs(t, err, &resolveErr)
			assert.Equal(t, CategoryInvalidResponse, resolveErr.Category)
		})
	}
	consent := "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"
	_, err := evaluateBody(t, `{"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"grant_stale"},"reason_user":{"consent_url":"`+consent+`"}}}`)
	var denied *DeniedError
	require.ErrorAs(t, err, &denied)
	assert.Equal(t, &DeniedError{Code: "grant_stale", ConsentURL: consent, SubjectCategory: SubjectCategoryHuman}, denied)
}
