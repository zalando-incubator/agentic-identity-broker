//go:build integration
// +build integration

package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func testCapability(canonicalID string, services ...id.ServiceID) storage.Capability {
	capability := storage.Capability{CanonicalID: canonicalID, Name: "Capability " + canonicalID, Description: "Test capability " + canonicalID}
	for i, serviceID := range services {
		scopes := []string{"read"}
		if i%2 == 1 {
			scopes = []string{"write", "admin"}
		}
		capability.ServiceScopes = append(capability.ServiceScopes, storage.CapabilityServiceScope{ServiceID: serviceID, Scopes: scopes})
	}
	return capability
}

func testCapabilityGroup(name string, canonicalID *string, capabilities ...storage.Capability) *storage.CapabilityGroup {
	return &storage.CapabilityGroup{CanonicalID: canonicalID, Name: name, Description: "Capability group " + name, Capabilities: capabilities}
}

func requireStorageKind(t *testing.T, kind storage.ErrorKind, err error) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	require.Equal(t, kind, storageErr.Kind, "error: %v", err)
}

func groupCapabilityIDs(group *storage.CapabilityGroup) []id.CapabilityID {
	ids := make([]id.CapabilityID, len(group.Capabilities))
	for i, capability := range group.Capabilities {
		ids[i] = capability.ID
	}
	return ids
}

func TestCapabilityRepository(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()

	ctx := context.Background()
	repo := NewCapabilityRepository(adapter)
	permissionSets := NewPermissionSetRepository(adapter)
	grants := NewUserGrantRepository(adapter)
	agents := NewAgentRepository(adapter)
	serviceA, serviceB, serviceC := id.NewServiceID(), id.NewServiceID(), id.NewServiceID()
	for _, serviceID := range []id.ServiceID{serviceA, serviceB, serviceC} {
		insertTestService(t, adapter, serviceID)
	}

	t.Run("aggregate create, get, list and update with ID diff and position order", func(t *testing.T) {
		canonicalID := "aggregate-group"
		group := testCapabilityGroup("b-aggregate", &canonicalID,
			testCapability("aggregate-read", serviceA),
			testCapability("aggregate-write", serviceC, serviceA, serviceB),
			testCapability("aggregate-admin", serviceB),
		)
		require.NoError(t, repo.Create(ctx, group))
		require.False(t, group.ID.IsZero())
		for _, capability := range group.Capabilities {
			require.False(t, capability.ID.IsZero())
			require.Equal(t, group.ID, capability.GroupID)
		}
		require.False(t, group.CreatedAt.IsZero())

		stored, err := repo.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.Equal(t, group.ID, stored.ID)
		assert.Equal(t, &canonicalID, stored.CanonicalID)
		assert.Equal(t, group.Name, stored.Name)
		assert.Equal(t, group.Capabilities, stored.Capabilities, "capabilities and their service scopes keep request order")
		assert.WithinDuration(t, group.CreatedAt, stored.CreatedAt, time.Millisecond)

		other := testCapabilityGroup("a-other", nil, testCapability("other-read", serviceB))
		require.NoError(t, repo.Create(ctx, other))
		listed, err := repo.List(ctx)
		require.NoError(t, err)
		require.Len(t, listed, 2)
		assert.Equal(t, other.ID, listed[0].ID, "groups are listed by name")
		assert.Nil(t, listed[0].CanonicalID)
		assert.Equal(t, group.ID, listed[1].ID)
		assert.Equal(t, group.Capabilities, listed[1].Capabilities)

		read, write, admin := stored.Capabilities[0], stored.Capabilities[1], stored.Capabilities[2]
		write.Name = "Write renamed"
		write.ReadOnly = true
		write.ServiceScopes[0].Scopes = []string{"write"}
		added := testCapability("aggregate-added", serviceA)
		update := stored.Copy()
		update.Name = "b-aggregate-renamed"
		update.CanonicalID = nil
		update.Capabilities = []storage.Capability{admin, added, write}
		require.NoError(t, repo.Update(ctx, update))
		require.False(t, update.Capabilities[1].ID.IsZero())
		assert.True(t, update.UpdatedAt.After(stored.UpdatedAt) || update.UpdatedAt.Equal(stored.UpdatedAt))

		reloaded, err := repo.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.Equal(t, "b-aggregate-renamed", reloaded.Name)
		assert.Nil(t, reloaded.CanonicalID)
		assert.Equal(t, []id.CapabilityID{admin.ID, update.Capabilities[1].ID, write.ID}, groupCapabilityIDs(reloaded), "position follows the new order")
		assert.Equal(t, update.Capabilities, reloaded.Capabilities)
		assert.True(t, reloaded.Capabilities[2].ReadOnly)

		gone, err := repo.GetByIDs(ctx, []id.CapabilityID{read.ID})
		require.NoError(t, err)
		assert.Empty(t, gone, "an omitted capability is deleted")
		var scopeRows int
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM capability_service_scopes WHERE capability_id = $1`, read.ID).Scan(&scopeRows))
		assert.Zero(t, scopeRows, "deleting a capability cascades to its service scopes")

		reused := reloaded.Copy()
		reused.Capabilities = append(reused.Capabilities, testCapability("aggregate-read", serviceB))
		require.NoError(t, repo.Update(ctx, reused), "a deleted capability's canonical ID can be reused")

		deleted, err := repo.Delete(ctx, group.ID)
		require.NoError(t, err)
		assert.True(t, deleted)
		deleted, err = repo.Delete(ctx, group.ID)
		require.NoError(t, err)
		assert.False(t, deleted)
		_, err = repo.Get(ctx, group.ID)
		requireStorageKind(t, storage.ErrorKindNotFound, err)
		var capabilityRows int
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM capabilities WHERE group_id = $1`, group.ID).Scan(&capabilityRows))
		assert.Zero(t, capabilityRows, "deleting a group cascades to its capabilities")
		_, err = repo.Delete(ctx, other.ID)
		require.NoError(t, err)
	})

	t.Run("update swaps canonical IDs within a group", func(t *testing.T) {
		group := testCapabilityGroup("swap", nil, testCapability("swap-first", serviceA), testCapability("swap-second", serviceB))
		require.NoError(t, repo.Create(ctx, group))
		update := group.Copy()
		update.Capabilities[0].CanonicalID, update.Capabilities[1].CanonicalID = "swap-second", "swap-first"
		require.NoError(t, repo.Update(ctx, update))
		stored, err := repo.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.Equal(t, "swap-second", stored.Capabilities[0].CanonicalID)
		assert.Equal(t, "swap-first", stored.Capabilities[1].CanonicalID)
		_, err = repo.Delete(ctx, group.ID)
		require.NoError(t, err)
	})

	t.Run("an update based on a stale read does not re-insert a removed capability", func(t *testing.T) {
		group := testCapabilityGroup("stale", nil, testCapability("stale-kept", serviceA), testCapability("stale-removed", serviceB))
		require.NoError(t, repo.Create(ctx, group))
		stale := group.Copy()
		narrowed := group.Copy()
		narrowed.Capabilities = narrowed.Capabilities[:1]
		require.NoError(t, repo.Update(ctx, narrowed))

		stale.Name = "stale renamed"
		requireStorageKind(t, storage.ErrorKindConflict, repo.Update(ctx, stale))
		stored, err := repo.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.Equal(t, "stale", stored.Name, "the rejected update changes nothing")
		require.Len(t, stored.Capabilities, 1)
		assert.Equal(t, "stale-kept", stored.Capabilities[0].CanonicalID)
		removed, err := repo.GetByIDs(ctx, []id.CapabilityID{group.Capabilities[1].ID})
		require.NoError(t, err)
		assert.Empty(t, removed)
		_, err = repo.Delete(ctx, group.ID)
		require.NoError(t, err)
	})

	t.Run("update of a missing group is not found", func(t *testing.T) {
		err := repo.Update(ctx, testCapabilityGroup("missing", nil, testCapability("missing-group-capability", serviceA)))
		requireStorageKind(t, storage.ErrorKindNotFound, err)
	})

	t.Run("unique violations are validation errors", func(t *testing.T) {
		groupCanonicalID := "unique-group"
		first := testCapabilityGroup("unique-first", &groupCanonicalID, testCapability("unique-capability", serviceA))
		require.NoError(t, repo.Create(ctx, first))
		t.Cleanup(func() { _, _ = repo.Delete(ctx, first.ID) })

		err := repo.Create(ctx, testCapabilityGroup("unique-second", nil, testCapability("unique-capability", serviceB)))
		requireStorageKind(t, storage.ErrorKindValidation, err)
		err = repo.Create(ctx, testCapabilityGroup("unique-third", &groupCanonicalID, testCapability("unique-other", serviceB)))
		requireStorageKind(t, storage.ErrorKindValidation, err)

		second := testCapabilityGroup("unique-fourth", nil, testCapability("unique-fourth-capability", serviceB))
		require.NoError(t, repo.Create(ctx, second))
		t.Cleanup(func() { _, _ = repo.Delete(ctx, second.ID) })
		update := second.Copy()
		update.Capabilities[0].CanonicalID = "unique-capability"
		requireStorageKind(t, storage.ErrorKindValidation, repo.Update(ctx, update))
		update = second.Copy()
		update.CanonicalID = &groupCanonicalID
		requireStorageKind(t, storage.ErrorKindValidation, repo.Update(ctx, update))

		stored, err := repo.Get(ctx, second.ID)
		require.NoError(t, err)
		assert.Nil(t, stored.CanonicalID, "a rejected update changes nothing")
		assert.Equal(t, second.Capabilities, stored.Capabilities)

		var groups int
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM capability_groups WHERE name IN ('unique-second', 'unique-third')`).Scan(&groups))
		assert.Zero(t, groups, "a failed create rolls back the group row")
	})

	t.Run("a capability on an unknown service is a validation error", func(t *testing.T) {
		group := testCapabilityGroup("unknown-service", nil, testCapability("unknown-service-capability", id.NewServiceID()))
		requireStorageKind(t, storage.ErrorKindValidation, repo.Create(ctx, group))
	})

	t.Run("references to a removed capability", func(t *testing.T) {
		setup := func(t *testing.T, label string) *storage.CapabilityGroup {
			t.Helper()
			group := testCapabilityGroup("references-"+label, nil, testCapability(label+"-kept", serviceA), testCapability(label+"-removed", serviceB))
			require.NoError(t, repo.Create(ctx, group))
			return group
		}
		dropRemoved := func(group *storage.CapabilityGroup) *storage.CapabilityGroup {
			update := group.Copy()
			update.Capabilities = update.Capabilities[:1]
			return update
		}
		requireUnchanged := func(t *testing.T, group *storage.CapabilityGroup) {
			t.Helper()
			stored, err := repo.Get(ctx, group.ID)
			require.NoError(t, err)
			require.Equal(t, groupCapabilityIDs(group), groupCapabilityIDs(stored))
		}
		grantHolding := func(t *testing.T, label string, capabilityID id.CapabilityID, validUntil *time.Time) *storage.UserGrant {
			t.Helper()
			agent := createUserGrantTestAgent(t, agents, label)
			psID := id.NewPermissionSetID()
			seedPermissionSet(t, adapter, psID)
			grant := newUserGrant(id.Principal(label+"@example.com"), agent.ID,
				storage.GrantedPermissionSetEntry{PermissionSetID: psID, GrantedCapabilityIDs: []id.CapabilityID{capabilityID}})
			grant.ValidUntil = validUntil
			require.NoError(t, grants.Create(ctx, grant))
			return grant
		}

		t.Run("a permission set including it is a conflict", func(t *testing.T) {
			group := setup(t, "set-reference")
			removedID := group.Capabilities[1].ID
			now := time.Now().UTC()
			ps := &storage.PermissionSet{
				ID: id.NewPermissionSetID(), Name: "set-reference", Description: "Includes the capability",
				Capabilities: []storage.CapabilityEntry{{CapabilityID: removedID, RequirementType: storage.RequirementTypeOptional}},
				CreatedAt:    now, UpdatedAt: now,
			}
			require.NoError(t, permissionSets.Create(ctx, ps))
			count, err := repo.CountPermissionSetsReferencingCapability(ctx, removedID)
			require.NoError(t, err)
			assert.Equal(t, 1, count)

			requireStorageKind(t, storage.ErrorKindConflict, repo.Update(ctx, dropRemoved(group)))
			deleted, err := repo.Delete(ctx, group.ID)
			requireStorageKind(t, storage.ErrorKindConflict, err)
			assert.False(t, deleted)
			requireUnchanged(t, group)

			_, err = adapter.db.ExecContext(ctx, `DELETE FROM capabilities WHERE id = $1`, removedID)
			require.Error(t, err, "the database RESTRICT also protects a set-referenced capability")

			_, err = permissionSets.Delete(ctx, ps.ID)
			require.NoError(t, err)
			require.NoError(t, repo.Update(ctx, dropRemoved(group)))
		})

		t.Run("an active grant holding it is a conflict", func(t *testing.T) {
			group := setup(t, "active-grant")
			removedID := group.Capabilities[1].ID
			future := time.Now().UTC().Add(time.Hour)
			grantHolding(t, "capability-active-grant", removedID, nil)
			grantHolding(t, "capability-future-grant", removedID, &future)
			count, err := grants.CountActiveGrantsReferencingCapability(ctx, removedID)
			require.NoError(t, err)
			assert.Equal(t, 2, count)

			requireStorageKind(t, storage.ErrorKindConflict, repo.Update(ctx, dropRemoved(group)))
			deleted, err := repo.Delete(ctx, group.ID)
			requireStorageKind(t, storage.ErrorKindConflict, err)
			assert.False(t, deleted)
			requireUnchanged(t, group)
		})

		t.Run("only expired grants holding it does not block", func(t *testing.T) {
			group := setup(t, "expired-grant")
			removedID := group.Capabilities[1].ID
			grant := grantHolding(t, "capability-expired-grant", removedID, nil)
			_, err := adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE id = $2`, time.Now().UTC().Add(-time.Hour), grant.ID)
			require.NoError(t, err)
			count, err := grants.CountActiveGrantsReferencingCapability(ctx, removedID)
			require.NoError(t, err)
			assert.Zero(t, count)

			require.NoError(t, repo.Update(ctx, dropRemoved(group)))
			stored, err := repo.Get(ctx, group.ID)
			require.NoError(t, err)
			assert.Equal(t, []id.CapabilityID{group.Capabilities[0].ID}, groupCapabilityIDs(stored))

			keptID := group.Capabilities[0].ID
			grantHolding(t, "capability-expired-kept", keptID, nil)
			_, err = adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE granted_permission_sets @> $2::jsonb`,
				time.Now().UTC().Add(-time.Hour), grantCapabilityFilter(keptID))
			require.NoError(t, err)
			deleted, err := repo.Delete(ctx, group.ID)
			require.NoError(t, err)
			assert.True(t, deleted)
		})

		t.Run("concurrent deletes of an unreferenced group commit once", func(t *testing.T) {
			group := setup(t, "concurrent")
			type outcome struct {
				deleted bool
				err     error
			}
			var wg sync.WaitGroup
			start := make(chan struct{})
			results := make(chan outcome, 2)
			for range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					deleted, err := repo.Delete(ctx, group.ID)
					results <- outcome{deleted: deleted, err: err}
				}()
			}
			close(start)
			wg.Wait()
			close(results)
			deletedCount := 0
			for result := range results {
				require.NoError(t, result.err)
				if result.deleted {
					deletedCount++
				}
			}
			assert.Equal(t, 1, deletedCount)
			_, err := repo.Get(ctx, group.ID)
			requireStorageKind(t, storage.ErrorKindNotFound, err)
		})
	})

	t.Run("group and capability metadata round-trip and are replaced on update", func(t *testing.T) {
		groupMetadata := model.RestoreObjectMetadata(map[string]string{"domain": "calendar"}, map[string]string{"gitops.example.com/source": "calendar.yaml"})
		viewMetadata := model.RestoreObjectMetadata(map[string]string{"team.example.com/owner": "calendar"}, nil)
		view := testCapability("metadata-view", serviceA)
		view.ObjectMetadata = viewMetadata
		edit := testCapability("metadata-edit", serviceB)
		group := testCapabilityGroup("metadata", nil, view, edit)
		group.ObjectMetadata = groupMetadata
		require.NoError(t, repo.Create(ctx, group))

		stored, err := repo.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.True(t, stored.ObjectMetadata.Equal(groupMetadata))
		assert.True(t, stored.Capabilities[0].ObjectMetadata.Equal(viewMetadata))
		assert.True(t, stored.Capabilities[1].ObjectMetadata.IsEmpty())
		found, err := repo.GetByIDs(ctx, []id.CapabilityID{group.Capabilities[0].ID})
		require.NoError(t, err)
		require.Len(t, found, 1)
		assert.True(t, found[0].ObjectMetadata.Equal(viewMetadata))

		editMetadata := model.RestoreObjectMetadata(nil, map[string]string{"note": "writes events"})
		update := stored.Copy()
		update.ObjectMetadata = model.ObjectMetadata{}
		update.Capabilities[0].ObjectMetadata = model.ObjectMetadata{}
		update.Capabilities[1].ObjectMetadata = editMetadata
		update.Capabilities = append(update.Capabilities, testCapability("metadata-admin", serviceC))
		update.Capabilities[2].ObjectMetadata = groupMetadata
		require.NoError(t, repo.Update(ctx, update))

		stored, err = repo.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.True(t, stored.ObjectMetadata.IsEmpty())
		assert.True(t, stored.Capabilities[0].ObjectMetadata.IsEmpty())
		assert.True(t, stored.Capabilities[1].ObjectMetadata.Equal(editMetadata))
		assert.True(t, stored.Capabilities[2].ObjectMetadata.Equal(groupMetadata))
		var labels, annotations string
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT labels::text, annotations::text FROM capability_groups WHERE id = $1`, group.ID).Scan(&labels, &annotations))
		assert.Equal(t, "{}", labels, "empty metadata is stored as an empty object, never null")
		assert.Equal(t, "{}", annotations)
	})

	t.Run("a stored metadata column that is not an object of strings fails the read", func(t *testing.T) {
		group := testCapabilityGroup("undecodable", nil, testCapability("undecodable-metadata", serviceA))
		require.NoError(t, repo.Create(ctx, group))
		_, err := adapter.db.ExecContext(ctx, `UPDATE capabilities SET labels = '{"tier": 1}' WHERE id = $1`, group.Capabilities[0].ID)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := adapter.db.ExecContext(ctx, `UPDATE capabilities SET labels = '{}' WHERE id = $1`, group.Capabilities[0].ID)
			require.NoError(t, err)
		})

		_, err = repo.Get(ctx, group.ID)
		requireStorageKind(t, storage.ErrorKindUnknown, err)
		_, err = repo.GetByIDs(ctx, []id.CapabilityID{group.Capabilities[0].ID})
		requireStorageKind(t, storage.ErrorKindUnknown, err)
	})

	t.Run("GetByIDs and canonical-ID resolution", func(t *testing.T) {
		groupCanonicalID := "lookup-group"
		group := testCapabilityGroup("lookup", &groupCanonicalID, testCapability("lookup-first", serviceA), testCapability("lookup-second", serviceA, serviceB))
		require.NoError(t, repo.Create(ctx, group))
		first, second := group.Capabilities[0], group.Capabilities[1]
		missing := id.NewCapabilityID()

		found, err := repo.GetByIDs(ctx, []id.CapabilityID{second.ID, missing, first.ID, second.ID})
		require.NoError(t, err)
		assert.Equal(t, []storage.Capability{second, first}, found, "requested order, once per ID, missing omitted")
		empty, err := repo.GetByIDs(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, empty)

		groupID, err := repo.ResolveGroupCanonicalID(ctx, groupCanonicalID)
		require.NoError(t, err)
		assert.Equal(t, group.ID, groupID)
		_, err = repo.ResolveGroupCanonicalID(ctx, "lookup-first")
		requireStorageKind(t, storage.ErrorKindNotFound, err)

		capabilityID, err := repo.ResolveCapabilityCanonicalID(ctx, "lookup-second")
		require.NoError(t, err)
		assert.Equal(t, second.ID, capabilityID)
		_, err = repo.ResolveCapabilityCanonicalID(ctx, groupCanonicalID)
		requireStorageKind(t, storage.ErrorKindNotFound, err)

	})
}
