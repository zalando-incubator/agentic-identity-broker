package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func memoryCapability(canonicalID string, services ...id.ServiceID) storage.Capability {
	capability := storage.Capability{CanonicalID: canonicalID, Name: canonicalID, Description: "Capability " + canonicalID}
	for _, serviceID := range services {
		capability.ServiceScopes = append(capability.ServiceScopes, storage.CapabilityServiceScope{ServiceID: serviceID, Scopes: []string{"read"}})
	}
	return capability
}

func memoryCapabilityGroup(canonicalID string, capabilities ...storage.Capability) *storage.CapabilityGroup {
	group := &storage.CapabilityGroup{Name: "Group " + canonicalID, Description: "Capability group", Capabilities: capabilities}
	if canonicalID != "" {
		group.CanonicalID = &canonicalID
	}
	return group
}

type capabilityFixture struct {
	capabilities   *CapabilityRepository
	permissionSets *PermissionSetRepository
	grants         *UserGrantRepository
}

func newCapabilityFixture() capabilityFixture {
	capabilities := NewCapabilityRepository()
	permissionSets := NewPermissionSetRepository().WithCapabilityRepository(capabilities)
	grants := NewUserGrantRepository().WithCapabilityRepository(capabilities)
	capabilities.WithReferences(permissionSets, grants)
	return capabilityFixture{capabilities: capabilities, permissionSets: permissionSets, grants: grants}
}

func capabilityIDs(group *storage.CapabilityGroup) []id.CapabilityID {
	ids := make([]id.CapabilityID, len(group.Capabilities))
	for i, capability := range group.Capabilities {
		ids[i] = capability.ID
	}
	return ids
}

func TestCapabilityRepository_CreateGetListUpdate(t *testing.T) {
	ctx := context.Background()
	fixture := newCapabilityFixture()
	repo := fixture.capabilities
	serviceA, serviceB := id.NewServiceID(), id.NewServiceID()

	group := memoryCapabilityGroup("repositories", memoryCapability("repo-read", serviceA), memoryCapability("repo-write", serviceA, serviceB))
	require.NoError(t, repo.Create(ctx, group))
	require.False(t, group.ID.IsZero())
	for _, capability := range group.Capabilities {
		require.False(t, capability.ID.IsZero(), "missing capability IDs are generated")
		assert.Equal(t, group.ID, capability.GroupID)
	}
	assert.False(t, group.CreatedAt.IsZero())

	stored, err := repo.Get(ctx, group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, stored)
	assert.Equal(t, []id.ServiceID{serviceA, serviceB}, stored.Capabilities[1].ServiceIDs())

	other := memoryCapabilityGroup("", memoryCapability("issues-read", serviceB))
	require.NoError(t, repo.Create(ctx, other))
	listed, err := repo.List(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, group.ID, listed[0].ID)
	assert.Equal(t, other.ID, listed[1].ID)

	readID, writeID := group.Capabilities[0].ID, group.Capabilities[1].ID
	updated := stored.Copy()
	write := updated.Capabilities[1]
	write.Name = "Write repositories"
	write.ServiceScopes[1].Scopes = []string{"admin", "write"}
	added := memoryCapability("repo-admin", serviceB)
	updated.Capabilities = []storage.Capability{write, added}
	updated.Name = "Renamed"
	require.NoError(t, repo.Update(ctx, updated))
	assert.Equal(t, writeID, updated.Capabilities[0].ID, "a capability with a stored ID keeps it")
	require.False(t, updated.Capabilities[1].ID.IsZero())
	assert.Equal(t, stored.CreatedAt, updated.CreatedAt)

	reloaded, err := repo.Get(ctx, group.ID)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", reloaded.Name)
	assert.Equal(t, []id.CapabilityID{writeID, updated.Capabilities[1].ID}, capabilityIDs(reloaded), "capabilities follow request order")
	assert.Equal(t, "Write repositories", reloaded.Capabilities[0].Name)
	assert.Equal(t, []string{"admin", "write"}, reloaded.Capabilities[0].ServiceScopes[1].Scopes)
	removed, err := repo.GetByIDs(ctx, []id.CapabilityID{readID})
	require.NoError(t, err)
	assert.Empty(t, removed, "an omitted capability is deleted")

	reloaded.Name = "Mutated copy"
	again, err := repo.Get(ctx, group.ID)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", again.Name, "Get returns copies")
}

func TestCapabilityRepository_NotFound(t *testing.T) {
	ctx := context.Background()
	repo := NewCapabilityRepository()

	_, err := repo.Get(ctx, id.NewCapabilityGroupID())
	assertStorageKind(t, storage.ErrorKindNotFound, err)
	err = repo.Update(ctx, &storage.CapabilityGroup{ID: id.NewCapabilityGroupID(), Name: "x", Description: "x"})
	assertStorageKind(t, storage.ErrorKindNotFound, err)
	deleted, err := repo.Delete(ctx, id.NewCapabilityGroupID())
	require.NoError(t, err)
	assert.False(t, deleted)
}

func TestCapabilityRepository_UniqueCanonicalIDs(t *testing.T) {
	ctx := context.Background()
	repo := NewCapabilityRepository()
	serviceID := id.NewServiceID()
	first := memoryCapabilityGroup("group-one", memoryCapability("cap-one", serviceID))
	require.NoError(t, repo.Create(ctx, first))

	t.Run("capability canonical ID on create", func(t *testing.T) {
		err := repo.Create(ctx, memoryCapabilityGroup("group-two", memoryCapability("cap-one", serviceID)))
		assertStorageKind(t, storage.ErrorKindValidation, err)
	})
	t.Run("group canonical ID on create", func(t *testing.T) {
		err := repo.Create(ctx, memoryCapabilityGroup("group-one", memoryCapability("cap-two", serviceID)))
		assertStorageKind(t, storage.ErrorKindValidation, err)
	})
	t.Run("on update", func(t *testing.T) {
		second := memoryCapabilityGroup("group-two", memoryCapability("cap-two", serviceID))
		require.NoError(t, repo.Create(ctx, second))
		update := second.Copy()
		update.Capabilities[0].CanonicalID = "cap-one"
		assertStorageKind(t, storage.ErrorKindValidation, repo.Update(ctx, update))
		update = second.Copy()
		update.CanonicalID = first.CanonicalID
		assertStorageKind(t, storage.ErrorKindValidation, repo.Update(ctx, update))
		stored, err := repo.Get(ctx, second.ID)
		require.NoError(t, err)
		assert.Equal(t, second, stored, "a rejected update changes nothing")
	})
	t.Run("capability of another group", func(t *testing.T) {
		third := memoryCapabilityGroup("", memoryCapability("cap-three", serviceID))
		require.NoError(t, repo.Create(ctx, third))
		update := third.Copy()
		update.Capabilities = append(update.Capabilities, first.Capabilities[0])
		assertStorageKind(t, storage.ErrorKindValidation, repo.Update(ctx, update))
	})
}

func TestCapabilityRepository_ReferenceProtection(t *testing.T) {
	ctx := context.Background()
	serviceID := id.NewServiceID()
	setup := func(t *testing.T) (capabilityFixture, *storage.CapabilityGroup) {
		t.Helper()
		fixture := newCapabilityFixture()
		group := memoryCapabilityGroup("", memoryCapability("kept", serviceID), memoryCapability("removed", serviceID))
		require.NoError(t, fixture.capabilities.Create(ctx, group))
		return fixture, group
	}
	dropSecond := func(group *storage.CapabilityGroup) *storage.CapabilityGroup {
		update := group.Copy()
		update.Capabilities = update.Capabilities[:1]
		return update
	}
	assertUnchanged := func(t *testing.T, fixture capabilityFixture, group *storage.CapabilityGroup) {
		t.Helper()
		stored, err := fixture.capabilities.Get(ctx, group.ID)
		require.NoError(t, err)
		assert.Equal(t, capabilityIDs(group), capabilityIDs(stored))
	}

	t.Run("permission set includes the capability", func(t *testing.T) {
		fixture, group := setup(t)
		require.NoError(t, fixture.permissionSets.Create(ctx, &storage.PermissionSet{
			ID: id.NewPermissionSetID(), Name: "Set", Description: "Set",
			Capabilities: []storage.CapabilityEntry{{CapabilityID: group.Capabilities[1].ID, RequirementType: storage.RequirementTypeOptional}},
		}))
		count, err := fixture.capabilities.CountPermissionSetsReferencingCapability(ctx, group.Capabilities[1].ID)
		require.NoError(t, err)
		assert.Equal(t, 1, count)

		assertStorageKind(t, storage.ErrorKindConflict, fixture.capabilities.Update(ctx, dropSecond(group)))
		deleted, err := fixture.capabilities.Delete(ctx, group.ID)
		assertStorageKind(t, storage.ErrorKindConflict, err)
		assert.False(t, deleted)
		assertUnchanged(t, fixture, group)
	})

	t.Run("active grant holds the capability", func(t *testing.T) {
		fixture, group := setup(t)
		require.NoError(t, fixture.grants.Create(ctx, &storage.UserGrant{
			Principal: testPrincipal1, AgentID: id.NewAgentID(),
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{group.Capabilities[1].ID}}},
		}))

		assertStorageKind(t, storage.ErrorKindConflict, fixture.capabilities.Update(ctx, dropSecond(group)))
		deleted, err := fixture.capabilities.Delete(ctx, group.ID)
		assertStorageKind(t, storage.ErrorKindConflict, err)
		assert.False(t, deleted)
		assertUnchanged(t, fixture, group)
	})

	t.Run("only an expired grant holds the capability", func(t *testing.T) {
		fixture, group := setup(t)
		past := time.Now().Add(-time.Hour)
		expiredID := id.NewGrantID()
		fixture.grants.grants[expiredID] = &storage.UserGrant{
			ID: expiredID, Principal: testPrincipal1, AgentID: id.NewAgentID(), ValidUntil: &past,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{group.Capabilities[1].ID}}},
		}

		require.NoError(t, fixture.capabilities.Update(ctx, dropSecond(group)))
		deleted, err := fixture.capabilities.Delete(ctx, group.ID)
		require.NoError(t, err)
		assert.True(t, deleted)
	})

	t.Run("a referenced capability that is kept does not block the update", func(t *testing.T) {
		fixture, group := setup(t)
		require.NoError(t, fixture.permissionSets.Create(ctx, &storage.PermissionSet{
			ID: id.NewPermissionSetID(), Name: "Set", Description: "Set",
			Capabilities: []storage.CapabilityEntry{{CapabilityID: group.Capabilities[0].ID, RequirementType: storage.RequirementTypeMandatory}},
		}))
		require.NoError(t, fixture.capabilities.Update(ctx, dropSecond(group)))
	})
}

func TestCapabilityRepository_LookupsAndCanonicalIDs(t *testing.T) {
	ctx := context.Background()
	repo := NewCapabilityRepository()
	serviceID := id.NewServiceID()
	group := memoryCapabilityGroup("lookup-group", memoryCapability("first", serviceID), memoryCapability("second", serviceID))
	require.NoError(t, repo.Create(ctx, group))
	first, second := group.Capabilities[0], group.Capabilities[1]
	missing := id.NewCapabilityID()

	found, err := repo.GetByIDs(ctx, []id.CapabilityID{second.ID, missing, first.ID, second.ID})
	require.NoError(t, err)
	assert.Equal(t, []storage.Capability{second, first}, found, "requested order, once per ID, missing omitted")
	empty, err := repo.GetByIDs(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)

	groupID, err := repo.ResolveGroupCanonicalID(ctx, "lookup-group")
	require.NoError(t, err)
	assert.Equal(t, group.ID, groupID)
	_, err = repo.ResolveGroupCanonicalID(ctx, "unknown")
	assertStorageKind(t, storage.ErrorKindNotFound, err)

	capabilityID, err := repo.ResolveCapabilityCanonicalID(ctx, "second")
	require.NoError(t, err)
	assert.Equal(t, second.ID, capabilityID)
	_, err = repo.ResolveCapabilityCanonicalID(ctx, "unknown")
	assertStorageKind(t, storage.ErrorKindNotFound, err)

	canonicalIDs, err := repo.CanonicalIDs(ctx, []id.CapabilityID{first.ID, missing})
	require.NoError(t, err)
	assert.Equal(t, map[id.CapabilityID]string{first.ID: "first"}, canonicalIDs)
}

func assertStorageKind(t *testing.T, kind storage.ErrorKind, err error) {
	t.Helper()
	var storageErr *storage.StorageError
	require.True(t, errors.As(err, &storageErr), "expected a storage error, got %v", err)
	assert.Equal(t, kind, storageErr.Kind, "error: %v", err)
}
