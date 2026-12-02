package memory

import (
	"context"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermissionSetRepository_Delete(t *testing.T) {
	repo := NewPermissionSetRepository()
	ctx := context.Background()
	ps := &storage.PermissionSet{
		ID:            id.NewPermissionSetID(),
		Name:          "Read",
		Description:   "Read service",
		Capabilities:  []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}},
	}
	require.NoError(t, repo.Create(ctx, ps))
	deleted, err := repo.Delete(ctx, ps.ID)
	require.NoError(t, err)
	assert.True(t, deleted)
	deleted, err = repo.Delete(ctx, ps.ID)
	require.NoError(t, err)
	assert.False(t, deleted)
	deleted, err = repo.Delete(ctx, id.NewPermissionSetID())
	require.NoError(t, err)
	assert.False(t, deleted)
}

func TestPermissionSetRepository_Delete_Concurrent(t *testing.T) {
	repo := NewPermissionSetRepository()
	ctx := context.Background()
	canonicalID := "deleted-permission-set"
	ps := &storage.PermissionSet{
		ID:            id.NewPermissionSetID(),
		CanonicalID:   &canonicalID,
		Name:          "Read",
		Description:   "Read service",
		Capabilities:  []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}},
	}
	survivor := ps.Copy()
	survivor.ID = id.NewPermissionSetID()
	survivor.CanonicalID = nil
	survivor.Name = "Write"
	require.NoError(t, repo.Create(ctx, ps))
	require.NoError(t, repo.Create(ctx, survivor))
	type deleteResult struct {
		deleted bool
		err     error
	}
	const count = 10
	start := make(chan struct{})
	done := make(chan deleteResult, count)
	for range count {
		go func() {
			<-start
			deleted, err := repo.Delete(ctx, ps.ID)
			done <- deleteResult{deleted: deleted, err: err}
		}()
	}
	close(start)
	deletedCount := 0
	for range count {
		result := <-done
		require.NoError(t, result.err)
		if result.deleted {
			deletedCount++
		}
	}
	assert.Equal(t, 1, deletedCount)
	assert.NotContains(t, repo.permissionSets, ps.ID)
	assert.NotContains(t, repo.nameIndex, ps.Name)
	assert.NotContains(t, repo.canonicalIndex, canonicalID)
	found, err := repo.Get(ctx, survivor.ID)
	require.NoError(t, err)
	assert.Equal(t, survivor, found)
	replacement := ps.Copy()
	replacement.ID = id.NewPermissionSetID()
	require.NoError(t, repo.Create(ctx, replacement), "deletion must release both name and canonical ID indexes")
}

func TestPermissionSetRepository_Update_RechecksAgentReferences(t *testing.T) {
	ctx := context.Background()
	agents := NewAgentRepository()
	repo := NewPermissionSetRepository().WithAgentRepository(agents)
	ps := &storage.PermissionSet{
		ID:           id.NewPermissionSetID(),
		Name:         "Read",
		Description:  "Read service",
		Capabilities: []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}},
	}
	require.NoError(t, repo.Create(ctx, ps))
	declaring := &storage.Agent{
		ID: id.NewAgentID(), DisplayName: "Declaring", Description: "Declaring agent", UpdatedAt: time.Now().UTC(),
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: ps.ID, RequirementType: storage.RequirementTypeOptional}},
	}
	require.NoError(t, agents.Create(ctx, declaring))
	unrelated := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Unrelated", Description: "Unrelated agent", PermissionSets: testPermissionSets()}
	require.NoError(t, agents.Create(ctx, unrelated))
	expected := []storage.AgentReference{{AgentID: declaring.ID, UpdatedAt: declaring.UpdatedAt}}

	update := func(name string, references []storage.AgentReference) error {
		changed := ps.Copy()
		changed.Name = name
		return repo.Update(ctx, changed, references)
	}
	assertConflictUnchanged := func(t *testing.T, err error) {
		t.Helper()
		assertStorageKind(t, storage.ErrorKindConflict, err)
		stored, getErr := repo.Get(ctx, ps.ID)
		require.NoError(t, getErr)
		assert.Equal(t, "Read", stored.Name)
	}

	assertConflictUnchanged(t, update("Missing reference", nil))
	assertConflictUnchanged(t, update("Stale reference", []storage.AgentReference{{AgentID: declaring.ID, UpdatedAt: declaring.UpdatedAt.Add(-time.Second)}}))
	assertConflictUnchanged(t, update("Extra reference", append(expected, storage.AgentReference{AgentID: unrelated.ID, UpdatedAt: unrelated.UpdatedAt})))

	require.NoError(t, update("Matching", expected))
	stored, err := repo.Get(ctx, ps.ID)
	require.NoError(t, err)
	assert.Equal(t, "Matching", stored.Name)

	changedAgent := declaring.Copy()
	changedAgent.UpdatedAt = declaring.UpdatedAt.Add(time.Minute)
	require.NoError(t, agents.Update(ctx, changedAgent))
	assertStorageKind(t, storage.ErrorKindConflict, update("Agent changed meanwhile", expected))
}

func TestPermissionSetRepository_ServiceQueriesUseCapabilities(t *testing.T) {
	ctx := context.Background()
	capabilities := NewCapabilityRepository()
	repo := NewPermissionSetRepository().WithCapabilityRepository(capabilities)
	catalog := capabilitytest.New()
	serviceA, serviceB, serviceC := id.NewServiceID(), id.NewServiceID(), id.NewServiceID()
	both := catalog.Set(id.NewPermissionSetID(), "Both",
		capabilitytest.ServiceScope{ServiceID: serviceA, Scopes: []string{"read"}},
		capabilitytest.ServiceScope{ServiceID: serviceB, Scopes: []string{"read"}})
	onlyB := catalog.Set(id.NewPermissionSetID(), "Only B", capabilitytest.ServiceScope{ServiceID: serviceB, Scopes: []string{"write"}})
	require.NoError(t, catalog.Seed(ctx, capabilities))
	require.NoError(t, repo.Create(ctx, both))
	require.NoError(t, repo.Create(ctx, onlyB))

	for _, tc := range []struct {
		serviceID id.ServiceID
		want      []id.PermissionSetID
	}{
		{serviceA, []id.PermissionSetID{both.ID}},
		{serviceB, []id.PermissionSetID{both.ID, onlyB.ID}},
		{serviceC, nil},
	} {
		listed, err := repo.List(ctx, tc.serviceID)
		require.NoError(t, err)
		ids := make([]id.PermissionSetID, len(listed))
		for i, ps := range listed {
			ids[i] = ps.ID
		}
		assert.ElementsMatch(t, tc.want, ids)
		count, err := repo.CountPermissionSetsForService(ctx, tc.serviceID)
		require.NoError(t, err)
		assert.Equal(t, len(tc.want), count)
	}
}
