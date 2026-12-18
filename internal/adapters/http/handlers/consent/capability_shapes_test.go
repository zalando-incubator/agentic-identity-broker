package consent

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// grantResponseKeys are the members of the end-user GrantResponse (api/enduser/openapi.yaml).
var grantResponseKeys = []string{"agent_id", "capability_selections", "created_at", "granted_permission_sets", "id", "principal", "reconsent_required", "updated_at", "valid_until"}

func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func withAgentRoute(req *http.Request, agentID id.AgentID, principalValue string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("agent-id", agentID.String())
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	return req.WithContext(principal.WithPrincipal(req.Context(), id.NewPrincipal(principalValue)))
}

// API-003, US2.3: the grant request keeps its included-service map and the response renders
// the included services the consent service derives.
func TestCreateGrant_CapabilityModelKeepsRequestAndResponseShape(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	firstSet, secondSet := id.NewPermissionSetID(), id.NewPermissionSetID()
	if secondSet.String() < firstSet.String() {
		firstSet, secondSet = secondSet, firstSet
	}
	serviceA, serviceB, serviceC := id.NewServiceID(), id.NewServiceID(), id.NewServiceID()
	validUntil := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	stored := &storage.UserGrant{
		ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: "user@example.com", AgentID: agentID, ValidUntil: &validUntil,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
			{PermissionSetID: firstSet, GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}},
			{PermissionSetID: secondSet, GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID(), id.NewCapabilityID()}},
		},
		CreatedAt: validUntil.Add(-2 * time.Hour), UpdatedAt: validUntil.Add(-time.Hour),
	}
	var captured *consent.GrantRequest
	service := &mockConsentService{
		grantConsentFunc: func(_ context.Context, req *consent.GrantRequest) (*storage.UserGrant, error) {
			captured = req
			return stored, nil
		},
		grantConsentView: &consent.GrantView{IncludedServices: map[id.PermissionSetID][]id.ServiceID{firstSet: {serviceA}, secondSet: {serviceB, serviceC}}},
	}
	handler := NewGrantsHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	body := `{"valid_until":"` + validUntil.Format(time.RFC3339) + `","granted_permission_sets":{"` +
		secondSet.String() + `":["` + serviceC.String() + `","` + serviceB.String() + `"],"` +
		firstSet.String() + `":["` + serviceA.String() + `"]}}`
	req := withAgentRoute(httptest.NewRequest(http.MethodPost, "/api/consent/agent/"+agentID.String()+"/grants", strings.NewReader(body)), agentID, "user@example.com")
	rr := httptest.NewRecorder()

	handler.CreateGrant(rr, req)

	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	require.NotNil(t, captured)
	assert.Equal(t, []consent.SetGrantRequest{
		{PermissionSetID: firstSet, IncludedServiceIDs: []id.ServiceID{serviceA}},
		{PermissionSetID: secondSet, IncludedServiceIDs: []id.ServiceID{serviceC, serviceB}},
	}, captured.GrantedPermissionSets, "sets are sorted and each set's included services pass through as submitted")

	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &envelope))
	data := envelope["data"]
	assert.Equal(t, grantResponseKeys, sortedKeys(data))
	assert.Equal(t, map[string]any{
		firstSet.String():  []any{serviceA.String()},
		secondSet.String(): []any{serviceB.String(), serviceC.String()},
	}, data["granted_permission_sets"])
}

func TestGetGrant_CapabilityModelKeepsResponseShape(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	setID := id.NewPermissionSetID()
	serviceA, serviceB := id.NewServiceID(), id.NewServiceID()
	grant := &storage.UserGrant{
		ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: "user@example.com", AgentID: agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}}},
		CreatedAt:             time.Now(), UpdatedAt: time.Now(),
	}
	service := &mockConsentService{
		getUserGrantsFunc: func(context.Context, id.Principal, id.AgentID) ([]*storage.UserGrant, error) {
			return []*storage.UserGrant{grant}, nil
		},
		grantViewFunc: func(context.Context, *storage.UserGrant) (consent.GrantView, error) {
			return consent.GrantView{IncludedServices: map[id.PermissionSetID][]id.ServiceID{setID: {serviceA, serviceB}}}, nil
		},
	}
	handler := NewGrantsHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	rr := httptest.NewRecorder()

	handler.GetGrant(rr, withAgentRoute(httptest.NewRequest(http.MethodGet, "/api/consent/agent/"+agentID.String()+"/grants", nil), agentID, "user@example.com"))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &envelope))
	data := envelope["data"]
	assert.Equal(t, []string{"agent_id", "capability_selections", "created_at", "granted_permission_sets", "id", "principal", "reconsent_required", "updated_at"}, sortedKeys(data),
		"an indefinite grant omits valid_until as before")
	assert.Equal(t, map[string]any{setID.String(): []any{serviceA.String(), serviceB.String()}}, data["granted_permission_sets"])
}

func TestGetGrant_GrantViewFailureIsInternalError(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	grant := &storage.UserGrant{ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: "user@example.com", AgentID: agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}}}}
	newService := func() *mockConsentService {
		return &mockConsentService{
			grantConsentFunc: func(context.Context, *consent.GrantRequest) (*storage.UserGrant, error) { return grant, nil },
			getUserGrantsFunc: func(context.Context, id.Principal, id.AgentID) ([]*storage.UserGrant, error) {
				return []*storage.UserGrant{grant}, nil
			},
			grantViewFunc: func(context.Context, *storage.UserGrant) (consent.GrantView, error) {
				return consent.GrantView{}, assert.AnError
			},
		}
	}
	rr := httptest.NewRecorder()
	NewGrantsHandler(newService(), slog.New(slog.DiscardHandler), newTestSessionTokenValidator()).
		GetGrant(rr, withAgentRoute(httptest.NewRequest(http.MethodGet, "/api/consent/agent/"+agentID.String()+"/grants", nil), agentID, "user@example.com"))
	assert.Equal(t, http.StatusInternalServerError, rr.Code)
	assert.Contains(t, rr.Body.String(), "internal server error")
	assert.NotContains(t, rr.Body.String(), assert.AnError.Error())
}

// CreateGrant renders the included services that GrantConsent validated and returns. It does
// no lookup after the write, so a lookup failure cannot turn a stored grant into a 500.
func TestCreateGrant_RendersIncludedServicesFromGrantConsent(t *testing.T) {
	t.Parallel()
	agentID, setID, serviceID := id.NewAgentID(), id.NewPermissionSetID(), id.NewServiceID()
	grant := &storage.UserGrant{ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: "user@example.com", AgentID: agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}}}}
	service := &mockConsentService{
		grantConsentFunc: func(context.Context, *consent.GrantRequest) (*storage.UserGrant, error) { return grant, nil },
		grantConsentView: &consent.GrantView{IncludedServices: map[id.PermissionSetID][]id.ServiceID{setID: {serviceID}}},
		grantViewFunc: func(context.Context, *storage.UserGrant) (consent.GrantView, error) {
			t.Error("CreateGrant must not build the grant view again after the write")
			return consent.GrantView{}, assert.AnError
		},
	}
	rr := httptest.NewRecorder()
	body := `{"granted_permission_sets":{"` + setID.String() + `":["` + serviceID.String() + `"]}}`
	NewGrantsHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator()).
		CreateGrant(rr, withAgentRoute(httptest.NewRequest(http.MethodPost, "/api/consent/agent/"+agentID.String()+"/grants", strings.NewReader(body)), agentID, "user@example.com"))

	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &envelope))
	assert.Equal(t, map[string]any{setID.String(): []any{serviceID.String()}}, envelope["data"]["granted_permission_sets"])
}

// FR-013, API-003: the agent detail renders each set's derived service view with today's
// members, and the eligibility fallback reads the same view.
func TestGetAgentDetail_CapabilityModelKeepsServiceScopesShape(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	setID := id.NewPermissionSetID()
	serviceA, serviceB := id.NewServiceID(), id.NewServiceID()
	service := &mockAgentDetailService{
		getAgentConsentDetailFunc: func(context.Context, id.AgentID, id.Principal) (*consent.AgentConsentDetail, error) {
			return &consent.AgentConsentDetail{
				Agent: &storage.Agent{ID: agentID, DisplayName: "Agent", ConsentGranularity: storage.ConsentGranularityServices},
				ServiceRequirements: []consent.ServiceRequirementStatus{
					{ServiceID: serviceA, DisplayName: "A", RequirementType: storage.RequirementTypeOptional},
					{ServiceID: serviceB, DisplayName: "B", RequirementType: storage.RequirementTypeOptional},
				},
				ResolvedPermissionSets: []consent.ResolvedPermissionSetEntry{{
					PermissionSet:      &storage.PermissionSet{ID: setID, Name: "Engineering", Description: "Engineering access"},
					RequirementType:    storage.RequirementTypeOptional,
					RequiredServiceIDs: []id.ServiceID{serviceA},
					Services: []capability.ServiceRequirement{
						{ServiceID: serviceA, Scopes: []string{"repo"}, RequirementType: storage.RequirementTypeMandatory},
						{ServiceID: serviceB, Scopes: []string{"ci"}, RequirementType: storage.RequirementTypeOptional},
					},
				}},
			}, nil
		},
	}
	handler := NewAgentDetailHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	rr := httptest.NewRecorder()

	handler.GetAgentDetail(rr, withAgentRoute(httptest.NewRequest(http.MethodGet, "/api/consent/agents/"+agentID.String(), nil), agentID, "user@example.com"))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var envelope struct {
		Data struct {
			PermissionSets      []map[string]any `json:"permission_sets"`
			ServiceRequirements []map[string]any `json:"service_requirements"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &envelope))
	require.Len(t, envelope.Data.PermissionSets, 1)
	entry := envelope.Data.PermissionSets[0]
	assert.Equal(t, []string{"capabilities", "permission_set", "read_only_preset", "required_service_ids", "requirement_type"}, sortedKeys(entry))
	assert.Equal(t, []any{}, entry["read_only_preset"], "an empty preset is an empty array, never null")
	assert.Equal(t, []any{serviceA.String()}, entry["required_service_ids"])
	assert.Equal(t, "optional", entry["requirement_type"])
	set, ok := entry["permission_set"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"description", "id", "name", "service_scopes"}, sortedKeys(set))
	assert.Equal(t, []any{
		map[string]any{"service_id": serviceA.String(), "requirement_type": "mandatory"},
		map[string]any{"service_id": serviceB.String(), "requirement_type": "optional"},
	}, set["service_scopes"], "service scopes carry only the service and its derived requirement")
	assert.Equal(t, []map[string]any{
		{"service_id": serviceA.String(), "requirement_type": "optional"},
		{"service_id": serviceB.String(), "requirement_type": "optional"},
	}, envelope.Data.ServiceRequirements, "without agent requirements, eligibility lists the services the domain derives from the sets")
}
