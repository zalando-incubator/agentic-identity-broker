package storage

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
)

func TestEffectiveScopes(t *testing.T) {
	svcA := id.NewServiceID()
	svcB := id.NewServiceID()
	psRead := id.NewPermissionSetID()
	psWrite := id.NewPermissionSetID()

	sets := map[id.PermissionSetID]*PermissionSet{
		psRead: {ID: psRead, ServiceScopes: []ServiceScope{
			{ServiceID: svcA, Scopes: []string{"read", "list"}},
			{ServiceID: svcB, Scopes: []string{"b:read"}},
		}},
		psWrite: {ID: psWrite, ServiceScopes: []ServiceScope{
			{ServiceID: svcA, Scopes: []string{"write", "read"}},
		}},
	}
	entry := func(psID id.PermissionSetID, svcs ...id.ServiceID) GrantedPermissionSetEntry {
		return GrantedPermissionSetEntry{PermissionSetID: psID, IncludedServiceIDs: svcs}
	}

	tests := []struct {
		name     string
		agent    *Agent
		entries  []GrantedPermissionSetEntry
		scopes   map[id.ServiceID][]string
		excluded map[id.ServiceID]ScopeExclusionReason
	}{
		{
			name:    "no service requirements uses the permission-set scopes",
			agent:   &Agent{},
			entries: []GrantedPermissionSetEntry{entry(psRead, svcA, svcB)},
			scopes: map[id.ServiceID][]string{
				svcA: {"list", "read"},
				svcB: {"b:read"},
			},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
		{
			name:     "services not included in the entry are ignored",
			agent:    &Agent{},
			entries:  []GrantedPermissionSetEntry{entry(psRead, svcA)},
			scopes:   map[id.ServiceID][]string{svcA: {"list", "read"}},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
		{
			name:    "union over several entries",
			agent:   &Agent{},
			entries: []GrantedPermissionSetEntry{entry(psRead, svcA), entry(psWrite, svcA)},
			scopes: map[id.ServiceID][]string{
				svcA: {"list", "read", "write"},
			},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
		{
			name: "require_all_scopes passes the union",
			agent: &Agent{ServiceRequirements: []ServiceRequirement{
				{ServiceID: svcA, RequireAllScopes: true},
			}},
			entries:  []GrantedPermissionSetEntry{entry(psRead, svcA), entry(psWrite, svcA)},
			scopes:   map[id.ServiceID][]string{svcA: {"list", "read", "write"}},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
		{
			name: "required_scopes intersect the union",
			agent: &Agent{ServiceRequirements: []ServiceRequirement{
				{ServiceID: svcA, RequiredScopes: []string{"read", "admin"}},
			}},
			entries:  []GrantedPermissionSetEntry{entry(psRead, svcA), entry(psWrite, svcA)},
			scopes:   map[id.ServiceID][]string{svcA: {"read"}},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
		{
			name: "an empty intersection drops the service",
			agent: &Agent{ServiceRequirements: []ServiceRequirement{
				{ServiceID: svcA, RequiredScopes: []string{"admin"}},
			}},
			entries:  []GrantedPermissionSetEntry{entry(psRead, svcA)},
			scopes:   map[id.ServiceID][]string{},
			excluded: map[id.ServiceID]ScopeExclusionReason{svcA: ScopeExclusionIntersectionEmpty},
		},
		{
			name: "a service outside the requirements is dropped",
			agent: &Agent{ServiceRequirements: []ServiceRequirement{
				{ServiceID: svcA, RequireAllScopes: true},
			}},
			entries:  []GrantedPermissionSetEntry{entry(psRead, svcA, svcB)},
			scopes:   map[id.ServiceID][]string{svcA: {"list", "read"}},
			excluded: map[id.ServiceID]ScopeExclusionReason{svcB: ScopeExclusionServiceRequirementExcluded},
		},
		{
			name:     "a repeated set takes the inclusion list of its last entry",
			agent:    &Agent{},
			entries:  []GrantedPermissionSetEntry{entry(psRead, svcA, svcB), entry(psRead, svcB)},
			scopes:   map[id.ServiceID][]string{svcB: {"b:read"}},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
		{
			name:     "an entry whose set is not resolved contributes nothing",
			agent:    &Agent{},
			entries:  []GrantedPermissionSetEntry{entry(id.NewPermissionSetID(), svcA)},
			scopes:   map[id.ServiceID][]string{},
			excluded: map[id.ServiceID]ScopeExclusionReason{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EffectiveScopes(tt.agent, tt.entries, sets)
			assert.Equal(t, tt.scopes, got.Scopes)
			assert.Equal(t, tt.excluded, got.Excluded)
		})
	}
}

func TestEffectiveScopes_EmptySetScopesAreKeptWithoutReason(t *testing.T) {
	svc := id.NewServiceID()
	ps := id.NewPermissionSetID()
	sets := map[id.PermissionSetID]*PermissionSet{
		ps: {ID: ps, ServiceScopes: []ServiceScope{{ServiceID: svc, Scopes: nil}}},
	}
	agent := &Agent{ServiceRequirements: []ServiceRequirement{{ServiceID: svc, RequiredScopes: []string{"read"}}}}

	got := EffectiveScopes(agent, []GrantedPermissionSetEntry{{PermissionSetID: ps, IncludedServiceIDs: []id.ServiceID{svc}}}, sets)

	assert.Contains(t, got.Scopes, svc)
	assert.Empty(t, got.Scopes[svc])
	assert.Empty(t, got.Excluded)
}
