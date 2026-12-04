package consent

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

// Research R6 (FR-010, FR-013, API-003, US2.4): the consent view lists a set's services as its
// effective capabilities need them, per agent.
func TestService_GetAgentConsentDetailDerivesServiceView(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		mutate func(*capabilityConsentFixture)
		want   func(*capabilityConsentFixture) []capability.ServiceRequirement
	}{
		{
			name: "every effective capability's service, mandatory when a mandatory capability needs it",
			want: func(f *capabilityConsentFixture) []capability.ServiceRequirement {
				return []capability.ServiceRequirement{
					{ServiceID: f.serviceA, Scopes: []string{"repo:read", "repo:write"}, RequirementType: storage.RequirementTypeOptional},
					{ServiceID: f.serviceB, Scopes: []string{"ci:trigger"}, RequirementType: storage.RequirementTypeOptional},
					{ServiceID: f.serviceC, Scopes: []string{"audit:read"}, RequirementType: storage.RequirementTypeMandatory},
				}
			},
		},
		{
			name: "a service shared by an optional and a mandatory capability is mandatory",
			mutate: func(f *capabilityConsentFixture) {
				f.set.Capabilities[0].RequirementType = storage.RequirementTypeMandatory
			},
			want: func(f *capabilityConsentFixture) []capability.ServiceRequirement {
				return []capability.ServiceRequirement{
					{ServiceID: f.serviceA, Scopes: []string{"repo:read", "repo:write"}, RequirementType: storage.RequirementTypeMandatory},
					{ServiceID: f.serviceB, Scopes: []string{"ci:trigger"}, RequirementType: storage.RequirementTypeOptional},
					{ServiceID: f.serviceC, Scopes: []string{"audit:read"}, RequirementType: storage.RequirementTypeMandatory},
				}
			},
		},
		{
			name: "an agent entry that lists capabilities hides the others and can make one mandatory",
			mutate: func(f *capabilityConsentFixture) {
				f.set.Capabilities[2].RequirementType = storage.RequirementTypeOptional
				f.agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{
					{CapabilityID: f.read, RequirementType: storage.RequirementTypeMandatory},
					{CapabilityID: f.audit, RequirementType: storage.RequirementTypeOptional},
				}
			},
			want: func(f *capabilityConsentFixture) []capability.ServiceRequirement {
				return []capability.ServiceRequirement{
					{ServiceID: f.serviceA, Scopes: []string{"repo:read"}, RequirementType: storage.RequirementTypeMandatory},
					{ServiceID: f.serviceC, Scopes: []string{"audit:read"}, RequirementType: storage.RequirementTypeOptional},
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityConsentFixture()
			if tc.mutate != nil {
				tc.mutate(f)
			}
			detail, err := f.service().GetAgentConsentDetail(context.Background(), f.agent.ID, f.principal)
			require.NoError(t, err)
			require.Len(t, detail.ResolvedPermissionSets, 1)
			entry := detail.ResolvedPermissionSets[0]
			assert.Equal(t, f.set.ID, entry.PermissionSet.ID)
			assert.Equal(t, storage.RequirementTypeOptional, entry.RequirementType)
			assert.Equal(t, tc.want(f), entry.Services)
		})
	}

	t.Run("a capability needing a service outside the agent's service requirements is hidden, as consent cannot grant it", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.agent.ServiceRequirements = []storage.ServiceRequirement{
			{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional},
			{ServiceID: f.serviceC, RequirementType: storage.RequirementTypeOptional},
		}
		resolved, err := f.service().resolvePermissionSets(context.Background(), f.agent)
		require.NoError(t, err)
		require.Len(t, resolved, 1)
		assert.Equal(t, []capability.ServiceRequirement{
			{ServiceID: f.serviceA, Scopes: []string{"repo:read"}, RequirementType: storage.RequirementTypeOptional},
			{ServiceID: f.serviceC, Scopes: []string{"audit:read"}, RequirementType: storage.RequirementTypeMandatory},
		}, resolved[0].Services)
	})

	t.Run("capability lookup failure fails the detail", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		failing := capabilitytest.New()
		failing.FailWith(assert.AnError)
		_, err := f.service().WithCapabilities(failing).GetAgentConsentDetail(context.Background(), f.agent.ID, f.principal)
		require.ErrorIs(t, err, assert.AnError)
	})

	t.Run("a missing resolver fails closed", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		_, err := f.service().WithCapabilities(nil).GetAgentConsentDetail(context.Background(), f.agent.ID, f.principal)
		require.Error(t, err)
	})
}

// FR-015: the grant read model lists, per granted set, the union of the granted capabilities'
// services.
func TestService_IncludedServices(t *testing.T) {
	t.Parallel()
	f := newCapabilityConsentFixture()
	otherSet := id.NewPermissionSetID()
	grant := &storage.UserGrant{GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
		{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.write, f.read}},
		{PermissionSetID: otherSet, GrantedCapabilityIDs: []id.CapabilityID{f.audit, id.NewCapabilityID()}},
	}}

	included, err := f.service().IncludedServices(context.Background(), grant)
	require.NoError(t, err)
	assert.Equal(t, map[id.PermissionSetID][]id.ServiceID{
		f.set.ID: {f.serviceA, f.serviceB},
		otherSet: {f.serviceC},
	}, included, "services are deduplicated in first-seen order; an undefined capability contributes nothing")

	t.Run("a grant granting nothing lists no services", func(t *testing.T) {
		t.Parallel()
		included, err := f.service().IncludedServices(context.Background(), &storage.UserGrant{})
		require.NoError(t, err)
		assert.Empty(t, included)
	})

	t.Run("capability lookup failure propagates", func(t *testing.T) {
		t.Parallel()
		failing := capabilitytest.New()
		failing.FailWith(assert.AnError)
		_, err := f.service().WithCapabilities(failing).IncludedServices(context.Background(), grant)
		require.True(t, errors.Is(err, assert.AnError))
	})
}
