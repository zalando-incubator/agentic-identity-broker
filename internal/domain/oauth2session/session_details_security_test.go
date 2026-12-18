package oauth2session_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

func TestGetSessionWithAgentsSecurity_PrincipalIsolation(t *testing.T) {
	ctx := context.Background()
	service, providerRepo, sessionRepo, grantRepo, agentRepo, _ := setupServiceWithConfig(t, nil)
	principalA := id.Principal("principal-a@example.com")
	principalB := id.Principal("principal-b@example.com")
	serviceID := id.NewServiceID()
	permissionSetAID := id.NewPermissionSetID()
	permissionSetBID := id.NewPermissionSetID()
	now := time.Now()
	provider := createTestService(serviceID)
	provider.Secret = model.NewEncryptedSecret([]byte("opaque-credential"))
	require.NoError(t, providerRepo.Create(ctx, provider))

	for _, session := range []*storage.UserSession{
		{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principalA, ServiceID: serviceID, EncryptedAccessToken: []byte("token-a"), TokenType: "Bearer", InitiatedAt: now, CreatedAt: now},
		{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principalB, ServiceID: serviceID, EncryptedAccessToken: []byte("token-b"), TokenType: "Bearer", InitiatedAt: now, CreatedAt: now},
	} {
		require.NoError(t, sessionRepo.Create(ctx, session))
	}

	agentA := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ID:                 id.NewAgentID(),
		DisplayName:        "Agent A",
		Description:        "Principal A agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: permissionSetAID,
			RequirementType: storage.RequirementTypeMandatory,
		}},
	}
	agentB := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ID:                 id.NewAgentID(),
		DisplayName:        "Agent B",
		Description:        "Principal B agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: permissionSetBID,
			RequirementType: storage.RequirementTypeMandatory,
		}},
	}
	require.NoError(t, agentRepo.Create(ctx, agentA))
	require.NoError(t, agentRepo.Create(ctx, agentB))

	catalog := capabilitytest.New()
	catalog.Entries(permissionSetAID, capabilitytest.ServiceScope{ServiceID: serviceID})
	catalog.Entries(permissionSetBID, capabilitytest.ServiceScope{ServiceID: serviceID})
	wireGrantCapabilities(t, service, catalog)
	for _, grant := range []*storage.UserGrant{
		{PrincipalKind: id.PrincipalKindHuman, Principal: principalA, AgentID: agentA.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(permissionSetAID, serviceID)}},
		{PrincipalKind: id.PrincipalKindHuman, Principal: principalB, AgentID: agentB.ID, GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(permissionSetBID, serviceID)}},
	} {
		require.NoError(t, grantRepo.Create(ctx, grant))
	}

	details, err := service.GetSessionWithAgents(ctx, principalA, serviceID)
	require.NoError(t, err)
	require.Len(t, details.DependentAgents, 1)
	assert.Equal(t, agentA.ID, details.DependentAgents[0].ID)
	assert.Equal(t, agentA.DisplayName, details.DependentAgents[0].DisplayName)
	assert.NotEqual(t, agentB.ID, details.DependentAgents[0].ID)
	assert.NotEqual(t, agentB.DisplayName, details.DependentAgents[0].DisplayName)
}
