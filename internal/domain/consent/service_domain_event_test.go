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
		name           string
		grantExists    bool
		deleteErr      error
		cleanupErr     error
		wantErr        error
		wantEvent      bool
		agentReadErr   error
		missingAgent   bool
		missingService bool
		serviceReadErr error
		wantErrorKind  string
	}{
		{name: "success", grantExists: true, wantEvent: true},
		{name: "cleanup failure", grantExists: true, cleanupErr: failure, wantErr: failure, wantEvent: true},
		{name: "missing agent", grantExists: true, wantEvent: true, missingAgent: true},
		{name: "missing service", grantExists: true, wantEvent: true, missingService: true},
		{name: "agent lookup failure", grantExists: true, wantEvent: true, agentReadErr: storage.NewStorageError("GetAgentsByIDs", storage.ErrorKindConnection, failure, "lookup failed"), wantErrorKind: "connection"},
		{name: "service lookup timeout", grantExists: true, wantEvent: true, serviceReadErr: context.DeadlineExceeded, wantErrorKind: "timeout"},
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
			psService := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{ps.ID: ps}}
			providerRepo := &mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}, err: tc.serviceReadErr}
			if !tc.missingService {
				providerRepo.services[provider.ID] = provider
			}
			service := NewService(agentRepo, newTestProviderService(providerRepo), grants, nil, refreshRepo, psService, slog.New(capture))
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
			wantReferences = append(wantReferences, map[string]any{"type": "permission_set", "id": ps.ID.String(), "display_name": "Calendar read"})
			if !tc.missingService && tc.serviceReadErr == nil {
				wantReferences = append(wantReferences, map[string]any{"type": "service", "id": provider.ID.String(), "display_name": "Work Calendar"})
			}
			agent.DisplayName = "Renamed Assistant"
			ps.Name = "Renamed permission set"
			delete(providerRepo.services, provider.ID)
			grants.deleted.ID = id.NewGrantID()
			grants.deleted.Principal = id.NewPrincipal("different-owner")
			grants.deleted.AgentID = id.NewAgentID()
			*grants.deleted.ValidUntil = validUntil.Add(time.Hour)
			grants.deleted.UpdatedAt = time.Now()
			grants.deleted.GrantedPermissionSets[0].PermissionSetID = id.NewPermissionSetID()
			grants.deleted.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
			attributes := capturedRevocationAudit(t, capture, tc.wantErrorKind)
			assertRevokedGrantSnapshot(t, attributes, grant, tc.cleanupErr != nil)
			assert.Equal(t, wantReferences, attributes["references"])
			assert.NotContains(t, attributes, "references_truncated")
			recordCount := len(capture.records)
			require.ErrorIs(t, service.RevokeConsentForPrincipal(ctx, grant.Principal, grant.AgentID), ErrGrantNotFound)
			assert.Len(t, capture.records, recordCount, "an unchanged retry must emit no event")
		})
	}
}

func capturedRevocationAudit(t *testing.T, capture *grantAuditLogHandler, errorKind string) map[string]any {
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
		assert.NotContains(t, attributes, "row_count")
	} else {
		assert.NotContains(t, attributes, "refresh_cleanup")
	}
}
