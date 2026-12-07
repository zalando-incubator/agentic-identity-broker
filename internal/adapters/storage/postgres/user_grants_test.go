//go:build integration
// +build integration

package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testGrantNotFound = id.MustParseGrantID("99000000-0000-0000-0000-000000000001")
	testAgentNotFound = id.MustParseAgentID("99000000-0000-0000-0000-000000000001")
)

// setupUserGrantTestDB creates a test database with migrations applied.
func setupUserGrantTestDB(t *testing.T) (*Adapter, *AgentRepository, *UserGrantRepository, func()) {
	t.Helper()

	adapter, cleanup := setupAgentTestDB(t)
	return adapter, NewAgentRepository(adapter), NewUserGrantRepository(adapter), cleanup
}

func createUserGrantTestAgent(t *testing.T, agentRepo *AgentRepository, label string) *storage.Agent {
	t.Helper()

	now := time.Now().UTC()
	agent := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ClientID:           ptr.To(id.ClientID("grant-agent-" + label + "-" + id.NewAgentID().String()[:8])),
		DisplayName:        "Grant Test Agent " + label,
		Description:        "Test description",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	attachTestPermissionSet(t, agentRepo.adapter, agent)
	require.NoError(t, agentRepo.Create(context.Background(), agent))
	return agent
}

// newGrantedPermissionSetEntry seeds a permission set and returns a grant entry for it. Without
// serviceIDs the entry holds one capability ID that no definition backs; with serviceIDs it
// holds one stored capability per service, creating services that do not exist yet.
func newGrantedPermissionSetEntry(t *testing.T, adapter *Adapter, serviceIDs ...id.ServiceID) storage.GrantedPermissionSetEntry {
	t.Helper()

	psID := id.NewPermissionSetID()
	seedPermissionSet(t, adapter, psID)
	if len(serviceIDs) == 0 {
		return storage.GrantedPermissionSetEntry{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()}}
	}
	group := &storage.CapabilityGroup{Name: "Grant group " + psID.String(), Description: "Grant test capabilities"}
	for _, serviceID := range serviceIDs {
		ensureTestService(t, adapter, serviceID)
		group.Capabilities = append(group.Capabilities, storage.Capability{
			CanonicalID: "grant-" + psID.String() + "-" + serviceID.String(), Name: "Grant capability", Description: "Grant test capability",
			ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceID, Scopes: []string{"read"}}},
		})
	}
	require.NoError(t, NewCapabilityRepository(adapter).Create(context.Background(), group))
	granted := make([]id.CapabilityID, len(group.Capabilities))
	for i, capability := range group.Capabilities {
		granted[i] = capability.ID
	}
	return storage.GrantedPermissionSetEntry{PermissionSetID: psID, GrantedCapabilityIDs: granted}
}

func ensureTestService(t *testing.T, adapter *Adapter, serviceID id.ServiceID) {
	t.Helper()
	var exists bool
	require.NoError(t, adapter.db.QueryRowContext(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM thirdparty_oauth2_services WHERE id = $1)`, serviceID).Scan(&exists))
	if !exists {
		insertTestService(t, adapter, serviceID)
	}
}

func newUserGrant(principal id.Principal, agentID id.AgentID, entries ...storage.GrantedPermissionSetEntry) *storage.UserGrant {
	now := time.Now().UTC()
	return &storage.UserGrant{
		Principal:             principal,
		AgentID:               agentID,
		GrantedPermissionSets: append([]storage.GrantedPermissionSetEntry(nil), entries...),
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

func TestUserGrantRepository(t *testing.T) {
	adapter, agentRepo, grantRepo, cleanup := setupUserGrantTestDB(t)
	defer cleanup()

	ctx := context.Background()

	t.Run("Create", func(t *testing.T) {
		t.Run("successful creation", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "create-success")
			grant := newUserGrant(id.Principal("user@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))
			validUntil := time.Now().Add(24 * time.Hour)
			grant.ValidUntil = &validUntil

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)
			assert.NotEmpty(t, grant.ID)

			retrieved, err := grantRepo.Get(ctx, grant.ID)
			require.NoError(t, err)
			assert.Equal(t, grant.Principal, retrieved.Principal)
			assert.Equal(t, grant.AgentID, retrieved.AgentID)
			assert.Len(t, retrieved.GrantedPermissionSets, 1)
		})

		t.Run("upsert semantics", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "create-upsert")
			principal := id.Principal("user2@example.com")
			validUntil1 := time.Now().Add(24 * time.Hour)
			grant1 := newUserGrant(principal, agent.ID, newGrantedPermissionSetEntry(t, adapter))
			grant1.ValidUntil = &validUntil1

			err := grantRepo.Create(ctx, grant1)
			require.NoError(t, err)
			firstID := grant1.ID

			validUntil2 := time.Now().Add(48 * time.Hour)
			grant2 := newUserGrant(principal, agent.ID, newGrantedPermissionSetEntry(t, adapter))
			grant2.ValidUntil = &validUntil2

			err = grantRepo.Create(ctx, grant2)
			require.NoError(t, err)

			grants, err := grantRepo.ListByPrincipalAndAgent(ctx, principal, agent.ID)
			require.NoError(t, err)
			assert.Len(t, grants, 1)
			assert.Len(t, grants[0].GrantedPermissionSets, 1)
			assert.Equal(t, grant2.GrantedPermissionSets[0].PermissionSetID, grants[0].GrantedPermissionSets[0].PermissionSetID)
			assert.Equal(t, firstID, grants[0].ID)
		})
	})

	t.Run("Get", func(t *testing.T) {
		t.Run("get non-existent grant", func(t *testing.T) {
			_, err := grantRepo.Get(ctx, testGrantNotFound)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("get existing grant", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "get-existing")
			grant := newUserGrant(id.Principal("user-get@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			retrieved, err := grantRepo.Get(ctx, grant.ID)
			require.NoError(t, err)
			assert.Equal(t, grant.ID, retrieved.ID)
			assert.Equal(t, grant.Principal, retrieved.Principal)
		})
	})

	t.Run("Update", func(t *testing.T) {
		t.Run("update existing grant", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "update-existing")
			grant := newUserGrant(id.Principal("user-update@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			validUntil := time.Now().Add(48 * time.Hour)
			grant.ValidUntil = &validUntil
			grant.GrantedPermissionSets = []storage.GrantedPermissionSetEntry{newGrantedPermissionSetEntry(t, adapter)}
			grant.UpdatedAt = time.Now().UTC()

			err = grantRepo.Update(ctx, grant)
			require.NoError(t, err)

			retrieved, err := grantRepo.Get(ctx, grant.ID)
			require.NoError(t, err)
			assert.NotNil(t, retrieved.ValidUntil)
			assert.Len(t, retrieved.GrantedPermissionSets, 1)
			assert.Equal(t, grant.GrantedPermissionSets[0].PermissionSetID, retrieved.GrantedPermissionSets[0].PermissionSetID)
		})

		t.Run("update non-existent grant returns NotFound before PS conflict", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "update-missing")
			grant := newUserGrant(id.Principal("user-update-missing@example.com"), agent.ID, storage.GrantedPermissionSetEntry{
				PermissionSetID:      id.NewPermissionSetID(),
				GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()},
			})
			grant.ID = testGrantNotFound

			err := grantRepo.Update(ctx, grant)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})
	})

	t.Run("Delete", func(t *testing.T) {
		t.Run("delete existing grant", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "delete-existing")
			grant := newUserGrant(id.Principal("user-delete@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			err = grantRepo.Delete(ctx, grant.ID)
			require.NoError(t, err)

			_, err = grantRepo.Get(ctx, grant.ID)
			require.Error(t, err)
		})

		t.Run("delete non-existent grant is idempotent", func(t *testing.T) {
			err := grantRepo.Delete(ctx, testGrantNotFound)
			require.NoError(t, err)
		})
	})

	t.Run("ListByPrincipalAndAgent", func(t *testing.T) {
		t.Run("list when no grants exist", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "list-empty")
			principal := id.Principal("list-empty@example.com")

			grants, err := grantRepo.ListByPrincipalAndAgent(ctx, principal, agent.ID)
			require.NoError(t, err)
			assert.Empty(t, grants)
		})

		t.Run("list existing grants", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "list-existing")
			principal := id.Principal("list-existing@example.com")
			grant := newUserGrant(principal, agent.ID, newGrantedPermissionSetEntry(t, adapter))

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			grants, err := grantRepo.ListByPrincipalAndAgent(ctx, principal, agent.ID)
			require.NoError(t, err)
			assert.Len(t, grants, 1)
			assert.Equal(t, grant.ID, grants[0].ID)
		})

		t.Run("includes expired grants", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "list-expired")
			principal := id.Principal("user-expired@example.com")
			pastTime := time.Now().Add(-time.Hour).UTC()
			expiredGrantID := id.NewGrantID()
			expiredPSID := id.NewPermissionSetID()
			grantedPS := fmt.Sprintf(`[{"permission_set_id":"%s","granted_capability_ids":["%s"]}]`, expiredPSID.String(), id.NewCapabilityID())

			_, err := adapter.db.ExecContext(ctx,
				`INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
				 VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)`,
				expiredGrantID.String(), string(principal), agent.ID.String(),
				pastTime, grantedPS, pastTime, pastTime,
			)
			require.NoError(t, err)

			grants, err := grantRepo.ListByPrincipalAndAgent(ctx, principal, agent.ID)
			require.NoError(t, err)
			assert.Len(t, grants, 1)
		})
	})

	t.Run("FindByPrincipalAndAgent", func(t *testing.T) {
		t.Run("find when no grant exists", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "find-empty")
			principal := id.Principal("find-empty@example.com")

			_, err := grantRepo.FindByPrincipalAndAgent(ctx, principal, agent.ID)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("find existing grant", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "find-existing")
			principal := id.Principal("find-existing@example.com")
			grant := newUserGrant(principal, agent.ID, newGrantedPermissionSetEntry(t, adapter))

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			found, err := grantRepo.FindByPrincipalAndAgent(ctx, principal, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, grant.ID, found.ID)
		})
	})

	t.Run("DeleteByAgent", func(t *testing.T) {
		t.Run("cascade delete all grants for agent", func(t *testing.T) {
			agent1 := createUserGrantTestAgent(t, agentRepo, "delete-agent-a")
			agent2 := createUserGrantTestAgent(t, agentRepo, "delete-agent-b")

			grant1 := newUserGrant(id.Principal("delete-agent-user1@example.com"), agent1.ID, newGrantedPermissionSetEntry(t, adapter))
			grant2 := newUserGrant(id.Principal("delete-agent-user2@example.com"), agent1.ID, newGrantedPermissionSetEntry(t, adapter))
			grant3 := newUserGrant(id.Principal("delete-agent-user3@example.com"), agent2.ID, newGrantedPermissionSetEntry(t, adapter))

			require.NoError(t, grantRepo.Create(ctx, grant1))
			require.NoError(t, grantRepo.Create(ctx, grant2))
			require.NoError(t, grantRepo.Create(ctx, grant3))

			err := grantRepo.DeleteByAgent(ctx, agent1.ID)
			require.NoError(t, err)

			_, err = grantRepo.Get(ctx, grant1.ID)
			require.Error(t, err)
			_, err = grantRepo.Get(ctx, grant2.ID)
			require.Error(t, err)
			_, err = grantRepo.Get(ctx, grant3.ID)
			require.NoError(t, err)
		})

		t.Run("delete by non-existent agent is idempotent", func(t *testing.T) {
			err := grantRepo.DeleteByAgent(ctx, testAgentNotFound)
			require.NoError(t, err)
		})
	})

	t.Run("PermissionSetIDMarshaling", func(t *testing.T) {
		agent := createUserGrantTestAgent(t, agentRepo, "marshal")
		grant := newUserGrant(
			id.Principal("marshal-user@example.com"),
			agent.ID,
			newGrantedPermissionSetEntry(t, adapter),
			newGrantedPermissionSetEntry(t, adapter),
		)

		err := grantRepo.Create(ctx, grant)
		require.NoError(t, err)

		retrieved, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Len(t, retrieved.GrantedPermissionSets, 2)
	})

	t.Run("DeepCopy", func(t *testing.T) {
		agent := createUserGrantTestAgent(t, agentRepo, "deepcopy")
		grant := newUserGrant(id.Principal("deepcopy-user@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))

		err := grantRepo.Create(ctx, grant)
		require.NoError(t, err)

		retrieved, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		retrieved.GrantedPermissionSets = append(retrieved.GrantedPermissionSets, storage.GrantedPermissionSetEntry{
			PermissionSetID:      id.NewPermissionSetID(),
			GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()},
		})

		retrieved2, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Len(t, retrieved2.GrantedPermissionSets, 1)
	})

	t.Run("DeleteByPrincipalAndAgentID", func(t *testing.T) {
		t.Run("success deletes grant and cleans up indexes", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "delete-principal-success")
			principal := id.Principal("revoke-user@example.com")
			grant := newUserGrant(principal, agent.ID, newGrantedPermissionSetEntry(t, adapter))
			grant.ValidUntil = ptr.To(time.Now().UTC().Add(24 * time.Hour))

			err := grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			stored, err := grantRepo.Get(ctx, grant.ID)
			require.NoError(t, err)
			deleted, err := grantRepo.DeleteByPrincipalAndAgentID(ctx, principal, agent.ID)
			require.NoError(t, err)
			require.Equal(t, stored, deleted)
			deleted.GrantedPermissionSets[0].GrantedCapabilityIDs[0] = id.NewCapabilityID()
			*deleted.ValidUntil = deleted.ValidUntil.Add(time.Hour)
			assert.NotEqual(t, stored.GrantedPermissionSets, deleted.GrantedPermissionSets)
			assert.NotEqual(t, stored.ValidUntil, deleted.ValidUntil)
			absent, err := grantRepo.DeleteByPrincipalAndAgentID(ctx, principal, agent.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, absent)

			_, err = grantRepo.Get(ctx, grant.ID)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)

			_, err = grantRepo.FindByPrincipalAndAgent(ctx, principal, agent.ID)
			require.Error(t, err)
			storageErr, ok = err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("not found returns NotFound error", func(t *testing.T) {
			deleted, err := grantRepo.DeleteByPrincipalAndAgentID(ctx, id.Principal("no-grant@example.com"), testAgentNotFound)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, deleted)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("CountGrantsReferencingPermissionSet returns correct count", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "delete-principal-count")
			psID := id.NewPermissionSetID()
			otherPSID := id.NewPermissionSetID()
			seedPermissionSet(t, adapter, psID)

			count, err := grantRepo.CountGrantsReferencingPermissionSet(ctx, psID)
			require.NoError(t, err)
			assert.Equal(t, 0, count)

			grant := &storage.UserGrant{
				Principal: id.Principal("ps-count-user@example.com"),
				AgentID:   agent.ID,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
					PermissionSetID:      psID,
					GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()},
				}},
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
			}
			err = grantRepo.Create(ctx, grant)
			require.NoError(t, err)

			count, err = grantRepo.CountGrantsReferencingPermissionSet(ctx, psID)
			require.NoError(t, err)
			assert.Equal(t, 1, count)

			count, err = grantRepo.CountGrantsReferencingPermissionSet(ctx, otherPSID)
			require.NoError(t, err)
			assert.Equal(t, 0, count)

			err = grantRepo.Delete(ctx, grant.ID)
			require.NoError(t, err)

			count, err = grantRepo.CountGrantsReferencingPermissionSet(ctx, psID)
			require.NoError(t, err)
			assert.Equal(t, 0, count)
		})

		t.Run("expired grant is excluded from count", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "delete-principal-expired")
			expiredPSID := id.NewPermissionSetID()
			pastTime := time.Now().Add(-time.Hour).UTC()
			expiredGrantID := id.NewGrantID()
			grantedPS := fmt.Sprintf(`[{"permission_set_id":"%s","granted_capability_ids":["%s"]}]`, expiredPSID.String(), id.NewCapabilityID())

			_, execErr := adapter.db.ExecContext(ctx,
				`INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
				 VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)`,
				expiredGrantID.String(), "expired-ps-user@example.com", agent.ID.String(),
				pastTime, grantedPS, pastTime, pastTime,
			)
			require.NoError(t, execErr)

			count, err := grantRepo.CountGrantsReferencingPermissionSet(ctx, expiredPSID)
			require.NoError(t, err)
			assert.Equal(t, 0, count, "expired grant must not be counted")
		})

		t.Run("future valid_until grant is included in count", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "delete-principal-future")
			futurePSID := id.NewPermissionSetID()
			futureTime := time.Now().Add(time.Hour).UTC()
			futureGrantID := id.NewGrantID()
			grantedPS := fmt.Sprintf(`[{"permission_set_id":"%s","granted_capability_ids":["%s"]}]`, futurePSID.String(), id.NewCapabilityID())
			now := time.Now().UTC()

			_, execErr := adapter.db.ExecContext(ctx,
				`INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
				 VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)`,
				futureGrantID.String(), "future-ps-user@example.com", agent.ID.String(),
				futureTime, grantedPS, now, now,
			)
			require.NoError(t, execErr)

			count, err := grantRepo.CountGrantsReferencingPermissionSet(ctx, futurePSID)
			require.NoError(t, err)
			assert.Equal(t, 1, count, "grant with future valid_until must be counted")
		})

		t.Run("cross-principal isolation only deletes the specified principal's grant", func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agentRepo, "delete-principal-isolation")
			principalA := id.Principal("isolation-user-a@example.com")
			principalB := id.Principal("isolation-user-b@example.com")
			grantA := newUserGrant(principalA, agent.ID, newGrantedPermissionSetEntry(t, adapter))
			grantB := newUserGrant(principalB, agent.ID, newGrantedPermissionSetEntry(t, adapter))

			err := grantRepo.Create(ctx, grantA)
			require.NoError(t, err)
			err = grantRepo.Create(ctx, grantB)
			require.NoError(t, err)

			deleted, err := grantRepo.DeleteByPrincipalAndAgentID(ctx, principalA, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, grantA.ID, deleted.ID)
			assert.Equal(t, principalA, deleted.Principal)

			_, err = grantRepo.FindByPrincipalAndAgent(ctx, principalA, agent.ID)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)

			found, err := grantRepo.FindByPrincipalAndAgent(ctx, principalB, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, grantB.ID, found.ID)
		})
	})

	t.Run("ListByPrincipalAndServiceID", func(t *testing.T) {
		principalA := id.Principal("list-principal-a@example.com")
		principalB := id.Principal("list-principal-b@example.com")
		targetServiceID := id.NewServiceID()
		nonTargetServiceID := id.NewServiceID()
		activeAgent := createUserGrantTestAgent(t, agentRepo, "list-active")
		otherPrincipalAgent := createUserGrantTestAgent(t, agentRepo, "list-other-principal")
		nonTargetAgent := createUserGrantTestAgent(t, agentRepo, "list-non-target")
		expiredAgent := createUserGrantTestAgent(t, agentRepo, "list-expired")

		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principalA, activeAgent.ID, newGrantedPermissionSetEntry(t, adapter, targetServiceID))))
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principalB, otherPrincipalAgent.ID, newGrantedPermissionSetEntry(t, adapter, targetServiceID))))
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principalA, nonTargetAgent.ID, newGrantedPermissionSetEntry(t, adapter, nonTargetServiceID))))

		expiredEntry := newGrantedPermissionSetEntry(t, adapter, targetServiceID)
		pastTime := time.Now().Add(-time.Hour).UTC()
		grantedPS := fmt.Sprintf(`[{"permission_set_id":"%s","granted_capability_ids":["%s"]}]`, expiredEntry.PermissionSetID, expiredEntry.GrantedCapabilityIDs[0])
		_, err := adapter.db.ExecContext(ctx,
			`INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)`,
			id.NewGrantID().String(), string(principalA), expiredAgent.ID.String(), pastTime, grantedPS, pastTime, pastTime,
		)
		require.NoError(t, err)

		agentIDs, err := grantRepo.ListByPrincipalAndServiceID(ctx, principalA, targetServiceID)
		require.NoError(t, err)
		assert.ElementsMatch(t, []id.AgentID{activeAgent.ID, expiredAgent.ID}, agentIDs)
		assert.NotContains(t, agentIDs, otherPrincipalAgent.ID)
		assert.NotContains(t, agentIDs, nonTargetAgent.ID)
	})

	t.Run("CountAgentsByPrincipalAndServiceID", func(t *testing.T) {
		principalA := id.Principal("count-principal-a@example.com")
		principalB := id.Principal("count-principal-b@example.com")
		targetServiceID := id.NewServiceID()
		nonTargetServiceID := id.NewServiceID()
		activeAgent := createUserGrantTestAgent(t, agentRepo, "count-active")
		otherPrincipalAgent := createUserGrantTestAgent(t, agentRepo, "count-other-principal")
		nonTargetAgent := createUserGrantTestAgent(t, agentRepo, "count-non-target")
		expiredAgent := createUserGrantTestAgent(t, agentRepo, "count-expired")

		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principalA, activeAgent.ID, newGrantedPermissionSetEntry(t, adapter, targetServiceID))))
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principalB, otherPrincipalAgent.ID, newGrantedPermissionSetEntry(t, adapter, targetServiceID))))
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principalA, nonTargetAgent.ID, newGrantedPermissionSetEntry(t, adapter, nonTargetServiceID))))

		expiredEntry := newGrantedPermissionSetEntry(t, adapter, targetServiceID)
		pastTime := time.Now().Add(-time.Hour).UTC()
		grantedPS := fmt.Sprintf(`[{"permission_set_id":"%s","granted_capability_ids":["%s"]}]`, expiredEntry.PermissionSetID, expiredEntry.GrantedCapabilityIDs[0])
		_, err := adapter.db.ExecContext(ctx,
			`INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)`,
			id.NewGrantID().String(), string(principalA), expiredAgent.ID.String(), pastTime, grantedPS, pastTime, pastTime,
		)
		require.NoError(t, err)

		count, err := grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principalA, targetServiceID)
		require.NoError(t, err)
		assert.Equal(t, 2, count)
	})
}

func TestUserGrantRepositoryCommittedMetadata(t *testing.T) {
	adapter, agentRepo, grantRepo, cleanup := setupUserGrantTestDB(t)
	defer cleanup()
	ctx := context.Background()
	precise := time.Now().UTC().Truncate(time.Second).Add(123456789 * time.Nanosecond)

	t.Run("create and upsert return stored metadata with defensive nullable validity", func(t *testing.T) {
		agent := createUserGrantTestAgent(t, agentRepo, "committed-create")
		grant := newUserGrant(id.Principal("committed-create@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))
		grant.ID = id.NewGrantID()
		grant.CreatedAt = precise
		grant.UpdatedAt = precise
		validUntil := precise.Add(24 * time.Hour)
		grant.ValidUntil = &validUntil
		require.NoError(t, grantRepo.Create(ctx, grant))
		stored, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Equal(t, stored, grant)
		assert.NotSame(t, &validUntil, grant.ValidUntil)
		validUntil = validUntil.Add(time.Hour)
		assert.Equal(t, stored.ValidUntil, grant.ValidUntil)

		candidate := newUserGrant(grant.Principal, agent.ID, newGrantedPermissionSetEntry(t, adapter))
		candidate.ID = id.NewGrantID()
		candidate.CreatedAt = precise.Add(time.Hour)
		candidate.UpdatedAt = precise.Add(2 * time.Hour)
		require.NoError(t, grantRepo.Create(ctx, candidate))
		upserted, err := grantRepo.Get(ctx, candidate.ID)
		require.NoError(t, err)
		assert.Equal(t, stored.ID, candidate.ID)
		assert.Equal(t, stored.CreatedAt, candidate.CreatedAt)
		assert.Equal(t, upserted, candidate)
		assert.Nil(t, candidate.ValidUntil)
	})

	t.Run("update returns persisted creation and rounded metadata", func(t *testing.T) {
		agent := createUserGrantTestAgent(t, agentRepo, "committed-update")
		grant := newUserGrant(id.Principal("committed-update@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))
		require.NoError(t, grantRepo.Create(ctx, grant))
		original, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		grant.CreatedAt = precise.Add(-time.Hour)
		grant.UpdatedAt = precise.Add(time.Minute)
		validUntil := precise.Add(48 * time.Hour)
		grant.ValidUntil = &validUntil
		require.NoError(t, grantRepo.Update(ctx, grant))
		stored, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Equal(t, original.CreatedAt, grant.CreatedAt)
		assert.Equal(t, stored, grant)
		assert.NotSame(t, &validUntil, grant.ValidUntil)
		validUntil = validUntil.Add(time.Hour)
		assert.Equal(t, stored.ValidUntil, grant.ValidUntil)

		grant.ValidUntil = nil
		grant.UpdatedAt = precise.Add(2 * time.Minute)
		require.NoError(t, grantRepo.Update(ctx, grant))
		stored, err = grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Equal(t, stored, grant)
		assert.Nil(t, grant.ValidUntil)
	})

	t.Run("concurrent candidates share one persisted identity and creation time", func(t *testing.T) {
		agent := createUserGrantTestAgent(t, agentRepo, "committed-concurrent")
		entry := newGrantedPermissionSetEntry(t, adapter)
		candidates := []*storage.UserGrant{
			newUserGrant(id.Principal("committed-concurrent@example.com"), agent.ID, entry),
			newUserGrant(id.Principal("committed-concurrent@example.com"), agent.ID, entry),
		}
		candidateIDs := []id.GrantID{id.NewGrantID(), id.NewGrantID()}
		start := make(chan struct{})
		results := make(chan error, len(candidates))
		for i, candidate := range candidates {
			candidate.ID = candidateIDs[i]
			candidate.CreatedAt = precise.Add(time.Duration(i) * time.Hour)
			candidate.UpdatedAt = candidate.CreatedAt
			go func() {
				<-start
				results <- grantRepo.Create(ctx, candidate)
			}()
		}
		close(start)
		for range candidates {
			require.NoError(t, <-results)
		}
		stored, err := grantRepo.FindByPrincipalAndAgent(ctx, candidates[0].Principal, agent.ID)
		require.NoError(t, err)
		winners := 0
		for i, candidate := range candidates {
			assert.Equal(t, stored.ID, candidate.ID)
			assert.Equal(t, stored.CreatedAt, candidate.CreatedAt)
			if candidate.ID == candidateIDs[i] {
				winners++
			}
		}
		assert.Equal(t, 1, winners)
		grants, err := grantRepo.ListByPrincipalAndAgent(ctx, stored.Principal, agent.ID)
		require.NoError(t, err)
		assert.Len(t, grants, 1)
	})
}

func TestUserGrantRepositoryConcurrentSnapshotDelete(t *testing.T) {
	adapter, agents, grants, cleanup := setupUserGrantTestDB(t)
	defer cleanup()
	ctx := context.Background()
	for _, indefinite := range []bool{false, true} {
		t.Run(fmt.Sprintf("indefinite=%t", indefinite), func(t *testing.T) {
			agent := createUserGrantTestAgent(t, agents, "concurrent-revoke")
			grant := newUserGrant(id.Principal("concurrent-revoke@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))
			if !indefinite {
				grant.ValidUntil = ptr.To(time.Now().UTC().Add(24 * time.Hour))
			}
			require.NoError(t, grants.Create(ctx, grant))
			stored, err := grants.Get(ctx, grant.ID)
			require.NoError(t, err)
			type result struct {
				grant *storage.UserGrant
				err   error
			}
			start := make(chan struct{})
			results := make(chan result, 2)
			for range 2 {
				go func() {
					<-start
					deleted, err := grants.DeleteByPrincipalAndAgentID(ctx, grant.Principal, agent.ID)
					results <- result{grant: deleted, err: err}
				}()
			}
			close(start)
			deletedCount := 0
			for range 2 {
				outcome := <-results
				if outcome.err == nil {
					deletedCount++
					assert.Equal(t, stored, outcome.grant)
				} else {
					assert.ErrorIs(t, outcome.err, ports.ErrNotFound)
					assert.Nil(t, outcome.grant)
				}
			}
			assert.Equal(t, 1, deletedCount)
			_, err = grants.Get(ctx, grant.ID)
			assert.ErrorIs(t, err, ports.ErrNotFound)
		})
	}
}

func TestUserGrantRepositoryNormalizesNonUTCTimestamps(t *testing.T) {
	adapter, agents, grants, cleanup := setupUserGrantTestDB(t)
	defer cleanup()

	ctx := context.Background()
	agent := createUserGrantTestAgent(t, agents, "non-utc-timestamps")
	grant := newUserGrant(id.Principal("non-utc@example.com"), agent.ID, newGrantedPermissionSetEntry(t, adapter))

	plusTwo := time.FixedZone("UTC+2", 2*3600)
	createdExpiry := time.Date(2030, 6, 15, 14, 30, 0, 0, plusTwo)
	grant.ValidUntil = &createdExpiry
	grant.CreatedAt = time.Date(2030, 6, 15, 13, 30, 0, 0, plusTwo)
	grant.UpdatedAt = grant.CreatedAt

	require.NoError(t, grants.Create(ctx, grant))
	stored, err := grants.Get(ctx, grant.ID)
	require.NoError(t, err)
	require.NotNil(t, stored.ValidUntil)
	assert.True(t, stored.ValidUntil.Equal(createdExpiry), "expected %v, got %v", createdExpiry.UTC(), stored.ValidUntil)

	minusFive := time.FixedZone("UTC-5", -5*3600)
	updatedExpiry := time.Date(2030, 6, 15, 8, 45, 0, 0, minusFive)
	stored.ValidUntil = &updatedExpiry
	stored.UpdatedAt = time.Date(2030, 6, 15, 7, 45, 0, 0, minusFive)

	require.NoError(t, grants.Update(ctx, stored))
	reloaded, err := grants.Get(ctx, stored.ID)
	require.NoError(t, err)
	require.NotNil(t, reloaded.ValidUntil)
	assert.True(t, reloaded.ValidUntil.Equal(updatedExpiry), "expected %v, got %v", updatedExpiry.UTC(), reloaded.ValidUntil)
}

func TestUserGrantRepositoryCapabilityReferences(t *testing.T) {
	adapter, agentRepo, grantRepo, cleanup := setupUserGrantTestDB(t)
	defer cleanup()
	ctx := context.Background()

	t.Run("granted capability IDs round-trip", func(t *testing.T) {
		agent := createUserGrantTestAgent(t, agentRepo, "capability-round-trip")
		entry := newGrantedPermissionSetEntry(t, adapter, id.NewServiceID(), id.NewServiceID())
		grant := newUserGrant(id.Principal("capability-round-trip@example.com"), agent.ID, entry)
		require.NoError(t, grantRepo.Create(ctx, grant))
		stored, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{entry}, stored.GrantedPermissionSets)
	})

	t.Run("service queries count an agent once when granted capabilities share a service", func(t *testing.T) {
		principal := id.Principal("capability-shared-service@example.com")
		serviceID := id.NewServiceID()
		ensureTestService(t, adapter, serviceID)
		psID := id.NewPermissionSetID()
		seedPermissionSet(t, adapter, psID)
		group := &storage.CapabilityGroup{Name: "Shared " + psID.String(), Description: "Two capabilities on one service", Capabilities: []storage.Capability{
			{CanonicalID: "shared-read-" + psID.String(), Name: "Read", Description: "Read", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceID, Scopes: []string{"read"}}}},
			{CanonicalID: "shared-write-" + psID.String(), Name: "Write", Description: "Write", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceID, Scopes: []string{"write"}}}},
		}}
		require.NoError(t, NewCapabilityRepository(adapter).Create(ctx, group))
		entry := storage.GrantedPermissionSetEntry{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{group.Capabilities[0].ID, group.Capabilities[1].ID}}
		agent := createUserGrantTestAgent(t, agentRepo, "capability-shared-service")
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principal, agent.ID, entry)))

		agentIDs, err := grantRepo.ListByPrincipalAndServiceID(ctx, principal, serviceID)
		require.NoError(t, err)
		assert.Equal(t, []id.AgentID{agent.ID}, agentIDs)
		count, err := grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principal, serviceID)
		require.NoError(t, err)
		assert.Equal(t, 1, count)
	})

	t.Run("service queries include only services of granted capabilities", func(t *testing.T) {
		principal := id.Principal("capability-services@example.com")
		includedServiceID, excludedServiceID := id.NewServiceID(), id.NewServiceID()
		entry := newGrantedPermissionSetEntry(t, adapter, includedServiceID, excludedServiceID)
		entry.GrantedCapabilityIDs = entry.GrantedCapabilityIDs[:1]
		agent := createUserGrantTestAgent(t, agentRepo, "capability-services")
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principal, agent.ID, entry)))

		agentIDs, err := grantRepo.ListByPrincipalAndServiceID(ctx, principal, includedServiceID)
		require.NoError(t, err)
		assert.Equal(t, []id.AgentID{agent.ID}, agentIDs)
		count, err := grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principal, includedServiceID)
		require.NoError(t, err)
		assert.Equal(t, 1, count)

		agentIDs, err = grantRepo.ListByPrincipalAndServiceID(ctx, principal, excludedServiceID)
		require.NoError(t, err)
		assert.Empty(t, agentIDs, "a set capability the grant does not hold includes no service")
		count, err = grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principal, excludedServiceID)
		require.NoError(t, err)
		assert.Zero(t, count)

		var services []id.ServiceID
		rows, err := adapter.db.QueryContext(ctx, `SELECT service_id FROM user_grant_included_services WHERE permission_set_id = $1`, entry.PermissionSetID)
		require.NoError(t, err)
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var serviceID id.ServiceID
			require.NoError(t, rows.Scan(&serviceID))
			services = append(services, serviceID)
		}
		require.NoError(t, rows.Err())
		assert.Equal(t, []id.ServiceID{includedServiceID}, services)
	})

	t.Run("CountActiveGrantsReferencingCapability", func(t *testing.T) {
		capabilityID := id.NewCapabilityID()
		create := func(label string, entries ...storage.GrantedPermissionSetEntry) *storage.UserGrant {
			agent := createUserGrantTestAgent(t, agentRepo, label)
			grant := newUserGrant(id.Principal(label+"@example.com"), agent.ID, entries...)
			require.NoError(t, grantRepo.Create(ctx, grant))
			return grant
		}
		holding := func() storage.GrantedPermissionSetEntry {
			entry := newGrantedPermissionSetEntry(t, adapter)
			entry.GrantedCapabilityIDs = append(entry.GrantedCapabilityIDs, capabilityID)
			return entry
		}

		count, err := grantRepo.CountActiveGrantsReferencingCapability(ctx, capabilityID)
		require.NoError(t, err)
		assert.Zero(t, count)

		create("capability-count-first", holding())
		create("capability-count-second", newGrantedPermissionSetEntry(t, adapter), holding())
		create("capability-count-unrelated", newGrantedPermissionSetEntry(t, adapter))
		expired := create("capability-count-expired", holding())
		_, err = adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE id = $2`, time.Now().UTC().Add(-time.Hour), expired.ID)
		require.NoError(t, err)

		count, err = grantRepo.CountActiveGrantsReferencingCapability(ctx, capabilityID)
		require.NoError(t, err)
		assert.Equal(t, 2, count, "active grants holding the capability in any entry, expired ones excluded")
	})
}

// newFullIntentAgent seeds a permission set holding one capability per service, an agent that
// declares the set without a capability list, and returns the agent with a Full intent entry.
func newFullIntentAgent(t *testing.T, adapter *Adapter, agentRepo *AgentRepository, label string, serviceIDs ...id.ServiceID) (*storage.Agent, storage.GrantedPermissionSetEntry) {
	t.Helper()
	explicit := newGrantedPermissionSetEntry(t, adapter, serviceIDs...)
	for position, capabilityID := range explicit.GrantedCapabilityIDs {
		_, err := adapter.db.ExecContext(context.Background(),
			`INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type) VALUES ($1, $2, $3, 'optional')`,
			explicit.PermissionSetID, capabilityID, position)
		require.NoError(t, err)
	}
	now := time.Now().UTC()
	agent := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		DisplayName:        "Full intent agent " + label, Description: "Declares the set without a capability list",
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: explicit.PermissionSetID, RequirementType: storage.RequirementTypeMandatory}},
		CreatedAt:      now, UpdatedAt: now,
	}
	require.NoError(t, agentRepo.Create(context.Background(), agent))
	return agent, storage.GrantedPermissionSetEntry{PermissionSetID: explicit.PermissionSetID, Intent: storage.GrantIntentFull}
}

func TestUserGrantRepositoryFullIntent(t *testing.T) {
	adapter, agentRepo, grantRepo, cleanup := setupUserGrantTestDB(t)
	defer cleanup()
	ctx := context.Background()

	t.Run("a Full entry round-trips without capability IDs", func(t *testing.T) {
		agent, entry := newFullIntentAgent(t, adapter, agentRepo, "round-trip", id.NewServiceID())
		grant := newUserGrant(id.Principal("full-round-trip@example.com"), agent.ID, entry)
		require.NoError(t, grantRepo.Create(ctx, grant))
		stored, err := grantRepo.Get(ctx, grant.ID)
		require.NoError(t, err)
		assert.Equal(t, []storage.GrantedPermissionSetEntry{entry}, stored.GrantedPermissionSets)
		var raw string
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT granted_permission_sets::text FROM user_grants WHERE id = $1`, grant.ID).Scan(&raw))
		assert.JSONEq(t, `[{"permission_set_id":"`+entry.PermissionSetID.String()+`","intent":"full"}]`, raw)
	})

	t.Run("service queries resolve Full intent", func(t *testing.T) {
		principal := id.Principal("full-services@example.com")
		google, zoom := id.NewServiceID(), id.NewServiceID()
		agent, entry := newFullIntentAgent(t, adapter, agentRepo, "services", google, zoom)
		require.NoError(t, grantRepo.Create(ctx, newUserGrant(principal, agent.ID, entry)))

		for _, serviceID := range []id.ServiceID{google, zoom} {
			agentIDs, err := grantRepo.ListByPrincipalAndServiceID(ctx, principal, serviceID)
			require.NoError(t, err)
			assert.Equal(t, []id.AgentID{agent.ID}, agentIDs)
			count, err := grantRepo.CountAgentsByPrincipalAndServiceID(ctx, principal, serviceID)
			require.NoError(t, err)
			assert.Equal(t, 1, count)
		}
	})
}
