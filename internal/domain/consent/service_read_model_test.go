package consent

import (
	"context"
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
// services and the capability selection.
func TestService_GrantView(t *testing.T) {
	t.Parallel()
	f := newCapabilityConsentFixture()
	otherSet := id.NewPermissionSetID()
	grant := &storage.UserGrant{AgentID: f.agent.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
		{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.write, f.read}},
		{PermissionSetID: otherSet, GrantedCapabilityIDs: []id.CapabilityID{f.audit, id.NewCapabilityID()}},
	}}

	view, err := f.service().GrantView(context.Background(), grant)
	require.NoError(t, err)
	assert.Equal(t, map[id.PermissionSetID][]id.ServiceID{
		f.set.ID: {f.serviceA, f.serviceB},
		otherSet: {f.serviceC},
	}, view.IncludedServices, "services are deduplicated in first-seen order; an undefined capability contributes nothing")
	assert.Equal(t, CapabilitySelectionView{ResolvedCapabilityIDs: []id.CapabilityID{f.write, f.read}}, view.CapabilitySelections[f.set.ID])
	assert.True(t, view.ReconsentRequired, "the grant names a set the agent does not declare")

	t.Run("approval is required exactly when the grant fails validity", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		valid := &storage.UserGrant{AgentID: f.agent.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
			{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.read, f.audit}}}}
		view, err := f.service().GrantView(context.Background(), valid)
		require.NoError(t, err)
		assert.False(t, view.ReconsentRequired)

		lacking := &storage.UserGrant{AgentID: f.agent.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
			{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.read}}}}
		view, err = f.service().GrantView(context.Background(), lacking)
		require.NoError(t, err)
		assert.True(t, view.ReconsentRequired, "the grant lacks the mandatory audit capability")
	})

	t.Run("a Full entry is resolved and keeps its intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		full := &storage.UserGrant{AgentID: f.agent.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentFull}}}
		view, err := f.service().GrantView(context.Background(), full)
		require.NoError(t, err)
		assert.Equal(t, CapabilitySelectionView{Intent: storage.GrantIntentFull, ResolvedCapabilityIDs: []id.CapabilityID{f.read, f.write, f.audit}}, view.CapabilitySelections[f.set.ID])
		assert.Equal(t, []id.ServiceID{f.serviceA, f.serviceB, f.serviceC}, view.IncludedServices[f.set.ID])
		assert.Empty(t, full.GrantedPermissionSets[0].GrantedCapabilityIDs, "the stored grant is not changed")
	})

	t.Run("a grant granting nothing lists no services", func(t *testing.T) {
		t.Parallel()
		view, err := f.service().GrantView(context.Background(), &storage.UserGrant{AgentID: f.agent.ID})
		require.NoError(t, err)
		assert.Empty(t, view.IncludedServices)
		assert.Empty(t, view.CapabilitySelections)
	})

	t.Run("capability lookup failure propagates", func(t *testing.T) {
		t.Parallel()
		failing := capabilitytest.New()
		failing.FailWith(assert.AnError)
		_, err := f.service().WithCapabilities(failing).GrantView(context.Background(), grant)
		require.ErrorIs(t, err, assert.AnError)
	})
}

type staticGroupNames map[id.CapabilityGroupID]string

func (n staticGroupNames) GroupNames(_ context.Context, groupIDs []id.CapabilityGroupID) (map[id.CapabilityGroupID]string, error) {
	names := map[id.CapabilityGroupID]string{}
	for _, groupID := range groupIDs {
		names[groupID] = n[groupID]
	}
	return names, nil
}

// FR-001, FR-010, FR-016: the agent detail offers, per set, the capabilities the agent may
// request, in set order, with their group and services, and carries the Consent Granularity.
func TestService_GetAgentConsentDetailOffersCapabilities(t *testing.T) {
	t.Parallel()
	f := newCapabilityConsentFixture()
	calendar, chat := id.NewCapabilityGroupID(), id.NewCapabilityGroupID()
	for capabilityID, groupID := range map[id.CapabilityID]id.CapabilityGroupID{f.read: calendar, f.write: calendar, f.audit: chat} {
		definition := f.defs[capabilityID]
		definition.GroupID = groupID
		definition.Description = definition.Name + " description"
		definition.ReadOnly = capabilityID != f.write
		f.defs[capabilityID] = definition
	}
	f.agent.ConsentGranularity = storage.ConsentGranularityCapabilities
	f.agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{
		{CapabilityID: f.audit, RequirementType: storage.RequirementTypeOptional},
		{CapabilityID: f.read, RequirementType: storage.RequirementTypeMandatory},
	}
	f.agent.ServiceRequirements = []storage.ServiceRequirement{
		{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeMandatory},
		{ServiceID: f.serviceC, RequirementType: storage.RequirementTypeOptional},
	}

	detail, err := f.service().WithGroupNames(staticGroupNames{calendar: "Calendar", chat: "Chat"}).GetAgentConsentDetail(context.Background(), f.agent.ID, f.principal)

	require.NoError(t, err)
	assert.Equal(t, storage.ConsentGranularityCapabilities, detail.Agent.ConsentGranularity)
	require.Len(t, detail.ResolvedPermissionSets, 1)
	assert.Equal(t, []CapabilityOffer{
		{ID: f.read, Name: "Read", Description: "Read description", ReadOnly: true, RequirementType: storage.RequirementTypeMandatory,
			GroupID: calendar, GroupName: "Calendar", ServiceIDs: []id.ServiceID{f.serviceA}},
		{ID: f.audit, Name: "Audit", Description: "Audit description", ReadOnly: true, RequirementType: storage.RequirementTypeMandatory,
			GroupID: chat, GroupName: "Chat", ServiceIDs: []id.ServiceID{f.serviceC}},
	}, detail.ResolvedPermissionSets[0].Capabilities, "write is not listed by the agent entry and is never offered")
	assert.Equal(t, []id.CapabilityID{f.read, f.audit}, detail.ResolvedPermissionSets[0].ReadOnlyPreset)
	assert.Equal(t, []id.ServiceID{f.serviceA}, detail.ResolvedPermissionSets[0].RequiredServiceIDs,
		"only the mandatory requirement an offered capability needs; the optional one is not required")
}
