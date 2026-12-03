package consent

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsentRevocationDomainEvent(t *testing.T) {
	failure := errors.New("storage unavailable")
	for _, tc := range []struct {
		name                 string
		grantExists          bool
		deleteErr            error
		cleanupErr           error
		wantErr              error
		wantEvent            bool
		agentReadErr         error
		missingAgent         bool
		missingService       bool
		permissionSetReadErr error
		serviceReadTimeout   bool
		wantReferenceType    string
		wantErrorKind        string
	}{
		{name: "success", grantExists: true, wantEvent: true},
		{name: "cleanup failure", grantExists: true, cleanupErr: failure, wantErr: failure, wantEvent: true},
		{name: "missing agent", grantExists: true, wantEvent: true, missingAgent: true},
		{name: "missing service", grantExists: true, wantEvent: true, missingService: true},
		{name: "agent lookup failure", grantExists: true, wantEvent: true, agentReadErr: storage.NewStorageError("GetAgentsByIDs", storage.ErrorKindConnection, failure, "lookup failed"), wantErrorKind: "connection", wantReferenceType: "agent"},
		{name: "permission-set lookup failure", grantExists: true, wantEvent: true, permissionSetReadErr: failure, wantErrorKind: "unknown", wantReferenceType: "permission_set"},
		{name: "service lookup timeout", grantExists: true, wantEvent: true, serviceReadTimeout: true, wantErrorKind: "timeout", wantReferenceType: "service"},
		{name: "delete failure", grantExists: true, deleteErr: failure, wantErr: failure},
		{name: "not found", wantErr: ErrGrantNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			grants := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}}
			validUntil := time.Now().Add(time.Hour).UTC()
			grant := &storage.UserGrant{
				ID: id.NewGrantID(), Principal: id.NewPrincipal("resource-owner"), AgentID: id.NewAgentID(),
				ValidUntil: &validUntil, UpdatedAt: validUntil.Add(-time.Hour),
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()},
				}},
			}
			if tc.grantExists {
				grants.grants[grant.ID] = grant
			}
			grants.err = tc.deleteErr
			refreshRepo := &mockConsentRefreshRepo{err: tc.cleanupErr}
			capture := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, nil)}
			entry := grant.GrantedPermissionSets[0]
			agent := &storage.Agent{ID: grant.AgentID, DisplayName: "Travel Assistant", Description: "agent description must not enter references"}
			ps := &storage.PermissionSet{ID: entry.PermissionSetID, Name: "Calendar read"}
			provider := &model.ThirdpartyOAuth2ProviderEntity{ID: entry.IncludedServiceIDs[0], DisplayName: "Work Calendar"}
			agentRepo := &mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agent.ID: agent}, err: tc.agentReadErr}
			if tc.missingAgent {
				delete(agentRepo.agents, agent.ID)
			}
			psService := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{ps.ID: ps}, err: tc.permissionSetReadErr}
			providerRepo := &mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}
			if !tc.missingService {
				providerRepo.services[provider.ID] = provider
			}
			providerService := newTestProviderService(providerRepo)
			if tc.serviceReadTimeout {
				providerService = newTestProviderService(deadlineServiceRepo{providerRepo})
			}
			service := NewService(agentRepo, providerService, grants, nil, refreshRepo, psService, slog.New(capture))
			err := service.RevokeConsentForPrincipal(ctx, grant.Principal, grant.AgentID)
			require.ErrorIs(t, err, tc.wantErr)
			if !tc.wantEvent {
				assert.Empty(t, capture.records)
				return
			}
			require.NotNil(t, grants.deleted)
			assert.NotContains(t, grants.grants, grant.ID)
			var wantReferences []any
			if !tc.missingAgent && tc.agentReadErr == nil {
				wantReferences = append(wantReferences, map[string]any{"type": "agent", "id": agent.ID.String(), "display_name": "Travel Assistant"})
			}
			if tc.permissionSetReadErr == nil {
				wantReferences = append(wantReferences, map[string]any{"type": "permission_set", "id": ps.ID.String(), "display_name": "Calendar read"})
			}
			if !tc.missingService && !tc.serviceReadTimeout {
				wantReferences = append(wantReferences, map[string]any{"type": "service", "id": provider.ID.String(), "display_name": "Work Calendar"})
			}
			agent.DisplayName = "Renamed Assistant"
			ps.Name = "Renamed permission set"
			delete(providerRepo.services, provider.ID)
			mutateDeletedGrant(grants.deleted, validUntil)
			attributes := capturedRevocationAudit(t, capture, tc.wantErrorKind, tc.wantReferenceType)
			assertRevokedGrantSnapshot(t, attributes, grant, tc.cleanupErr != nil)
			assert.Equal(t, wantReferences, attributes["references"])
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
	grant.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
}

func TestConsentRevocationSkipsReferencesWithoutInfoSink(t *testing.T) {
	grant := &storage.UserGrant{ID: id.NewGrantID(), Principal: id.NewPrincipal("resource-owner"), AgentID: id.NewAgentID()}
	grants := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grant.ID: grant}}}
	cleanupErr := errors.New("refresh cleanup unavailable")
	refreshRepo := &mockConsentRefreshRepo{err: cleanupErr}
	logger := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn})}
	service := NewService(&mockAgentRepo{err: errors.New("unexpected reference read")}, newTestProviderService(&mockServiceRepo{}), grants, nil, refreshRepo, &mockPermissionSetService{}, slog.New(logger))
	require.ErrorIs(t, service.RevokeConsentForPrincipal(t.Context(), grant.Principal, grant.AgentID), cleanupErr)
	assert.NotContains(t, grants.grants, grant.ID)
	assert.Empty(t, logger.records, "an attempted reference read would emit a warning")
}

type deadlineServiceRepo struct{ *mockServiceRepo }

func (deadlineServiceRepo) GetByIDs(ctx context.Context, _ []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	watchdog := time.NewTimer(time.Second)
	defer watchdog.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-watchdog.C:
		return nil, errors.New("reference lookup did not reach its deadline")
	}
}

func capturedRevocationAudit(t *testing.T, capture *grantAuditLogHandler, errorKind, referenceType string) map[string]any {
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
			assert.Same(t, t.Context(), capture.contexts[i])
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
		assert.Equal(t, referenceType, warnings[0]["reference_type"])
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
