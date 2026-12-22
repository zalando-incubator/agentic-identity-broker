package consent

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func (f *capabilityConsentFixture) explicit(ids ...id.CapabilityID) *GrantRequest {
	return &GrantRequest{Principal: f.principal, AgentID: f.agent.ID,
		GrantedPermissionSets: []SetGrantRequest{{PermissionSetID: f.set.ID, CapabilityIDs: append([]id.CapabilityID{}, ids...)}}}
}

func (f *capabilityConsentFixture) full() *GrantRequest {
	return &GrantRequest{Principal: f.principal, AgentID: f.agent.ID,
		GrantedPermissionSets: []SetGrantRequest{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentFull}}}
}

func (f *capabilityConsentFixture) readOnly() *GrantRequest {
	return &GrantRequest{Principal: f.principal, AgentID: f.agent.ID,
		GrantedPermissionSets: []SetGrantRequest{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentReadOnly}}}
}

func (f *capabilityConsentFixture) markReadOnly(ids ...id.CapabilityID) {
	for _, capabilityID := range ids {
		definition := f.defs[capabilityID]
		definition.ReadOnly = true
		f.defs[capabilityID] = definition
	}
}

func TestService_GrantConsentReadOnlyIntent(t *testing.T) {
	t.Parallel()

	t.Run("read-only intent is stored as Read-only intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.markReadOnly(f.read, f.audit)
		grant, _, err := f.service().GrantConsent(context.Background(), f.readOnly())
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentReadOnly}}, grant.GrantedPermissionSets)
	})

	t.Run("read-only intent equal to Full stays Read-only intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.markReadOnly(f.read, f.write, f.audit)
		grant, _, err := f.service().GrantConsent(context.Background(), f.readOnly())
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentReadOnly}}, grant.GrantedPermissionSets,
			"a write capability added later is never granted to a Read-only approval")
	})

	// Review of PR #650: Read-only intent never resolves to a write capability, so it cannot
	// carry a mandatory one; the caller sends the Read-only preset as explicit IDs instead.
	t.Run("read-only intent with a mandatory write capability conflicts", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.markReadOnly(f.read)
		_, _, err := f.service().GrantConsent(context.Background(), f.readOnly())
		require.ErrorIs(t, err, ErrReadOnlyIntentConflict)
		assert.Contains(t, err.Error(), f.audit.String())
		assert.Zero(t, f.grants.createCalls)
	})

	t.Run("the Read-only preset with a mandatory write capability is stored as explicit IDs", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.markReadOnly(f.read)
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.read, f.audit))
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.read, f.audit}}}, grant.GrantedPermissionSets)
	})

	t.Run("read-only intent without a read-only or mandatory capability is an invalid selection", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.set.Capabilities[2].RequirementType = storage.RequirementTypeOptional
		_, _, err := f.service().GrantConsent(context.Background(), f.readOnly())
		require.ErrorIs(t, err, ErrInvalidCapabilitySelection)
		require.ErrorIs(t, err, capability.ErrEmptySelection)
	})

	t.Run("an unknown intent is an invalid selection", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		request := f.full()
		request.GrantedPermissionSets[0].Intent = "write_only"
		_, _, err := f.service().GrantConsent(context.Background(), request)
		require.ErrorIs(t, err, ErrInvalidCapabilitySelection)
	})

	t.Run("a Read-only grant resolves to the read-only capabilities and drops a write capability made mandatory", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.markReadOnly(f.read, f.audit)
		svc := f.service()
		_, _, err := svc.GrantConsent(context.Background(), f.readOnly())
		require.NoError(t, err)

		grant, err := svc.VerifyAgentAccess(context.Background(), f.principal, f.agent.ID)
		require.NoError(t, err)
		view, err := svc.GrantView(context.Background(), grant)
		require.NoError(t, err)
		assert.Equal(t, []id.CapabilityID{f.read, f.audit}, view.CapabilitySelections[f.set.ID].ResolvedCapabilityIDs)

		f.set.Capabilities[1].RequirementType = storage.RequirementTypeMandatory
		status, err := svc.CheckConsent(context.Background(), f.principal, f.agent)
		require.NoError(t, err)
		assert.Equal(t, ports.ConsentMandatoryCapabilityMissing, status.Reason)
	})
}

func TestService_GrantConsentCapabilitySelection(t *testing.T) {
	t.Parallel()

	t.Run("full is stored as Full intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		grant, _, err := f.service().GrantConsent(context.Background(), f.full())
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentFull}}, grant.GrantedPermissionSets)
	})

	t.Run("an explicit selection equal to Full is stored as Full intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.audit, f.write, f.read))
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Intent: storage.GrantIntentFull}}, grant.GrantedPermissionSets)
	})

	// Architecture review of PR #650 (F1): when the Read-only preset keeps a mandatory write
	// capability and equals Full, the screen sends the Read-only approval as explicit IDs. Full
	// intent would widen it to write capabilities added later, so it stays a fixed list.
	t.Run("an explicit selection equal to Full and to the Read-only preset stays explicit", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.markReadOnly(f.read, f.write)
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.read, f.write, f.audit))
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.read, f.write, f.audit}}}, grant.GrantedPermissionSets)
	})

	t.Run("a narrower explicit selection is stored as explicit IDs", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.read, f.audit))
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.read, f.audit}}}, grant.GrantedPermissionSets)
	})

	t.Run("an included-service request equal to Full stays explicit", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		grant, _, err := f.service().GrantConsent(context.Background(), f.request(f.serviceA, f.serviceB, f.serviceC))
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.read, f.write, f.audit}}}, grant.GrantedPermissionSets,
			"the per-service screen never produces a widening grant (FR-015)")
	})

	t.Run("an omitted optional set has no entry and an omitted mandatory set is rejected", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		other := &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: "Other", Capabilities: []storage.CapabilityEntry{{CapabilityID: f.read, RequirementType: storage.RequirementTypeOptional}}}
		f.agent.PermissionSets = append(f.agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: other.ID, RequirementType: storage.RequirementTypeOptional})
		svc := f.service()
		svc.psService.(*mockPermissionSetService).permissionSets[other.ID] = other
		grant, _, err := svc.GrantConsent(context.Background(), f.explicit(f.read, f.audit))
		require.NoError(t, err)
		require.Len(t, grant.GrantedPermissionSets, 1)

		f.agent.PermissionSets[1].RequirementType = storage.RequirementTypeMandatory
		_, _, err = f.service().GrantConsent(context.Background(), f.explicit(f.read, f.audit))
		require.ErrorIs(t, err, ErrMissingMandatoryPS)
	})

	t.Run("re-approving an unchanged Full selection is a no-op", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		_, _, err := f.service().GrantConsent(context.Background(), f.full())
		require.NoError(t, err)
		_, _, err = f.service().GrantConsent(context.Background(), f.explicit(f.read, f.write, f.audit))
		require.NoError(t, err)
		assert.Equal(t, 1, f.grants.createCalls)
		assert.Zero(t, f.grants.updateCalls, "a Full-equal selection matches the stored Full intent")
	})

	t.Run("a narrower selection replaces Full intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		_, _, err := f.service().GrantConsent(context.Background(), f.full())
		require.NoError(t, err)
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.audit))
		require.NoError(t, err)
		assert.Equal(t, 1, f.grants.updateCalls)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.audit}}}, grant.GrantedPermissionSets)
	})

	t.Run("the requested services take the resolved selection", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		svc := f.service()
		noSessions := &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{}}
		svc.sessionRepo, svc.sessionQueries = noSessions, noSessions
		_, _, err := svc.GrantConsent(context.Background(), f.explicit(f.audit))
		require.ErrorIs(t, err, ErrUnconnectedServices)
		assert.Contains(t, err.Error(), f.serviceC.String())
		assert.NotContains(t, err.Error(), f.serviceA.String(), "only services of selected capabilities need a session")
	})
}

func TestService_GrantConsentRejectsInvalidCapabilitySelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		request func(*capabilityConsentFixture) *GrantRequest
		cause   error
		names   func(*capabilityConsentFixture) id.CapabilityID
	}{
		{"an unoffered capability", func(f *capabilityConsentFixture) *GrantRequest { return f.explicit(f.audit, f.unoffered) },
			capability.ErrCapabilityNotOffered, func(f *capabilityConsentFixture) id.CapabilityID { return f.unoffered }},
		{"a repeated capability", func(f *capabilityConsentFixture) *GrantRequest { return f.explicit(f.audit, f.audit) },
			capability.ErrDuplicateCapability, func(f *capabilityConsentFixture) id.CapabilityID { return f.audit }},
		{"an empty selection", func(f *capabilityConsentFixture) *GrantRequest { return f.explicit() },
			capability.ErrEmptySelection, nil},
		{"a capability outside the agent's service requirements", func(f *capabilityConsentFixture) *GrantRequest {
			f.agent.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional}, {ServiceID: f.serviceC, RequirementType: storage.RequirementTypeOptional}}
			return f.explicit(f.audit, f.write)
		}, capability.ErrCapabilityNotOffered, func(f *capabilityConsentFixture) id.CapabilityID { return f.write }},
		{"both Full and explicit IDs", func(f *capabilityConsentFixture) *GrantRequest {
			req := f.full()
			req.GrantedPermissionSets[0].CapabilityIDs = []id.CapabilityID{f.audit}
			return req
		}, nil, nil},
		{"included services with a capability form", func(f *capabilityConsentFixture) *GrantRequest {
			req := f.explicit(f.audit)
			req.GrantedPermissionSets[0].IncludedServiceIDs = []id.ServiceID{f.serviceC}
			return req
		}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityConsentFixture()
			f.unoffered = id.NewCapabilityID()
			svc := f.service()
			svc.sessionRepo = nil
			grant, _, err := svc.GrantConsent(context.Background(), tc.request(f))
			require.ErrorIs(t, err, ErrInvalidCapabilitySelection)
			if tc.cause != nil {
				require.ErrorIs(t, err, tc.cause)
			}
			assert.Contains(t, err.Error(), "permission set "+f.set.ID.String())
			if tc.names != nil {
				assert.Contains(t, err.Error(), tc.names(f).String())
			}
			assert.Nil(t, grant)
			assert.Zero(t, f.grants.createCalls+f.grants.updateCalls, "an invalid selection never changes the grant")
		})
	}
}

// Review of PR #650: a capability that became mandatory after the consent screen loaded is
// missing from the selection the screen sends. The request conflicts with the agent's current
// definition, so it is 409 and the stored grant stays unchanged until the user reviews the change.
func TestService_GrantConsentRejectsSelectionWithoutMandatoryCapabilityAsConflict(t *testing.T) {
	t.Parallel()
	f := newCapabilityConsentFixture()
	stored, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.read, f.audit))
	require.NoError(t, err)
	before := *stored
	before.GrantedPermissionSets = slices.Clone(stored.GrantedPermissionSets)
	f.set.Capabilities[1].RequirementType = storage.RequirementTypeMandatory

	grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.read, f.audit))

	require.ErrorIs(t, err, ErrCapabilitySelectionConflict)
	require.ErrorIs(t, err, capability.ErrMandatoryCapabilityNotSelected)
	require.NotErrorIs(t, err, ErrInvalidCapabilitySelection)
	assert.Contains(t, err.Error(), "permission set "+f.set.ID.String())
	assert.Contains(t, err.Error(), f.write.String())
	assert.Nil(t, grant)
	assert.Zero(t, f.grants.updateCalls, "the stored grant stays as the user last approved it")
	assert.Equal(t, before.GrantedPermissionSets, f.grants.grants[stored.ID].GrantedPermissionSets)
}

func TestService_GrantConsentAuditRecordsIntent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		readOnly bool
		request  func(*capabilityConsentFixture) *GrantRequest
		intent   string
	}{
		{"full marker", false, func(f *capabilityConsentFixture) *GrantRequest { return f.full() }, "full"},
		{"explicit selection equal to Full", false, func(f *capabilityConsentFixture) *GrantRequest {
			return f.explicit(f.read, f.write, f.audit)
		}, "full"},
		// Architecture review of PR #650 (F6): the Read-only intent appears in the audit record too.
		{"read-only marker", true, func(f *capabilityConsentFixture) *GrantRequest { return f.readOnly() }, "read_only"},
		{"included-service request equal to Full", false, func(f *capabilityConsentFixture) *GrantRequest {
			return f.request(f.serviceA, f.serviceB, f.serviceC)
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityConsentFixture()
			if tc.readOnly {
				f.markReadOnly(f.read, f.audit)
			}
			var logs bytes.Buffer
			svc := f.service()
			svc.logger = slog.New(slog.NewJSONHandler(&logs, nil))
			_, _, err := svc.GrantConsent(context.Background(), tc.request(f))
			require.NoError(t, err)

			var record map[string]any
			require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
			assert.Equal(t, "consent.grant.created", record["event"])
			entries := record["granted_permission_sets"].([]any)
			require.Len(t, entries, 1)
			entry := entries[0].(map[string]any)
			if tc.intent != "" {
				assert.Equal(t, map[string]any{"permission_set_id": f.set.ID.String(), "intent": tc.intent}, entry)
				return
			}
			assert.NotContains(t, entry, "intent")
			assert.Len(t, entry["granted_capability_ids"], 3)
		})
	}
}

// A capability selection must keep every mandatory service requirement that the set can supply,
// as the included-service form does, so authorization never asks for a service the screen did
// not offer a login for.
func TestService_GrantConsentCapabilitySelectionKeepsMandatoryServiceRequirements(t *testing.T) {
	t.Parallel()
	requirements := func(f *capabilityConsentFixture) []storage.ServiceRequirement {
		return []storage.ServiceRequirement{
			{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional},
			{ServiceID: f.serviceB, RequirementType: storage.RequirementTypeMandatory},
			{ServiceID: f.serviceC, RequirementType: storage.RequirementTypeOptional},
		}
	}

	t.Run("an explicit selection without a capability for a mandatory service is invalid", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.agent.ServiceRequirements = requirements(f)
		svc := f.service()
		_, _, err := svc.GrantConsent(context.Background(), f.explicit(f.read, f.audit))
		require.ErrorIs(t, err, ErrInvalidCapabilitySelection)
		require.ErrorIs(t, err, capability.ErrMandatoryServiceNotSelected)
		assert.Contains(t, err.Error(), f.serviceB.String())
		assert.Zero(t, f.grants.createCalls)
	})

	t.Run("Read-only intent that leaves out a mandatory service is invalid", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.agent.ServiceRequirements = requirements(f)
		f.markReadOnly(f.read, f.audit)
		_, _, err := f.service().GrantConsent(context.Background(), f.readOnly())
		require.ErrorIs(t, err, capability.ErrMandatoryServiceNotSelected)
	})

	t.Run("a selection with a capability for the mandatory service is stored", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		f.agent.ServiceRequirements = requirements(f)
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.write, f.audit))
		require.NoError(t, err)
		assert.Equal(t, []id.CapabilityID{f.write, f.audit}, grant.GrantedPermissionSets[0].GrantedCapabilityIDs)
	})

	t.Run("a mandatory service the set cannot supply does not constrain the selection", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		other := id.NewServiceID()
		f.agent.ServiceRequirements = append(requirements(f)[:1], storage.ServiceRequirement{ServiceID: f.serviceC, RequirementType: storage.RequirementTypeOptional},
			storage.ServiceRequirement{ServiceID: other, RequirementType: storage.RequirementTypeMandatory})
		_, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.read, f.audit))
		require.NoError(t, err)
	})
}

// GrantConsent fails when a set includes a capability that has no definition, instead of
// offering or storing it.
func TestService_GrantConsentFailsOnMissingDefinition(t *testing.T) {
	t.Parallel()
	f := newCapabilityConsentFixture()
	delete(f.defs, f.read)
	_, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.audit))
	require.ErrorIs(t, err, capability.ErrDefinitionMissing)
	assert.Zero(t, f.grants.createCalls)
}
