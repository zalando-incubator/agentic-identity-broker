//go:build integration
// +build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

func TestPermissionSetRepositoryTransactions(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()

	ctx := context.Background()
	permissionSets := NewPermissionSetRepository(adapter)
	agents := NewAgentRepository(adapter)
	grants := NewUserGrantRepository(adapter)
	capabilities := NewCapabilityRepository(adapter)
	catalog := capabilitytest.New()
	originalServiceID := id.NewServiceID()
	replacementServiceID := id.NewServiceID()
	insertTestService(t, adapter, originalServiceID)
	insertTestService(t, adapter, replacementServiceID)

	newSet := func(name string) *storage.PermissionSet {
		now := time.Now().UTC()
		setID := id.NewPermissionSetID()
		entries := catalog.Entries(setID, capabilitytest.ServiceScope{
			ServiceID:       originalServiceID,
			Scopes:          []string{"read"},
			RequirementType: storage.RequirementTypeMandatory,
		})
		require.NoError(t, catalog.Seed(ctx, capabilities))
		return &storage.PermissionSet{
			ID:           setID,
			Name:         name,
			Description:  "Original description",
			Capabilities: entries,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
	}

	t.Run("create rolls back parent and first entry when second capability is missing", func(t *testing.T) {
		ps := newSet("rollback-create")
		ps.Capabilities = append(ps.Capabilities, storage.CapabilityEntry{
			CapabilityID:    id.NewCapabilityID(),
			RequirementType: storage.RequirementTypeOptional,
		})

		err := permissionSets.Create(ctx, ps)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		require.Equal(t, "InsertPermissionSetCapabilities", storageErr.Operation)

		_, err = permissionSets.Get(ctx, ps.ID)
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)

		var scopeCount int
		require.NoError(t, adapter.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM permission_set_capabilities WHERE permission_set_id = $1`, ps.ID,
		).Scan(&scopeCount))
		require.Zero(t, scopeCount, "first valid entry must roll back with its parent")
	})

	t.Run("update rolls back changed fields and entry replacement", func(t *testing.T) {
		ps := newSet("rollback-update")
		originalCanonicalID := "rollback-update-original"
		ps.CanonicalID = &originalCanonicalID
		require.NoError(t, permissionSets.Create(ctx, ps))
		before, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)

		changedCanonicalID := "rollback-update-changed"
		ps.Name = "rollback-update-changed"
		ps.CanonicalID = &changedCanonicalID
		ps.Description = "Changed description"
		ps.UpdatedAt = time.Now().UTC().Add(time.Minute)
		replacement := newSet("rollback-update-replacement")
		ps.Capabilities = []storage.CapabilityEntry{
			{CapabilityID: replacement.Capabilities[0].CapabilityID, RequirementType: storage.RequirementTypeOptional},
			{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeMandatory},
		}

		err = permissionSets.Update(ctx, ps, nil)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		require.Equal(t, "InsertPermissionSetCapabilities", storageErr.Operation)

		after, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, before, after, "original name, canonical ID, timestamps, and scope must survive the failed replacement")
	})

	t.Run("agent reference blocks delete without changing parent or scopes", func(t *testing.T) {
		ps := newSet("agent-blocked-delete")
		require.NoError(t, permissionSets.Create(ctx, ps))
		now := time.Now().UTC()
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ID:                 id.NewAgentID(),
			DisplayName:        "Permission-set delete blocker",
			Description:        "References the permission set",
			PermissionSets: []storage.AgentPermissionSetEntry{{
				PermissionSetID: ps.ID,
				RequirementType: storage.RequirementTypeMandatory,
			}},
			CreatedAt: now,
			UpdatedAt: now,
		}
		require.NoError(t, agents.Create(ctx, agent))
		before, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)

		deleted, err := permissionSets.Delete(ctx, ps.ID)
		require.False(t, deleted)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindConflict, storageErr.Kind)

		after, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, before, after)
		storedAgent, err := agents.Get(ctx, agent.ID)
		require.NoError(t, err)
		require.Equal(t, agent.PermissionSets, storedAgent.PermissionSets)
	})

	t.Run("active grant blocks delete without changing parent or scopes", func(t *testing.T) {
		ps := newSet("active-grant-blocked-delete")
		require.NoError(t, permissionSets.Create(ctx, ps))
		agent := createUserGrantTestAgent(t, agents, "permission-set-active")
		entry := catalog.Grant(ps.ID, originalServiceID)
		grant := newUserGrant(id.Principal("permission-set-active@example.com"), agent.ID, entry)
		future := time.Now().UTC().Add(24 * time.Hour)
		grant.ValidUntil = &future
		require.NoError(t, grants.Create(ctx, grant))
		before, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)

		deleted, err := permissionSets.Delete(ctx, ps.ID)
		require.False(t, deleted)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindConflict, storageErr.Kind)

		after, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, before, after)
		storedGrant, err := grants.Get(ctx, grant.ID)
		require.NoError(t, err)
		require.Equal(t, []storage.GrantedPermissionSetEntry{entry}, storedGrant.GrantedPermissionSets)
	})

	t.Run("expired grant allows delete and cascades only its scopes", func(t *testing.T) {
		ps := newSet("expired-grant-deletable")
		unrelated := newSet("unrelated-after-delete")
		require.NoError(t, permissionSets.Create(ctx, ps))
		require.NoError(t, permissionSets.Create(ctx, unrelated))
		agent := createUserGrantTestAgent(t, agents, "permission-set-expired")
		entry := catalog.Grant(ps.ID, originalServiceID)
		grant := newUserGrant(id.Principal("permission-set-expired@example.com"), agent.ID, entry)
		future := time.Now().UTC().Add(24 * time.Hour)
		grant.ValidUntil = &future
		require.NoError(t, grants.Create(ctx, grant))

		past := time.Now().UTC().Add(-time.Hour)
		result, err := adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE id = $2`, past, grant.ID)
		require.NoError(t, err)
		updated, err := result.RowsAffected()
		require.NoError(t, err)
		require.EqualValues(t, 1, updated)
		expired, err := grants.Get(ctx, grant.ID)
		require.NoError(t, err)
		require.NotNil(t, expired.ValidUntil)
		require.True(t, expired.ValidUntil.Before(time.Now()))
		require.Equal(t, []storage.GrantedPermissionSetEntry{entry}, expired.GrantedPermissionSets)

		deleted, err := permissionSets.Delete(ctx, ps.ID)
		require.NoError(t, err)
		require.True(t, deleted)
		deleted, err = permissionSets.Delete(ctx, ps.ID)
		require.NoError(t, err)
		require.False(t, deleted)
		_, err = permissionSets.Get(ctx, ps.ID)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)

		var scopeCount int
		require.NoError(t, adapter.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM permission_set_capabilities WHERE permission_set_id = $1`, ps.ID,
		).Scan(&scopeCount))
		require.Zero(t, scopeCount, "delete must cascade to the child entries")

		stillPresent, err := permissionSets.Get(ctx, unrelated.ID)
		require.NoError(t, err)
		require.Equal(t, unrelated.Capabilities, stillPresent.Capabilities)
		stillExpired, err := grants.Get(ctx, grant.ID)
		require.NoError(t, err)
		require.Equal(t, expired, stillExpired, "deletion must not remove the expired grant")
	})

	t.Run("concurrent delete reports one committed primary deletion", func(t *testing.T) {
		ps := newSet("concurrent-delete")
		unrelated := newSet("concurrent-delete-unrelated")
		require.NoError(t, permissionSets.Create(ctx, ps))
		require.NoError(t, permissionSets.Create(ctx, unrelated))
		type result struct {
			deleted bool
			err     error
		}
		start := make(chan struct{})
		results := make(chan result, 2)
		for range 2 {
			go func() {
				<-start
				deleted, err := permissionSets.Delete(ctx, ps.ID)
				results <- result{deleted: deleted, err: err}
			}()
		}
		close(start)
		deletedCount := 0
		for range 2 {
			outcome := <-results
			require.NoError(t, outcome.err)
			if outcome.deleted {
				deletedCount++
			}
		}
		require.Equal(t, 1, deletedCount)
		_, err := permissionSets.Get(ctx, unrelated.ID)
		require.NoError(t, err)
	})

	t.Run("commit failure reports false and restores parent and scopes", func(t *testing.T) {
		ps := newSet("commit-failed-delete")
		require.NoError(t, permissionSets.Create(ctx, ps))
		before, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		_, err = adapter.db.ExecContext(ctx, `
			CREATE FUNCTION reject_permission_set_delete_commit() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				RAISE EXCEPTION 'injected permission set delete commit failure' USING ERRCODE = '23514';
			END;
			$$;
			CREATE CONSTRAINT TRIGGER reject_permission_set_delete_commit
			AFTER DELETE ON permission_sets DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION reject_permission_set_delete_commit();
		`)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := adapter.db.ExecContext(ctx, `
				DROP TRIGGER reject_permission_set_delete_commit ON permission_sets;
				DROP FUNCTION reject_permission_set_delete_commit();
			`)
			require.NoError(t, err)
		})
		deleted, err := permissionSets.Delete(ctx, ps.ID)
		require.Error(t, err)
		require.False(t, deleted)
		after, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})
}

func TestPermissionSetRepositoryCapabilityEntries(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()

	ctx := context.Background()
	permissionSets := NewPermissionSetRepository(adapter)
	agents := NewAgentRepository(adapter)
	capabilities := NewCapabilityRepository(adapter)
	serviceA, serviceB, serviceC := id.NewServiceID(), id.NewServiceID(), id.NewServiceID()
	for _, serviceID := range []id.ServiceID{serviceA, serviceB, serviceC} {
		insertTestService(t, adapter, serviceID)
	}
	group := &storage.CapabilityGroup{Name: "Entries", Description: "Entries", Capabilities: []storage.Capability{
		{CanonicalID: "entries-a", Name: "A", Description: "A", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceA, Scopes: []string{"read"}}}},
		{CanonicalID: "entries-ab", Name: "AB", Description: "AB", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceA, Scopes: []string{"read"}}, {ServiceID: serviceB, Scopes: []string{"write"}}}},
		{CanonicalID: "entries-b", Name: "B", Description: "B", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceB, Scopes: []string{"read"}}}},
	}}
	require.NoError(t, capabilities.Create(ctx, group))
	capA, capAB, capB := group.Capabilities[0].ID, group.Capabilities[1].ID, group.Capabilities[2].ID
	newSet := func(name string, entries ...storage.CapabilityEntry) *storage.PermissionSet {
		now := time.Now().UTC()
		return &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: name, Description: name, Capabilities: entries, CreatedAt: now, UpdatedAt: now}
	}
	mandatory := func(capabilityID id.CapabilityID) storage.CapabilityEntry {
		return storage.CapabilityEntry{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeMandatory}
	}
	optional := func(capabilityID id.CapabilityID) storage.CapabilityEntry {
		return storage.CapabilityEntry{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeOptional}
	}

	t.Run("entries round-trip in list order and are replaced on update", func(t *testing.T) {
		ps := newSet("entries-order", optional(capB), mandatory(capA), optional(capAB))
		require.NoError(t, permissionSets.Create(ctx, ps))
		stored, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, ps.Capabilities, stored.Capabilities)
		batch, err := permissionSets.GetByIDs(ctx, []id.PermissionSetID{ps.ID})
		require.NoError(t, err)
		require.Len(t, batch, 1)
		require.Equal(t, ps.Capabilities, batch[0].Capabilities)

		ps.Capabilities = []storage.CapabilityEntry{mandatory(capAB), mandatory(capB)}
		require.NoError(t, permissionSets.Update(ctx, ps, nil))
		stored, err = permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, ps.Capabilities, stored.Capabilities)

		count, err := capabilities.CountPermissionSetsReferencingCapability(ctx, capA)
		require.NoError(t, err)
		require.Zero(t, count, "a dropped entry no longer references the capability")
		count, err = capabilities.CountPermissionSetsReferencingCapability(ctx, capB)
		require.NoError(t, err)
		require.Equal(t, 1, count)
		_, err = permissionSets.Delete(ctx, ps.ID)
		require.NoError(t, err)
	})

	t.Run("service queries join through capability service scopes", func(t *testing.T) {
		onlyA := newSet("service-only-a", mandatory(capA))
		viaTwoServices := newSet("service-via-ab", optional(capAB))
		onlyB := newSet("service-only-b", optional(capB))
		for _, ps := range []*storage.PermissionSet{onlyA, viaTwoServices, onlyB} {
			require.NoError(t, permissionSets.Create(ctx, ps))
		}
		t.Cleanup(func() {
			for _, ps := range []*storage.PermissionSet{onlyA, viaTwoServices, onlyB} {
				_, _ = permissionSets.Delete(ctx, ps.ID)
			}
		})

		for _, tc := range []struct {
			serviceID id.ServiceID
			want      []id.PermissionSetID
		}{
			{serviceA, []id.PermissionSetID{onlyA.ID, viaTwoServices.ID}},
			{serviceB, []id.PermissionSetID{viaTwoServices.ID, onlyB.ID}},
			{serviceC, nil},
		} {
			listed, err := permissionSets.List(ctx, tc.serviceID)
			require.NoError(t, err)
			ids := make([]id.PermissionSetID, len(listed))
			for i, ps := range listed {
				ids[i] = ps.ID
				require.NotEmpty(t, ps.Capabilities, "listed sets carry their entries")
			}
			require.ElementsMatch(t, tc.want, ids)
			count, err := permissionSets.CountPermissionSetsForService(ctx, tc.serviceID)
			require.NoError(t, err)
			require.Equal(t, len(tc.want), count)
		}
	})

	t.Run("update re-checks the agents that declare the set", func(t *testing.T) {
		ps := newSet("reference-recheck", mandatory(capA))
		require.NoError(t, permissionSets.Create(ctx, ps))
		now := time.Now().UTC().Truncate(time.Microsecond)
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ID:                 id.NewAgentID(), DisplayName: "Declaring", Description: "Declares the set",
			PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: ps.ID, RequirementType: storage.RequirementTypeOptional}},
			CreatedAt:      now, UpdatedAt: now,
		}
		require.NoError(t, agents.Create(ctx, agent))
		declaring, err := agents.ListByPermissionSet(ctx, ps.ID)
		require.NoError(t, err)
		require.Len(t, declaring, 1)
		expected := []storage.AgentReference{{AgentID: declaring[0].ID, UpdatedAt: declaring[0].UpdatedAt}}

		update := func(name string, references []storage.AgentReference) error {
			changed := ps.Copy()
			changed.Name = name
			changed.Capabilities = []storage.CapabilityEntry{optional(capA)}
			return permissionSets.Update(ctx, changed, references)
		}
		requireConflictUnchanged := func(t *testing.T, err error) {
			t.Helper()
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			require.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
			stored, getErr := permissionSets.Get(ctx, ps.ID)
			require.NoError(t, getErr)
			require.Equal(t, "reference-recheck", stored.Name)
			require.Equal(t, ps.Capabilities, stored.Capabilities)
		}

		requireConflictUnchanged(t, update("missing-reference", nil))
		requireConflictUnchanged(t, update("stale-reference", []storage.AgentReference{{AgentID: agent.ID, UpdatedAt: declaring[0].UpdatedAt.Add(-time.Second)}}))
		requireConflictUnchanged(t, update("extra-reference", append(expected, storage.AgentReference{AgentID: id.NewAgentID(), UpdatedAt: now})))

		require.NoError(t, update("matching-reference", expected))
		stored, err := permissionSets.Get(ctx, ps.ID)
		require.NoError(t, err)
		require.Equal(t, "matching-reference", stored.Name)
		require.Equal(t, []storage.CapabilityEntry{optional(capA)}, stored.Capabilities)

		changedAgent := declaring[0].Copy()
		changedAgent.UpdatedAt = declaring[0].UpdatedAt.Add(time.Minute)
		require.NoError(t, agents.Update(ctx, changedAgent))
		err = update("agent-changed-meanwhile", expected)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		require.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
	})
}
