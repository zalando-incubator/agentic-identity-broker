package tokenexchange

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

func projectionInput() CallerPolicyInput {
	return CallerPolicyInput{
		Type: "token_exchange", Operation: "exchange", SubjectCategory: id.SubjectCategoryHuman,
		HTTP:          policyenvelope.RequestAttributes{Method: "POST", Path: "/oauth2/token", Protocol: "HTTP/1.1", RawQuery: "operation=forged", ContentType: "application/x-www-form-urlencoded", Headers: map[string][]string{"Authorization": {"secret"}, "Operation": {"forged"}}, Form: map[string][]string{"operation": {"forged"}, "subject_token": {"secret"}}},
		ClientClaims:  map[string]any{"exp": int64(123), "aud": []string{"one", "two"}, "nested": map[string]any{"groups": []any{"staff"}}},
		SubjectClaims: map[string]any{"sub": "alice", "custom": float64(2)},
		Request:       CELRequestContext{Resource: "https://API.example.com:443/repos/", GrantType: TokenExchangeGrantType, Principal: "alice", AgentID: "agent"},
		Service:       &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), ObjectMetadata: model.RestoreObjectMetadata(map[string]string{"owner": "service"}, map[string]string{"private": "service-annotation"})},
	}
}

func TestPolicyInputProjection(t *testing.T) {
	publicURL, err := url.Parse("https://broker.example.com")
	require.NoError(t, err)
	for _, operation := range []string{"exchange", "evaluation"} {
		t.Run(operation, func(t *testing.T) {
			in := projectionInput()
			in.Operation = operation
			out, err := buildPolicyInput(in, publicURL)
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.ElementsMatch(t, []string{"type", "operation", "context", "version", "attributes", "parsed_path", "parsed_query", "parsed_body", "truncated_body"}, mapKeys(out))
			assert.Equal(t, operation, out["operation"])
			ctx := out["context"].(map[string]any)
			assert.ElementsMatch(t, []string{"client_assertion", "subject_token", "subject_category", "request", "service"}, mapKeys(ctx))
			assert.Equal(t, in.ClientClaims, ctx["client_assertion"])
			assert.Equal(t, in.SubjectClaims, ctx["subject_token"])
			assert.Equal(t, "human", ctx["subject_category"])
			assert.Equal(t, in.Request.ToMap(), ctx["request"])
			svc := ctx["service"].(map[string]any)
			assert.Equal(t, map[string]any{"id": in.Service.ID.String(), "resource_uri": Normalize(in.Request.Resource), "labels": map[string]any{"owner": "service"}}, svc)
			assert.NotEqual(t, in.Request.Resource, svc["resource_uri"])
			http := out["attributes"].(map[string]any)["request"].(map[string]any)["http"].(map[string]any)
			assert.Equal(t, "broker.example.com", http["host"])
			assert.NotContains(t, http["headers"], "authorization")
			assert.NotContains(t, out["parsed_body"], "subject_token")
			// Mutating every nested source must not mutate an already built decision.
			in.ClientClaims["aud"].([]string)[0] = "changed"
			in.ClientClaims["nested"].(map[string]any)["groups"].([]any)[0] = "changed"
			in.SubjectClaims["sub"] = "changed"
			in.HTTP.Form["operation"][0] = "changed"
			assert.Equal(t, []string{"one", "two"}, ctx["client_assertion"].(map[string]any)["aud"])
			assert.Equal(t, "staff", ctx["client_assertion"].(map[string]any)["nested"].(map[string]any)["groups"].([]any)[0])
			assert.Equal(t, "alice", ctx["subject_token"].(map[string]any)["sub"])
			assert.Equal(t, []any{"forged"}, out["parsed_body"].(map[string]any)["operation"])
			fresh, err := buildPolicyInput(in, publicURL)
			require.NoError(t, err)
			fresh["context"].(map[string]any)["service"].(map[string]any)["labels"].(map[string]any)["owner"] = "changed"
			assert.Equal(t, "service", svc["labels"].(map[string]any)["owner"])
		})
	}
}

func TestPolicyInputDelegationAndOptionalMembers(t *testing.T) {
	in := projectionInput()
	in.Agent = &storage.Agent{ID: id.NewAgentID(), ExternalID: ptr.To(id.ExternalID("governed")), ObjectMetadata: model.RestoreObjectMetadata(nil, map[string]string{"private": "agent-annotation"})}
	in.GrantContext = &GrantContext{SubjectCategory: id.SubjectCategoryHuman, Subject: &GrantSubject{ID: "alice"}, Resource: GrantResource{ServiceID: in.Service.ID.String(), ResourceURI: Normalize(in.Request.Resource), Scopes: []string{}}, Grant: GrantDetails{ID: id.NewGrantID().String(), UpdatedAt: "2026-12-11T00:00:00Z"}, PermissionSets: []GrantPermissionSet{}, GrantedCapabilities: []GrantEntityRef{}}
	out, err := buildPolicyInput(in, nil)
	require.NoError(t, err)
	require.NotNil(t, out)
	ctx := out["context"].(map[string]any)
	assert.Equal(t, map[string]any{"id": in.Agent.ID.String(), "external_id": "governed", "labels": map[string]any{}}, ctx["agent"])
	assert.Equal(t, "alice", ctx["principal"])
	assert.Equal(t, map[string]any{"service_id": in.Service.ID.String(), "resource_uri": Normalize(in.Request.Resource), "scopes": []any{}}, ctx["resource"])
	assert.NotContains(t, ctx["grant"], "valid_until")
	assert.NotContains(t, ctx["grant"], "canonical_id")
	assert.Equal(t, []any{}, ctx["permission_sets"])
	assert.Equal(t, []any{}, ctx["granted_capabilities"])
	in.GrantContext = nil
	out, err = buildPolicyInput(in, nil)
	require.NoError(t, err)
	for _, key := range []string{"principal", "resource", "grant", "permission_sets", "granted_capabilities"} {
		assert.NotContains(t, out["context"], key)
	}
	in.Agent = nil
	in.Service.ObjectMetadata = model.ObjectMetadata{}
	out, err = buildPolicyInput(in, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{}, out["context"].(map[string]any)["service"].(map[string]any)["labels"])
}

func TestPolicyInputAgentSubjectDelegation(t *testing.T) {
	in := projectionInput()
	in.SubjectCategory = id.SubjectCategoryAgent
	in.Agent = &storage.Agent{ID: id.NewAgentID()}
	version := int64(3)
	in.GrantContext = &GrantContext{SubjectCategory: id.SubjectCategoryAgent, Agent: GrantEntityRef{ID: in.Agent.ID.String()}, Resource: GrantResource{ServiceID: in.Service.ID.String(), ResourceURI: Normalize(in.Request.Resource), Scopes: []string{"read"}}, Grant: GrantDetails{ID: id.NewGrantID().String(), Version: &version, UpdatedAt: "2026-12-11T00:00:00Z"}, PermissionSets: []GrantPermissionSet{}, GrantedCapabilities: []GrantEntityRef{}}
	out, err := buildPolicyInput(in, nil)
	require.NoError(t, err)
	require.NotNil(t, out)
	ctx := out["context"].(map[string]any)
	assert.Equal(t, "agent", ctx["subject_category"])
	assert.NotContains(t, ctx, "principal", "an agent subject has no human principal")
	assert.Equal(t, map[string]any{"id": in.GrantContext.Grant.ID, "version": int64(3), "updated_at": "2026-12-11T00:00:00Z"}, ctx["grant"])
	assert.Equal(t, []any{"read"}, ctx["resource"].(map[string]any)["scopes"])

	in.GrantContext = nil
	out, err = buildPolicyInput(in, nil)
	require.NoError(t, err)
	assert.Equal(t, "agent", out["context"].(map[string]any)["subject_category"], "a held agent-subject failure still states the category")
}

func TestPolicyInputRejectsInconsistentSubjectCategory(t *testing.T) {
	version := int64(1)
	for name, mutate := range map[string]func(*CallerPolicyInput){
		"unset category":   func(in *CallerPolicyInput) { in.SubjectCategory = "" },
		"unknown category": func(in *CallerPolicyInput) { in.SubjectCategory = "robot" },
		"human input with agent delegation": func(in *CallerPolicyInput) {
			in.GrantContext.SubjectCategory, in.GrantContext.Subject, in.GrantContext.Grant.Version = id.SubjectCategoryAgent, nil, &version
		},
		"agent input with human delegation":  func(in *CallerPolicyInput) { in.SubjectCategory = id.SubjectCategoryAgent },
		"human delegation without principal": func(in *CallerPolicyInput) { in.GrantContext.Subject = nil },
		"agent delegation with principal": func(in *CallerPolicyInput) {
			in.SubjectCategory, in.GrantContext.SubjectCategory, in.GrantContext.Grant.Version = id.SubjectCategoryAgent, id.SubjectCategoryAgent, &version
		},
		"agent delegation without version": func(in *CallerPolicyInput) {
			in.SubjectCategory, in.GrantContext.SubjectCategory, in.GrantContext.Subject = id.SubjectCategoryAgent, id.SubjectCategoryAgent, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := projectionInput()
			in.Agent = &storage.Agent{ID: id.NewAgentID()}
			in.GrantContext = &GrantContext{SubjectCategory: id.SubjectCategoryHuman, Subject: &GrantSubject{ID: "alice"}, Resource: GrantResource{ServiceID: in.Service.ID.String(), ResourceURI: Normalize(in.Request.Resource), Scopes: []string{}}, Grant: GrantDetails{ID: id.NewGrantID().String(), UpdatedAt: "2026-12-11T00:00:00Z"}, PermissionSets: []GrantPermissionSet{}, GrantedCapabilities: []GrantEntityRef{}}
			mutate(&in)
			out, err := buildPolicyInput(in, nil)
			require.Error(t, err)
			assert.Nil(t, out)
		})
	}
}

func TestPolicyInputClosedGrantProjection(t *testing.T) {
	f := newEvaluationFixture(t)
	marker := model.RestoreObjectMetadata(map[string]string{"cap-label": "capability-marker"}, map[string]string{"private": "capability-annotation"})
	group := storage.CapabilityGroup{ObjectMetadata: model.RestoreObjectMetadata(map[string]string{"group-label": "group-marker"}, map[string]string{"private": "group-annotation"})}
	defs, err := f.capabilities.GetByIDs(t.Context(), []id.CapabilityID{testCapabilities.ID(f.readerPSID, f.service.ID), testCapabilities.ID(f.writerPSID, f.service.ID), testCapabilities.ID(f.writerPSID, f.otherSvcID)})
	require.NoError(t, err)
	for i := range defs {
		defs[i].ObjectMetadata = marker
	}
	group.Capabilities = defs
	f.capabilities = staticCapabilities(group.Capabilities)
	resolved, err := f.newService(t).resolver.Resolve(t.Context(), GrantResolutionRequest{SubjectToken: f.token(t, nil), ClientAssertion: f.token(t, nil), Resource: evaluationResource, GrantType: TokenExchangeGrantType})
	require.NoError(t, err)
	// Duplicate capability references must remain a sorted set in both projections.
	resolved.Grant.GrantedPermissionSets = append(resolved.Grant.GrantedPermissionSets, resolved.Grant.GrantedPermissionSets[0])
	projected, err := projectGrantContext(t.Context(), resolved, f.canonical)
	require.NoError(t, err)
	in := projectionInput()
	in.Service = f.service
	in.Agent = f.agent
	in.Request.Resource = evaluationResource
	in.GrantContext = projected
	out, err := buildPolicyInput(in, nil)
	require.NoError(t, err)
	require.NotNil(t, out)
	ctx := out["context"].(map[string]any)
	caps := ctx["granted_capabilities"].([]any)
	require.Len(t, caps, 3)
	previous := ""
	for _, v := range caps {
		ref := v.(map[string]any)
		assert.Len(t, ref, 2)
		assert.Greater(t, ref["canonical_id"].(string), previous)
		previous = ref["canonical_id"].(string)
	}
	bytes, err := json.Marshal(out)
	require.NoError(t, err)
	permit, err := json.Marshal(projected)
	require.NoError(t, err)
	for _, forbidden := range []string{"capability-marker", "capability-annotation", "group-marker", "group-annotation", "annotations", "metadata"} {
		assert.NotContains(t, string(bytes), forbidden)
		assert.NotContains(t, string(permit), forbidden)
	}
	projected.Resource.Scopes[0] = "changed"
	assert.Equal(t, []any{"read:repo"}, ctx["resource"].(map[string]any)["scopes"])
	projected.PermissionSets[0].Services[0].Scopes = append(projected.PermissionSets[0].Services[0].Scopes, "changed")
	afterMutation, err := json.Marshal(out)
	require.NoError(t, err)
	assert.NotContains(t, string(afterMutation), "changed")
}

func TestPolicyInputRejectsInvalidDomainFacts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*CallerPolicyInput)
	}{
		{"missing operation", func(in *CallerPolicyInput) { in.Operation = "" }},
		{"untrusted operation", func(in *CallerPolicyInput) { in.Operation = "forged" }},
		{"missing service", func(in *CallerPolicyInput) { in.Service = nil }},
		{"malformed query", func(in *CallerPolicyInput) { in.HTTP.RawQuery = "%invalid" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := projectionInput()
			tc.mutate(&in)
			_, err := buildPolicyInput(in, nil)
			require.Error(t, err)
		})
	}
	for _, kind := range []struct{ typ, operation string }{
		{"tool_approval", "create"}, {"tool_approval", "sync"},
		{"tool_approval", ""}, {"tool_approval", "consume"}, {"tool_approval", "exchange"},
		{"approval", "create"}, {"impersonation", "create"},
	} {
		t.Run(kind.typ+"/"+kind.operation, func(t *testing.T) {
			in := projectionInput()
			in.Type, in.Operation = kind.typ, kind.operation
			out, err := buildPolicyInput(in, nil)
			if kind.typ != "tool_approval" || (kind.operation != "create" && kind.operation != "sync") {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "tool_approval", out["type"])
			assert.Equal(t, kind.operation, out["operation"])
			ctx := out["context"].(map[string]any)
			assert.ElementsMatch(t, []string{"client_assertion", "subject_token", "request"}, mapKeys(ctx))
		})
	}
}

func mapKeys[M ~map[string]any](m M) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}
