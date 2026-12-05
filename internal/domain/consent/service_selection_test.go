package consent

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func (f *capabilityConsentFixture) explicit(ids ...id.CapabilityID) *GrantRequest {
	return &GrantRequest{Principal: f.principal, AgentID: f.agent.ID,
		GrantedPermissionSets: []SetSelection{{PermissionSetID: f.set.ID, CapabilityIDs: append([]id.CapabilityID{}, ids...)}}}
}

func (f *capabilityConsentFixture) full() *GrantRequest {
	return &GrantRequest{Principal: f.principal, AgentID: f.agent.ID,
		GrantedPermissionSets: []SetSelection{{PermissionSetID: f.set.ID, Full: true}}}
}

func TestService_GrantConsentCapabilitySelection(t *testing.T) {
	t.Parallel()

	t.Run("full is stored as Full intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		grant, _, err := f.service().GrantConsent(context.Background(), f.full())
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Full: true}}, grant.GrantedPermissionSets)
	})

	t.Run("an explicit selection equal to Full is stored as Full intent", func(t *testing.T) {
		t.Parallel()
		f := newCapabilityConsentFixture()
		grant, _, err := f.service().GrantConsent(context.Background(), f.explicit(f.audit, f.write, f.read))
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, Full: true}}, grant.GrantedPermissionSets)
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
		svc.sessionRepo = &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{}}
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
		{"missing a mandatory capability", func(f *capabilityConsentFixture) *GrantRequest { return f.explicit(f.read) },
			capability.ErrMandatoryCapabilityNotSelected, func(f *capabilityConsentFixture) id.CapabilityID { return f.audit }},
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

func TestService_GrantConsentAuditRecordsFullIntent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		request func(*capabilityConsentFixture) *GrantRequest
		full    bool
	}{
		{"full marker", func(f *capabilityConsentFixture) *GrantRequest { return f.full() }, true},
		{"explicit selection equal to Full", func(f *capabilityConsentFixture) *GrantRequest {
			return f.explicit(f.read, f.write, f.audit)
		}, true},
		{"included-service request equal to Full", func(f *capabilityConsentFixture) *GrantRequest {
			return f.request(f.serviceA, f.serviceB, f.serviceC)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityConsentFixture()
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
			if tc.full {
				assert.Equal(t, map[string]any{"permission_set_id": f.set.ID.String(), "full": true}, entry)
				return
			}
			assert.NotContains(t, entry, "full")
			assert.Len(t, entry["granted_capability_ids"], 3)
		})
	}
}
