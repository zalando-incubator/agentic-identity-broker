package servicescope

import (
	"context"
	"errors"
	"sync"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var (
	githubID      = id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010")
	jiraID        = id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440020")
	salesforceID  = id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440030")
	identityID    = id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440040")
	identitySetID = id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440002")
	readSetID     = id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001")
	triageSetID   = id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440003")
	jiraSetID     = id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440004")
	errStorage    = errors.New("storage unavailable")
)

func ptrTo(value string) *string { return &value }

type fakeServices struct {
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	err      error
	calls    int
}

func newFakeServices() *fakeServices {
	services := map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}
	for serviceID, canonicalID := range map[id.ServiceID]string{githubID: "github", jiraID: "jira", salesforceID: "salesforce", identityID: "corporate-identity"} {
		services[serviceID] = &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, CanonicalID: ptrTo(canonicalID), DisplayName: canonicalID}
	}
	return &fakeServices{services: services}
}

func (f *fakeServices) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if service, ok := f.services[serviceID]; ok {
		return service, nil
	}
	return nil, ports.ErrNotFound
}

func (f *fakeServices) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	for _, service := range f.services {
		if service.CanonicalID != nil && *service.CanonicalID == canonicalID {
			return service, nil
		}
	}
	return nil, &storage.StorageError{Kind: storage.ErrorKindNotFound}
}

type fakePermissionSets struct {
	sets map[id.PermissionSetID]*storage.PermissionSet
	err  error
}

func (f *fakePermissionSets) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	if f.err != nil {
		return nil, f.err
	}
	var result []*storage.PermissionSet
	for _, setID := range ids {
		if set, ok := f.sets[setID]; ok {
			result = append(result, set)
		}
	}
	return result, nil
}

var (
	capabilityIDsMu sync.Mutex
	capabilityIDs   = map[[2]string]id.CapabilityID{}
)

// capabilityFor returns the stable capability ID of a set's single capability on a service,
// the shape the upgrade migrations produce.
func capabilityFor(setID id.PermissionSetID, serviceID id.ServiceID) id.CapabilityID {
	capabilityIDsMu.Lock()
	defer capabilityIDsMu.Unlock()
	key := [2]string{setID.String(), serviceID.String()}
	if existing, ok := capabilityIDs[key]; ok {
		return existing
	}
	capabilityIDs[key] = id.NewCapabilityID()
	return capabilityIDs[key]
}

type castSet struct {
	setID     id.PermissionSetID
	serviceID id.ServiceID
	scopes    []string
}

var castSets = []castSet{
	{identitySetID, identityID, []string{"profile"}},
	{readSetID, githubID, []string{"repo", "user:email"}},
	{triageSetID, githubID, []string{"repo"}},
	{jiraSetID, jiraID, []string{"read:jira-work"}},
}

func castPermissionSets() map[id.PermissionSetID]*storage.PermissionSet {
	sets := map[id.PermissionSetID]*storage.PermissionSet{}
	for _, cast := range castSets {
		sets[cast.setID] = &storage.PermissionSet{ID: cast.setID, Capabilities: []storage.CapabilityEntry{
			{CapabilityID: capabilityFor(cast.setID, cast.serviceID), RequirementType: storage.RequirementTypeOptional},
		}}
	}
	return sets
}

func castDefinitions() capability.Definitions {
	defs := capability.Definitions{}
	for _, cast := range castSets {
		capabilityID := capabilityFor(cast.setID, cast.serviceID)
		defs[capabilityID] = storage.Capability{ID: capabilityID, CanonicalID: cast.setID.String() + "-" + cast.serviceID.String(),
			ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: cast.serviceID, Scopes: cast.scopes}}}
	}
	return defs
}

// withSet adds a one-capability set on serviceID to sets and defs.
func withSet(sets map[id.PermissionSetID]*storage.PermissionSet, defs capability.Definitions, setID id.PermissionSetID, serviceID id.ServiceID, scopes ...string) {
	capabilityID := capabilityFor(setID, serviceID)
	sets[setID] = &storage.PermissionSet{ID: setID, Capabilities: []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeOptional}}}
	defs[capabilityID] = storage.Capability{ID: capabilityID, CanonicalID: capabilityID.String() + "-c",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceID, Scopes: scopes}}}
}

type fakeCapabilities struct {
	defs capability.Definitions
	err  error
}

func (f *fakeCapabilities) GetByIDs(_ context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	if f.err != nil {
		return nil, f.err
	}
	var result []storage.Capability
	for _, capabilityID := range ids {
		if definition, ok := f.defs[capabilityID]; ok {
			result = append(result, definition)
		}
	}
	return result, nil
}

// castAgent declares Identity Access, both GitHub sets and Jira Read, with optional fixed
// requirements for GitHub (repo user:email) and Jira.
func castAgent() *storage.Agent {
	return &storage.Agent{
		ID: id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: identitySetID, RequirementType: storage.RequirementTypeMandatory},
			{PermissionSetID: readSetID, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: triageSetID, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: jiraSetID, RequirementType: storage.RequirementTypeOptional},
		},
		ServiceRequirements: []storage.ServiceRequirement{
			{ServiceID: githubID, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"repo", "user:email"}},
			{ServiceID: jiraID, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"read:jira-work"}},
		},
	}
}

// entry grants, per service, the set's capability on it; a pair the set does not define yields a
// capability the set does not include.
func entry(setID id.PermissionSetID, services ...id.ServiceID) storage.GrantedPermissionSetEntry {
	granted := make([]id.CapabilityID, len(services))
	for i, serviceID := range services {
		granted[i] = capabilityFor(setID, serviceID)
	}
	return storage.GrantedPermissionSetEntry{PermissionSetID: setID, GrantedCapabilityIDs: granted}
}
