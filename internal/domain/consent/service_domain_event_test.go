package consent

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsentRevocationDomainEvent(t *testing.T) {
	failure := errors.New("storage unavailable")
	type ctxValueKey struct{}
	for _, tc := range []struct {
		name              string
		grantExists       bool
		deleteErr         error
		cleanupErr        error
		cancelAfterCommit bool
		wantErr           error
		wantEvent         bool
		readErr           error
		readTimeout       bool
		missingAgent      bool
		missingService    bool
		capabilityErr     error
		wantErrorKind     string
	}{
		{name: "success", grantExists: true, wantEvent: true},
		{name: "caller canceled after commit", grantExists: true, cancelAfterCommit: true, wantEvent: true},
		{name: "cleanup failure", grantExists: true, cleanupErr: failure, wantErr: failure, wantEvent: true},
		{name: "missing agent", grantExists: true, wantEvent: true, missingAgent: true},
		{name: "missing service", grantExists: true, wantEvent: true, missingService: true},
		{name: "connection failure", grantExists: true, wantEvent: true, readErr: storage.NewStorageError("GetReferences", storage.ErrorKindConnection, failure, "lookup failed"), wantErrorKind: "connection"},
		{name: "unknown failure", grantExists: true, wantEvent: true, readErr: failure, wantErrorKind: "unknown"},
		{name: "timeout", grantExists: true, wantEvent: true, readTimeout: true, wantErrorKind: "timeout"},
		{name: "capability resolution failure", grantExists: true, wantEvent: true, capabilityErr: storage.NewStorageError("GetByIDs", storage.ErrorKindConnection, failure, "lookup failed"), wantErrorKind: "connection"},
		{name: "delete failure", grantExists: true, deleteErr: failure, wantErr: failure},
		{name: "not found", wantErr: ErrGrantNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxValueKey{}, "trace-context"))
			defer cancel()
			grants := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}}
			validUntil := time.Now().Add(time.Hour).UTC()
			psID, serviceID := id.NewPermissionSetID(), id.NewServiceID()
			testCapabilities.Entries(psID, capabilitytest.ServiceScope{ServiceID: serviceID, RequirementType: storage.RequirementTypeOptional})
			grant := &storage.UserGrant{
				ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: id.NewPrincipal("resource-owner"), AgentID: id.NewAgentID(),
				ValidUntil: &validUntil, UpdatedAt: validUntil.Add(-time.Hour),
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{testCapabilities.Grant(psID, serviceID)},
			}
			if tc.grantExists {
				grants.grants[grant.ID] = grant
			}
			grants.err = tc.deleteErr
			var grantRepo ports.UserGrantRepository = grants
			if tc.cancelAfterCommit {
				grantRepo = postCommitCancelGrantRepo{UserGrantRepository: grants, cancel: cancel}
			}
			refreshRepo := &mockConsentRefreshRepo{err: tc.cleanupErr}
			capture := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, nil)}
			entry := grant.GrantedPermissionSets[0]
			agent := &storage.Agent{ID: grant.AgentID, DisplayName: "Travel Assistant", Description: "agent description must not enter references"}
			ps := &storage.PermissionSet{ID: entry.PermissionSetID, Name: "Calendar read"}
			provider := &model.ThirdpartyOAuth2ProviderEntity{ID: grantedServiceIDs(entry)[0], DisplayName: "Work Calendar"}
			agents := map[id.AgentID]*storage.Agent{agent.ID: agent}
			if tc.missingAgent {
				delete(agents, agent.ID)
			}
			services := map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}
			if !tc.missingService {
				services[provider.ID] = provider
			}
			var calls int
			var lookupDeadline time.Time
			var gotLookup ports.DomainEventReferenceLookup
			refReader := &mockEventReferenceReader{
				agents:         agents,
				permissionSets: map[id.PermissionSetID]*storage.PermissionSet{ps.ID: ps},
				services:       services,
				err:            tc.readErr,
				waitForTimeout: tc.readTimeout,
				onRead: func(lookupCtx context.Context, lookup ports.DomainEventReferenceLookup) error {
					calls++
					gotLookup = lookup
					assert.Equal(t, "trace-context", lookupCtx.Value(ctxValueKey{}), "reference lookup must preserve context values")
					deadline, ok := lookupCtx.Deadline()
					assert.True(t, ok, "reference lookup must have a deadline")
					lookupDeadline = deadline
					return lookupCtx.Err()
				},
			}
			service := newTestService(nil, nil, grantRepo, grants, nil, nil, refreshRepo, nil, slog.New(capture)).
				WithEventReferenceReader(refReader)
			if tc.capabilityErr != nil {
				service.WithCapabilities(failingResolver{err: tc.capabilityErr})
			}
			before := time.Now()
			err := service.RevokeConsentForPrincipal(ctx, grant.Principal, grant.AgentID)
			after := time.Now()
			require.ErrorIs(t, err, tc.wantErr)
			if !tc.wantEvent {
				assert.Zero(t, calls)
				assert.Empty(t, capture.records)
				return
			}
			require.Equal(t, 1, calls, "all revocation references must be read in one storage call")
			assert.Equal(t, []id.AgentID{grant.AgentID}, gotLookup.AgentIDs)
			assert.Equal(t, []id.PermissionSetID{entry.PermissionSetID}, gotLookup.PermissionSetIDs)
			if tc.capabilityErr != nil {
				assert.Empty(t, gotLookup.ServiceIDs, "services of unresolved capabilities are omitted")
			} else {
				assert.Equal(t, []id.ServiceID{provider.ID}, gotLookup.ServiceIDs)
			}
			assert.False(t, lookupDeadline.Before(before.Add(referenceReadTimeout)), "deadline must be at least referenceReadTimeout after start")
			assert.False(t, lookupDeadline.After(after.Add(referenceReadTimeout)), "deadline must be at most referenceReadTimeout after return")
			require.NotNil(t, grants.deleted)
			assert.NotContains(t, grants.grants, grant.ID)
			var wantReferences []any
			if tc.readErr == nil && !tc.readTimeout {
				if !tc.missingAgent {
					wantReferences = append(wantReferences, map[string]any{"type": "agent", "id": agent.ID.String(), "display_name": "Travel Assistant"})
				}
				wantReferences = append(wantReferences, map[string]any{"type": "permission_set", "id": ps.ID.String(), "display_name": "Calendar read"})
				if !tc.missingService && tc.capabilityErr == nil {
					wantReferences = append(wantReferences, map[string]any{"type": "service", "id": provider.ID.String(), "display_name": "Work Calendar"})
				}
			}
			agent.DisplayName = "Renamed Assistant"
			ps.Name = "Renamed permission set"
			delete(services, provider.ID)
			mutateDeletedGrant(grants.deleted, validUntil)
			attributes := capturedRevocationAudit(t, ctx, capture, tc.wantErrorKind)
			assertRevokedGrantSnapshot(t, attributes, grant, tc.cleanupErr != nil)
			if len(wantReferences) == 0 {
				assert.NotContains(t, attributes, "references")
			} else {
				assert.Equal(t, wantReferences, attributes["references"])
			}
			assert.NotContains(t, attributes, "references_truncated")
			recordCount := len(capture.records)
			require.ErrorIs(t, service.RevokeConsentForPrincipal(ctx, grant.Principal, grant.AgentID), ErrGrantNotFound)
			assert.Len(t, capture.records, recordCount, "an unchanged retry must emit no event")
		})
	}
}

func mutateDeletedGrant(grant *storage.UserGrant, validUntil time.Time) {
	grant.ID = id.NewGrantID()
	grant.Principal = id.NewPrincipal("different-owner")
	grant.AgentID = id.NewAgentID()
	*grant.ValidUntil = validUntil.Add(time.Hour)
	grant.UpdatedAt = time.Now()
	grant.GrantedPermissionSets[0].PermissionSetID = id.NewPermissionSetID()
	grant.GrantedPermissionSets[0].GrantedCapabilityIDs[0] = id.NewCapabilityID()
}

type failingResolver struct{ err error }

func (r failingResolver) GetByIDs(context.Context, []id.CapabilityID) ([]storage.Capability, error) {
	return nil, r.err
}

func TestConsentRevocationSkipsReferencesWithoutInfoSink(t *testing.T) {
	grant := &storage.UserGrant{ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: id.NewPrincipal("resource-owner"), AgentID: id.NewAgentID()}
	grants := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grant.ID: grant}}}
	cleanupErr := errors.New("refresh cleanup unavailable")
	refreshRepo := &mockConsentRefreshRepo{err: cleanupErr}
	logger := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn})}
	var calls int
	refReader := &mockEventReferenceReader{
		err: errors.New("unexpected reference read"),
		onRead: func(context.Context, ports.DomainEventReferenceLookup) error {
			calls++
			return nil
		},
	}
	service := NewService(nil, nil, grants, grants, nil, nil, refreshRepo, nil, slog.New(logger)).
		WithEventReferenceReader(refReader)
	require.ErrorIs(t, service.RevokeConsentForPrincipal(t.Context(), grant.Principal, grant.AgentID), cleanupErr)
	assert.NotContains(t, grants.grants, grant.ID)
	assert.Zero(t, calls, "disabled Info sink must skip reference reads")
	assert.Empty(t, logger.records, "an attempted reference read would emit a warning")
}

type postCommitCancelGrantRepo struct {
	ports.UserGrantRepository
	cancel context.CancelFunc
}

func (r postCommitCancelGrantRepo) DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	grant, err := r.UserGrantRepository.DeleteByPrincipalAndAgentID(ctx, principal, agentID)
	if err == nil {
		r.cancel()
	}
	return grant, err
}

type mockEventReferenceReader struct {
	agents         map[id.AgentID]*storage.Agent
	permissionSets map[id.PermissionSetID]*storage.PermissionSet
	services       map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	err            error
	waitForTimeout bool
	onRead         func(context.Context, ports.DomainEventReferenceLookup) error
}

func (r *mockEventReferenceReader) GetReferences(ctx context.Context, lookup ports.DomainEventReferenceLookup) ([]domainevent.Reference, error) {
	if r.onRead != nil {
		if err := r.onRead(ctx, lookup); err != nil {
			return nil, err
		}
	}
	if r.waitForTimeout {
		watchdog := time.NewTimer(time.Second)
		defer watchdog.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-watchdog.C:
			return nil, errors.New("reference lookup did not reach its deadline")
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	var refs []domainevent.Reference
	for _, agentID := range lookup.AgentIDs {
		if agent, ok := r.agents[agentID]; ok {
			refs = append(refs, domainevent.AgentReference(agent.ID, agent.DisplayName))
		}
	}
	for _, psID := range lookup.PermissionSetIDs {
		if ps, ok := r.permissionSets[psID]; ok {
			refs = append(refs, domainevent.PermissionSetReference(ps.ID, ps.Name))
		}
	}
	for _, serviceID := range lookup.ServiceIDs {
		if service, ok := r.services[serviceID]; ok {
			refs = append(refs, domainevent.ServiceReference(service.ID, service.DisplayName))
		}
	}
	return refs, nil
}

func capturedRevocationAudit(t *testing.T, wantCtx context.Context, capture *grantAuditLogHandler, errorKind string) map[string]any {
	t.Helper()
	var event map[string]any
	var warnings []map[string]any
	for i, record := range capture.JSONRecords(t) {
		switch {
		case record["level"] == "WARN":
			warnings = append(warnings, record)
		case record["grant_id"] != nil:
			require.Nil(t, event, "the deletion emits one audit record")
			event = record
			assert.Equal(t, "consent.grant.revoked", record["event"])
			audit := capture.records[i]
			assert.Equal(t, slog.LevelInfo, audit.Level)
			assert.Same(t, wantCtx, capture.contexts[i])
			audit.Attrs(func(attr slog.Attr) bool {
				if attr.Key == "event" {
					assert.Equal(t, GrantRevoked, attr.Value.Any(), "the event must retain its typed definition")
				}
				return true
			})
		}
	}
	if errorKind == "" {
		assert.Empty(t, warnings)
	} else {
		require.Len(t, warnings, 1)
		assert.Equal(t, errorKind, warnings[0]["error_kind"])
		assert.NotContains(t, warnings[0], "error")
		assert.NotContains(t, warnings[0], "event")
	}
	require.NotNil(t, event)
	return event
}

func assertRevokedGrantSnapshot(t *testing.T, attributes map[string]any, grant *storage.UserGrant, cleanupFailed bool) {
	t.Helper()
	assert.Equal(t, grant.Principal.String(), attributes["principal"])
	assert.Equal(t, grant.ID.String(), attributes["grant_id"])
	assert.Equal(t, grant.AgentID.String(), attributes["agent_id"])
	assert.Equal(t, grant.ValidUntil.Format(time.RFC3339Nano), attributes["valid_until"])
	assert.Equal(t, grant.UpdatedAt.Format(time.RFC3339Nano), attributes["updated_at"])
	assert.Equal(t, grantAuditEntriesJSON(t, grant.GrantedPermissionSets), attributes["granted_permission_sets"])
	require.IsType(t, "", attributes["revoked_at"])
	revokedAt, err := time.Parse(time.RFC3339Nano, attributes["revoked_at"].(string))
	require.NoError(t, err)
	assert.Equal(t, revokedAt.UTC().Format(time.RFC3339Nano), attributes["revoked_at"])
	if cleanupFailed {
		assert.Equal(t, "failed", attributes["refresh_cleanup"])
		keys := make([]string, 0, len(attributes))
		for key := range attributes {
			keys = append(keys, key)
		}
		assert.ElementsMatch(t, []string{"time", "level", "msg", "event", "principal", "agent_id", "grant_id", "valid_until", "updated_at", "granted_permission_sets", "revoked_at", "references", "refresh_cleanup"}, keys)
	} else {
		assert.NotContains(t, attributes, "refresh_cleanup")
	}
}

// The revocation record of an intent grant references the services the intent resolved to, as
// an explicit grant of the same capabilities does.
func TestConsentRevocationReferencesServicesOfIntentEntries(t *testing.T) {
	psID, serviceID := id.NewPermissionSetID(), id.NewServiceID()
	set := testCapabilities.Set(psID, "Calendar", capabilitytest.ServiceScope{ServiceID: serviceID, RequirementType: storage.RequirementTypeOptional})
	agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Travel Assistant", Description: "d", ConsentGranularity: storage.ConsentGranularityCapabilities,
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: psID, RequirementType: storage.RequirementTypeMandatory}}}
	grant := &storage.UserGrant{ID: id.NewGrantID(), Principal: id.NewPrincipal("resource-owner"), AgentID: agent.ID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: psID, Intent: storage.GrantIntentFull}}}
	grants := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grant.ID: grant}}}
	var gotLookup ports.DomainEventReferenceLookup
	refReader := &mockEventReferenceReader{onRead: func(_ context.Context, lookup ports.DomainEventReferenceLookup) error {
		gotLookup = lookup
		return nil
	}}
	service := newTestService(&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agent.ID: agent}}, nil, grants, grants, nil, nil, &mockConsentRefreshRepo{},
		&mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{psID: set}},
		slog.New(&grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, nil)})).WithEventReferenceReader(refReader)

	require.NoError(t, service.RevokeConsentForPrincipal(t.Context(), grant.Principal, grant.AgentID))
	assert.Equal(t, []id.ServiceID{serviceID}, gotLookup.ServiceIDs)
}
