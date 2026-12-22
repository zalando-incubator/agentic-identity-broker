package consent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func postGrant(t *testing.T, service ConsentService, agentID id.AgentID, body string) *httptest.ResponseRecorder {
	t.Helper()
	handler := NewGrantsHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	rr := httptest.NewRecorder()
	handler.CreateGrant(rr, withAgentRoute(httptest.NewRequest(http.MethodPost, "/api/consent/agent/"+agentID.String()+"/grants", strings.NewReader(body)), agentID, "user@example.com"))
	return rr
}

// contracts/enduser-api.md § 2: both request forms decode into the domain selection.
func TestCreateGrant_DecodesCapabilitySelections(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	firstSet, secondSet := id.NewPermissionSetID(), id.NewPermissionSetID()
	if secondSet.String() < firstSet.String() {
		firstSet, secondSet = secondSet, firstSet
	}
	view, edit := id.NewCapabilityID(), id.NewCapabilityID()
	var captured *consent.GrantRequest
	service := &mockConsentService{grantConsentFunc: func(_ context.Context, req *consent.GrantRequest) (*storage.UserGrant, error) {
		captured = req
		return &storage.UserGrant{ID: id.NewGrantID(), AgentID: agentID, Principal: "user@example.com"}, nil
	}}
	thirdSet := id.NewPermissionSetID()
	body := fmt.Sprintf(`{"granted_permission_sets":{%q:{"intent":"full"},%q:{"granted_capability_ids":[%q,%q]},%q:{"intent":"read_only"}}}`, firstSet, secondSet, edit, view, thirdSet)

	rr := postGrant(t, service, agentID, body)

	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	assert.ElementsMatch(t, []consent.SetGrantRequest{
		{PermissionSetID: firstSet, Intent: storage.GrantIntentFull},
		{PermissionSetID: secondSet, CapabilityIDs: []id.CapabilityID{edit, view}},
		{PermissionSetID: thirdSet, Intent: storage.GrantIntentReadOnly},
	}, captured.GrantedPermissionSets)
}

// contracts/enduser-api.md § 2: malformed selections are 400 invalid request before the domain.
func TestCreateGrant_RejectsMalformedCapabilitySelections(t *testing.T) {
	t.Parallel()
	setID, otherSet := id.NewPermissionSetID(), id.NewPermissionSetID()
	capabilityID, serviceID := id.NewCapabilityID(), id.NewServiceID()
	for name, selections := range map[string]string{
		"mixed forms":                     fmt.Sprintf(`%q:{"intent":"full"},%q:[%q]`, setID, otherSet, serviceID),
		"both intent and capability IDs":  fmt.Sprintf(`%q:{"intent":"full","granted_capability_ids":[%q]}`, setID, capabilityID),
		"neither member":                  fmt.Sprintf(`%q:{}`, setID),
		"an unknown member":               fmt.Sprintf(`%q:{"intent":"full","read_only":true}`, setID),
		"the retired full member":         fmt.Sprintf(`%q:{"full":true}`, setID),
		"an unknown intent":               fmt.Sprintf(`%q:{"intent":"write_only"}`, setID),
		"a null intent":                   fmt.Sprintf(`%q:{"intent":null}`, setID),
		"null selection":                  fmt.Sprintf(`%q:null`, setID),
		"null capability IDs":             fmt.Sprintf(`%q:{"granted_capability_ids":null}`, setID),
		"intent with null capability IDs": fmt.Sprintf(`%q:{"intent":"full","granted_capability_ids":null}`, setID),
		"null intent with capability IDs": fmt.Sprintf(`%q:{"intent":null,"granted_capability_ids":[%q]}`, setID, capabilityID),
		"a capability ID that is no UUID": fmt.Sprintf(`%q:{"granted_capability_ids":["not-a-uuid"]}`, setID),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			called := false
			service := &mockConsentService{grantConsentFunc: func(context.Context, *consent.GrantRequest) (*storage.UserGrant, error) {
				called = true
				return nil, nil
			}}
			rr := postGrant(t, service, id.NewAgentID(), `{"granted_permission_sets":{`+selections+`}}`)
			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
			var body map[string]string
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
			assert.Equal(t, "invalid request", body["error"])
			assert.False(t, called, "a malformed selection never reaches the consent service")
		})
	}
}

// contracts/enduser-api.md § 2: a selection the domain rejects is 400 invalid capability
// selection, naming the set and the capability.
func TestCreateGrant_MapsInvalidCapabilitySelection(t *testing.T) {
	t.Parallel()
	setID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001")
	unoffered := id.MustParseCapabilityID("9a7e0000-0000-4000-8000-000000000001")
	service := &mockConsentService{grantConsentFunc: func(context.Context, *consent.GrantRequest) (*storage.UserGrant, error) {
		return nil, fmt.Errorf("%w: permission set %s: %w", consent.ErrInvalidCapabilitySelection, setID,
			&capability.SelectionError{CapabilityID: unoffered, Err: capability.ErrCapabilityNotOffered})
	}}

	rr := postGrant(t, service, id.NewAgentID(), fmt.Sprintf(`{"granted_permission_sets":{%q:{"granted_capability_ids":[%q]}}}`, setID, unoffered))

	require.Equal(t, http.StatusBadRequest, rr.Code)
	assert.JSONEq(t, `{"error":"invalid capability selection","message":"permission set 770e8400-e29b-41d4-a716-446655440001: capability 9a7e0000-0000-4000-8000-000000000001 is not offered"}`, rr.Body.String())
}

// Review of PR #650: a selection without a capability that is mandatory for the agent is 409,
// because the screen that sent it no longer matches the agent; the client reloads it.
func TestCreateGrant_MapsCapabilitySelectionConflict(t *testing.T) {
	t.Parallel()
	setID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001")
	missing := id.MustParseCapabilityID("9a7e0000-0000-4000-8000-000000000001")
	service := &mockConsentService{grantConsentFunc: func(context.Context, *consent.GrantRequest) (*storage.UserGrant, error) {
		return nil, fmt.Errorf("%w: permission set %s: %w", consent.ErrCapabilitySelectionConflict, setID,
			&capability.SelectionError{CapabilityID: missing, Err: capability.ErrMandatoryCapabilityNotSelected})
	}}

	rr := postGrant(t, service, id.NewAgentID(), fmt.Sprintf(`{"granted_permission_sets":{%q:{"granted_capability_ids":[%q]}}}`, setID, id.NewCapabilityID()))

	require.Equal(t, http.StatusConflict, rr.Code)
	assert.JSONEq(t, `{"error":"capability selection conflict","message":"permission set 770e8400-e29b-41d4-a716-446655440001: mandatory capability 9a7e0000-0000-4000-8000-000000000001 is not selected"}`, rr.Body.String())
}

// Review of PR #650: Read-only intent for a set with a mandatory write capability is 409, so
// the client resends the capabilities explicitly and the stored grant stays unchanged.
func TestCreateGrant_MapsReadOnlyIntentConflict(t *testing.T) {
	t.Parallel()
	setID := id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001")
	write := id.MustParseCapabilityID("9a7e0000-0000-4000-8000-000000000001")
	service := &mockConsentService{grantConsentFunc: func(context.Context, *consent.GrantRequest) (*storage.UserGrant, error) {
		return nil, fmt.Errorf("%w: permission set %s: mandatory write capabilities %v", consent.ErrReadOnlyIntentConflict, setID, []id.CapabilityID{write})
	}}

	rr := postGrant(t, service, id.NewAgentID(), fmt.Sprintf(`{"granted_permission_sets":{%q:{"intent":"read_only"}}}`, setID))

	require.Equal(t, http.StatusConflict, rr.Code)
	assert.JSONEq(t, `{"error":"read-only intent conflict","message":"permission set 770e8400-e29b-41d4-a716-446655440001: mandatory write capabilities [9a7e0000-0000-4000-8000-000000000001]"}`, rr.Body.String())
}

// contracts/enduser-api.md § 3: capability_selections renders the resolved view per set.
func TestGrantResponse_RendersCapabilitySelections(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	fullSet, customSet := id.NewPermissionSetID(), id.NewPermissionSetID()
	view, edit := id.NewCapabilityID(), id.NewCapabilityID()
	grant := &storage.UserGrant{ID: id.NewGrantID(), Principal: "user@example.com", AgentID: agentID, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: fullSet, Intent: storage.GrantIntentFull}, {PermissionSetID: customSet, GrantedCapabilityIDs: []id.CapabilityID{view}}}}
	service := &mockConsentService{
		getUserGrantsFunc: func(context.Context, id.Principal, id.AgentID) ([]*storage.UserGrant, error) {
			return []*storage.UserGrant{grant}, nil
		},
		grantViewFunc: func(context.Context, *storage.UserGrant) (consent.GrantView, error) {
			return consent.GrantView{
				IncludedServices: map[id.PermissionSetID][]id.ServiceID{},
				CapabilitySelections: map[id.PermissionSetID]consent.CapabilitySelectionView{
					fullSet:   {Intent: storage.GrantIntentFull, ResolvedCapabilityIDs: []id.CapabilityID{view, edit}},
					customSet: {ResolvedCapabilityIDs: []id.CapabilityID{view}},
				},
			}, nil
		},
	}
	handler := NewGrantsHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	rr := httptest.NewRecorder()

	handler.GetGrant(rr, withAgentRoute(httptest.NewRequest(http.MethodGet, "/api/consent/agent/"+agentID.String()+"/grants", nil), agentID, "user@example.com"))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var envelope map[string]map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &envelope))
	assert.Equal(t, map[string]any{
		fullSet.String():   map[string]any{"intent": "full", "resolved_capability_ids": []any{view.String(), edit.String()}},
		customSet.String(): map[string]any{"resolved_capability_ids": []any{view.String()}},
	}, envelope["data"]["capability_selections"])
}

// contracts/enduser-api.md § 1: the agent detail carries the Consent Granularity and the offered
// capabilities with the CapabilityOffer key set.
func TestGetAgentDetail_RendersCapabilityOffers(t *testing.T) {
	t.Parallel()
	agentID := id.NewAgentID()
	setID := id.NewPermissionSetID()
	groupID, capabilityID, serviceID := id.NewCapabilityGroupID(), id.NewCapabilityID(), id.NewServiceID()
	service := &mockAgentDetailService{getAgentConsentDetailFunc: func(context.Context, id.AgentID, id.Principal) (*consent.AgentConsentDetail, error) {
		return &consent.AgentConsentDetail{
			Agent:               &storage.Agent{ID: agentID, DisplayName: "Workspace Assistant", ConsentGranularity: storage.ConsentGranularityCapabilities},
			ServiceRequirements: []consent.ServiceRequirementStatus{},
			ResolvedPermissionSets: []consent.ResolvedPermissionSetEntry{{
				PermissionSet:   &storage.PermissionSet{ID: setID, Name: "Google Workspace"},
				RequirementType: storage.RequirementTypeMandatory,
				Capabilities: []consent.CapabilityOffer{{ID: capabilityID, Name: "View events", Description: "See your calendars and events",
					ReadOnly: true, RequirementType: storage.RequirementTypeMandatory, GroupID: groupID, GroupName: "Calendar", ServiceIDs: []id.ServiceID{serviceID}}},
			}},
		}, nil
	}}
	handler := NewAgentDetailHandler(service, slog.New(slog.DiscardHandler), newTestSessionTokenValidator())
	rr := httptest.NewRecorder()

	handler.GetAgentDetail(rr, withAgentRoute(httptest.NewRequest(http.MethodGet, "/api/consent/agents/"+agentID.String(), nil), agentID, "user@example.com"))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var envelope struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &envelope))
	assert.JSONEq(t, `"capabilities"`, string(envelope.Data["consent_granularity"]))
	var sets []struct {
		Capabilities []map[string]any `json:"capabilities"`
	}
	require.NoError(t, json.Unmarshal(envelope.Data["permission_sets"], &sets))
	require.Len(t, sets, 1)
	require.Len(t, sets[0].Capabilities, 1)
	offer := sets[0].Capabilities[0]
	assert.Equal(t, []string{"description", "group", "id", "name", "read_only", "requirement_type", "service_ids"}, sortedKeys(offer))
	assert.Equal(t, map[string]any{
		"id": capabilityID.String(), "name": "View events", "description": "See your calendars and events", "read_only": true,
		"requirement_type": "mandatory", "group": map[string]any{"id": groupID.String(), "name": "Calendar"},
		"service_ids": []any{serviceID.String()},
	}, offer)
}
