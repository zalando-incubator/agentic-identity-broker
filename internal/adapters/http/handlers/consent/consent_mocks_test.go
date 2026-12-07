package consent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/mock"
)

var _ ConsentService = (*mockConsentService)(nil)

// testCapabilities defines one capability per (permission set, service) pair, the shape the
// upgrade migrations produce. Pair IDs are random per test, so tests share it.
var testCapabilities = capabilitytest.New()

// grantEntry returns a stored grant entry holding the capabilities of setID on services.
func grantEntry(setID id.PermissionSetID, services ...id.ServiceID) storage.GrantedPermissionSetEntry {
	scopes := make([]capabilitytest.ServiceScope, len(services))
	for i, serviceID := range services {
		scopes[i] = capabilitytest.ServiceScope{ServiceID: serviceID}
	}
	testCapabilities.Entries(setID, scopes...)
	return testCapabilities.Grant(setID, services...)
}

// grantView derives a grant's read model from testCapabilities, as consent.Service.GrantView
// does from the capability store, for grants without Full intent.
func grantView(grant *storage.UserGrant) consent.GrantView {
	defs := testCapabilities.Definitions()
	view := consent.GrantView{
		IncludedServices:     make(map[id.PermissionSetID][]id.ServiceID, len(grant.GrantedPermissionSets)),
		CapabilitySelections: make(map[id.PermissionSetID]consent.CapabilitySelectionView, len(grant.GrantedPermissionSets)),
	}
	for _, entry := range grant.GrantedPermissionSets {
		view.IncludedServices[entry.PermissionSetID] = capability.IncludedServices(entry.GrantedCapabilityIDs, defs)
		view.CapabilitySelections[entry.PermissionSetID] = consent.CapabilitySelectionView{Intent: entry.Intent, ResolvedCapabilityIDs: entry.GrantedCapabilityIDs}
	}
	return view
}

type mockConsentService struct {
	getAgentConsentDetailFunc     func(ctx context.Context, agentID id.AgentID, principal id.Principal) (*consent.AgentConsentDetail, error)
	grantConsentFunc              func(ctx context.Context, req *consent.GrantRequest) (*storage.UserGrant, error)
	grantConsentView              *consent.GrantView
	revokeConsentFunc             func(ctx context.Context, principal id.Principal, agentID id.AgentID) error
	revokeConsentForPrincipalFunc func(ctx context.Context, principal id.Principal, agentID id.AgentID) error
	getAgentDelegationsFunc       func(ctx context.Context, principal id.Principal) ([]consent.AgentDelegation, error)
	getUserGrantsFunc             func(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error)
	requestedServiceCoverageFunc  func(ctx context.Context, principal id.Principal, agentID id.AgentID, serviceIDs []id.ServiceID) ([]consent.RequestedServiceStatus, error)
	grantViewFunc                 func(ctx context.Context, grant *storage.UserGrant) (consent.GrantView, error)
}

func (m *mockConsentService) GrantView(ctx context.Context, grant *storage.UserGrant) (consent.GrantView, error) {
	if m.grantViewFunc != nil {
		return m.grantViewFunc(ctx, grant)
	}
	return grantView(grant), nil
}

func (m *mockConsentService) RequestedServiceCoverage(ctx context.Context, principal id.Principal, agentID id.AgentID, serviceIDs []id.ServiceID) ([]consent.RequestedServiceStatus, error) {
	if m.requestedServiceCoverageFunc != nil {
		return m.requestedServiceCoverageFunc(ctx, principal, agentID, serviceIDs)
	}
	return []consent.RequestedServiceStatus{}, nil
}

func (m *mockConsentService) GetAgentConsentDetail(ctx context.Context, agentID id.AgentID, principal id.Principal) (*consent.AgentConsentDetail, error) {
	if m.getAgentConsentDetailFunc != nil {
		return m.getAgentConsentDetailFunc(ctx, agentID, principal)
	}
	return &consent.AgentConsentDetail{}, nil
}

// GrantConsent returns grantConsentView as the read model when it is set, and otherwise derives
// it from the test catalog as consent.Service does.
func (m *mockConsentService) GrantConsent(ctx context.Context, req *consent.GrantRequest) (*storage.UserGrant, consent.GrantView, error) {
	if m.grantConsentFunc == nil {
		return nil, consent.GrantView{}, nil
	}
	grant, err := m.grantConsentFunc(ctx, req)
	if err != nil || grant == nil {
		return grant, consent.GrantView{}, err
	}
	if m.grantConsentView != nil {
		return grant, *m.grantConsentView, nil
	}
	return grant, grantView(grant), nil
}

func (m *mockConsentService) RevokeConsent(ctx context.Context, principal id.Principal, agentID id.AgentID) error {
	if m.revokeConsentFunc != nil {
		return m.revokeConsentFunc(ctx, principal, agentID)
	}
	return nil
}

func (m *mockConsentService) RevokeConsentForPrincipal(ctx context.Context, principal id.Principal, agentID id.AgentID) error {
	if m.revokeConsentForPrincipalFunc != nil {
		return m.revokeConsentForPrincipalFunc(ctx, principal, agentID)
	}
	return nil
}

func (m *mockConsentService) GetAgentDelegations(ctx context.Context, principal id.Principal) ([]consent.AgentDelegation, error) {
	if m.getAgentDelegationsFunc != nil {
		return m.getAgentDelegationsFunc(ctx, principal)
	}
	return nil, nil
}

func (m *mockConsentService) GetUserGrants(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	if m.getUserGrantsFunc != nil {
		return m.getUserGrantsFunc(ctx, principal, agentID)
	}
	return nil, nil
}

type mockAgentsService struct {
	mockConsentService
	mock.Mock
}

func newMockAgentsService(t *testing.T) *mockAgentsService {
	t.Helper()
	m := &mockAgentsService{}
	m.Test(t)
	t.Cleanup(func() { m.AssertExpectations(t) })
	return m
}

func (m *mockAgentsService) GetAgentDelegations(ctx context.Context, principal id.Principal) ([]consent.AgentDelegation, error) {
	args := m.Called(ctx, principal)
	return args.Get(0).([]consent.AgentDelegation), args.Error(1)
}

// serviceSelections states included-service arrays in the grant request's raw form.
func serviceSelections(selections map[string][]string) map[string]json.RawMessage {
	raw := make(map[string]json.RawMessage, len(selections))
	for setID, services := range selections {
		encoded, err := json.Marshal(services)
		if err != nil {
			panic(err)
		}
		raw[setID] = encoded
	}
	return raw
}
