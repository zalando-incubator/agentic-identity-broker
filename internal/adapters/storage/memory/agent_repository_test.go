package memory

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

func testPermissionSets() []storage.AgentPermissionSetEntry {
	return []storage.AgentPermissionSetEntry{{
		PermissionSetID: id.NewPermissionSetID(),
		RequirementType: storage.RequirementTypeOptional,
	}}
}

func TestAgentRepository_Create(t *testing.T) {
	ctx := context.Background()

	t.Run("success with generated ID", func(t *testing.T) {
		repo := NewAgentRepository()
		agent := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)
		assert.False(t, agent.ID.IsZero()) // ID should be generated

		// Verify agent was stored
		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		assert.Equal(t, agent.ClientID, retrieved.ClientID)
	})

	t.Run("success with provided ID", func(t *testing.T) {
		repo := NewAgentRepository()
		customID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a01")
		agent := &storage.Agent{
			ID:             customID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)
		assert.Equal(t, customID, agent.ID)
	})

	t.Run("duplicate ID conflict", func(t *testing.T) {
		repo := NewAgentRepository()
		dupID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a02")
		agent1 := &storage.Agent{
			ID:             dupID,
			ClientID:       ptr.To(id.ClientID("client-1")),
			DisplayName:    "Agent 1",
			Description:    "First agent",
			PermissionSets: testPermissionSets(),
		}
		agent2 := &storage.Agent{
			ID:             dupID,
			ClientID:       ptr.To(id.ClientID("client-2")),
			DisplayName:    "Agent 2",
			Description:    "Second agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent1)
		require.NoError(t, err)

		err = repo.Create(ctx, agent2)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already exists")
	})

	t.Run("duplicate client_id allowed (Feature 021: multiple agents share one upstream client_id)", func(t *testing.T) {
		repo := NewAgentRepository()
		agent1 := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("shared-upstream-client")),
			DisplayName:    "Agent 1",
			Description:    "First agent",
			PermissionSets: testPermissionSets(),
		}
		agent2 := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("shared-upstream-client")),
			DisplayName:    "Agent 2",
			Description:    "Second agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent1)
		require.NoError(t, err)

		// Feature 021: duplicate client_id must NOT return an error
		err = repo.Create(ctx, agent2)
		require.NoError(t, err, "multiple agents may share the same upstream client_id")
	})

	t.Run("validation failure", func(t *testing.T) {
		repo := NewAgentRepository()
		agent := &storage.Agent{
			ClientID: ptr.To(id.ClientID("test-client")),
			// Missing required DisplayName
			Description: "A test agent",
		}

		err := repo.Create(ctx, agent)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "validation failed")
	})
}

func TestAgentRepository_Get(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		repo := NewAgentRepository()
		testAgentID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a10")
		agent := &storage.Agent{
			ID:             testAgentID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, testAgentID)
		require.NoError(t, err)
		assert.Equal(t, testAgentID, retrieved.ID)
		assert.Equal(t, ptr.To(id.ClientID("test-client")), retrieved.ClientID)
	})

	t.Run("not found", func(t *testing.T) {
		repo := NewAgentRepository()

		retrieved, err := repo.Get(ctx, id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a99"))
		require.Error(t, err)
		assert.Nil(t, retrieved)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("returns copy prevents external mutation", func(t *testing.T) {
		repo := NewAgentRepository()
		testAgentID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a10")
		agent := &storage.Agent{
			ID:             testAgentID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Original Name",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		// Get and modify
		retrieved, err := repo.Get(ctx, testAgentID)
		require.NoError(t, err)
		retrieved.DisplayName = "Modified Name"

		// Original should be unchanged
		original, err := repo.Get(ctx, testAgentID)
		require.NoError(t, err)
		assert.Equal(t, "Original Name", original.DisplayName)
	})
}

func TestAgentRepository_GetByIDs_OmitsMissingAndCopies(t *testing.T) {
	ctx := context.Background()
	repo := NewAgentRepository()
	first := &storage.Agent{ID: id.NewAgentID(), DisplayName: "First", Description: "First agent", PermissionSets: testPermissionSets()}
	second := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Second", Description: "Second agent", PermissionSets: testPermissionSets()}
	require.NoError(t, repo.Create(ctx, first))
	require.NoError(t, repo.Create(ctx, second))

	agents, err := repo.GetByIDs(ctx, []id.AgentID{second.ID, id.NewAgentID(), first.ID, second.ID})
	require.NoError(t, err)
	require.Len(t, agents, 2)
	assert.Equal(t, []id.AgentID{second.ID, first.ID}, []id.AgentID{agents[0].ID, agents[1].ID})
	agents[0].DisplayName = "Changed"
	stored, err := repo.Get(ctx, second.ID)
	require.NoError(t, err)
	assert.Equal(t, "Second", stored.DisplayName)
}

func TestAgentRepository_Update(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		repo := NewAgentRepository()
		testAgentID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a10")
		agent := &storage.Agent{
			ID:             testAgentID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Original Name",
			Description:    "Original description",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		// Update
		agent.DisplayName = "Updated Name"
		agent.Description = "Updated description"
		err = repo.Update(ctx, agent)
		require.NoError(t, err)

		// Verify update
		updated, err := repo.Get(ctx, testAgentID)
		require.NoError(t, err)
		assert.Equal(t, "Updated Name", updated.DisplayName)
		assert.Equal(t, "Updated description", updated.Description)
	})

	t.Run("not found", func(t *testing.T) {
		repo := NewAgentRepository()
		agent := &storage.Agent{
			ID:             id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a99"),
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Update(ctx, agent)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("client_id shared on update (multi-agent mode)", func(t *testing.T) {
		// Feature 021: the repo no longer enforces client_id uniqueness on update.
		// Uniqueness is the app handler's responsibility (checkClientIDUniqueness).
		// Multiple agents may share the same upstream client_id.
		repo := NewAgentRepository()

		agent1 := &storage.Agent{
			ID:             id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a21"),
			ClientID:       ptr.To(id.ClientID("client-1")),
			DisplayName:    "Agent 1",
			Description:    "First agent",
			PermissionSets: testPermissionSets(),
		}
		agent2 := &storage.Agent{
			ID:             id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a22"),
			ClientID:       ptr.To(id.ClientID("client-2")),
			DisplayName:    "Agent 2",
			Description:    "Second agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent1)
		require.NoError(t, err)
		err = repo.Create(ctx, agent2)
		require.NoError(t, err)

		// Update agent2 to share agent1's client_id — allowed in multi-agent mode
		agent2.ClientID = ptr.To(id.ClientID("client-1"))
		err = repo.Update(ctx, agent2)
		require.NoError(t, err)

		// Both agents should be present in the index for "client-1"
		found, err := repo.GetByClientID(ctx, id.ClientID("client-1"))
		require.NoError(t, err)
		assert.NotNil(t, found)
	})

	t.Run("validation failure", func(t *testing.T) {
		repo := NewAgentRepository()
		testAgentID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a10")
		agent := &storage.Agent{
			ID:             testAgentID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		// Invalid update (empty description)
		agent.Description = ""
		err = repo.Update(ctx, agent)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "validation failed")
	})
}

func TestAgentRepository_Delete(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		repo := NewAgentRepository()
		testAgentID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a10")
		agent := &storage.Agent{
			ID:             testAgentID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		deleted, err := repo.Delete(ctx, testAgentID)
		require.NoError(t, err)
		assert.True(t, deleted)
		deleted, err = repo.Delete(ctx, testAgentID)
		require.NoError(t, err)
		assert.False(t, deleted)

		// Verify deletion
		_, err = repo.Get(ctx, testAgentID)
		require.Error(t, err)
	})

	t.Run("idempotent - nonexistent agent", func(t *testing.T) {
		repo := NewAgentRepository()

		deleted, err := repo.Delete(ctx, id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a99"))
		require.NoError(t, err) // Should not error
		assert.False(t, deleted)
	})

	t.Run("cleans up client_id index", func(t *testing.T) {
		repo := NewAgentRepository()
		testAgentID := id.MustParseAgentID("a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a10")
		agent := &storage.Agent{
			ID:             testAgentID,
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		deleted, err := repo.Delete(ctx, testAgentID)
		require.NoError(t, err)
		assert.True(t, deleted)

		// Should be able to reuse client_id
		newAgent := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "New Agent",
			Description:    "A new agent",
			PermissionSets: testPermissionSets(),
		}
		err = repo.Create(ctx, newAgent)
		require.NoError(t, err)
	})

	t.Run("cleans up client_uri index", func(t *testing.T) {
		repo := NewAgentRepository()
		agent := &storage.Agent{
			ClientURIs:     []string{"https://agent.example.com/client.json"},
			DisplayName:    "Test Agent",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}
		require.NoError(t, repo.Create(ctx, agent))
		deleted, err := repo.Delete(ctx, agent.ID)
		require.NoError(t, err)
		assert.True(t, deleted)
		assert.NotContains(t, repo.byClientURI, agent.ClientURIs[0])
		replacement := agent.Copy()
		replacement.ID = id.NewAgentID()
		require.NoError(t, repo.Create(ctx, replacement))
		found, err := repo.GetByClientURI(ctx, agent.ClientURIs[0])
		require.NoError(t, err)
		assert.Equal(t, replacement.ID, found.ID)
	})
}

func TestAgentRepository_Delete_Concurrent(t *testing.T) {
	repo := NewAgentRepository()
	ctx := context.Background()
	canonicalID := "deleted-agent"
	agent := &storage.Agent{
		ID:             id.NewAgentID(),
		CanonicalID:    &canonicalID,
		ClientID:       ptr.To(id.ClientID("shared-client")),
		DisplayName:    "Test Agent",
		Description:    "A test agent",
		PermissionSets: testPermissionSets(),
	}
	survivor := agent.Copy()
	survivor.ID = id.NewAgentID()
	survivor.CanonicalID = ptr.To("surviving-agent")
	require.NoError(t, repo.Create(ctx, agent))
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
			deleted, err := repo.Delete(ctx, agent.ID)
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
	assert.NotContains(t, repo.agents, agent.ID)
	assert.NotContains(t, repo.byCanonicalID, canonicalID)
	assert.Equal(t, []id.AgentID{survivor.ID}, repo.byClientID[*agent.ClientID])
	found, err := repo.GetByClientID(ctx, *agent.ClientID)
	require.NoError(t, err)
	assert.Equal(t, survivor, found)
	found, err = repo.GetByCanonicalID(ctx, *survivor.CanonicalID)
	require.NoError(t, err)
	assert.Equal(t, survivor, found)
}

func TestAgentRepository_MultipleAgentsShareClientID(t *testing.T) {
	ctx := context.Background()

	// Regression test for the byClientID 1:1 index bug (Feature 021):
	// When two agents share a ClientID and one is updated to use a new ClientID,
	// delete(byClientID, oldClientID) removes the *entire* index entry, making the
	// other agent invisible via GetByClientID even though its ClientID is unchanged.
	t.Run("GetByClientID returns remaining agent after sibling client_id is changed", func(t *testing.T) {
		repo := NewAgentRepository()

		alpha := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("shared-client")),
			DisplayName:    "Alpha Agent",
			Description:    "First agent sharing a client_id",
			PermissionSets: testPermissionSets(),
		}
		beta := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("shared-client")),
			DisplayName:    "Beta Agent",
			Description:    "Second agent sharing a client_id",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, alpha)
		require.NoError(t, err)

		// Feature 021: duplicate client_id is allowed
		err = repo.Create(ctx, beta)
		require.NoError(t, err, "multiple agents may share the same upstream client_id")

		// Update alpha to a distinct client_id — this triggers the bug:
		// delete(byClientID["shared-client"]) removes the ENTIRE entry,
		// making beta invisible to GetByClientID even though beta is unchanged.
		alpha.ClientID = ptr.To(id.ClientID("other-client"))
		err = repo.Update(ctx, alpha)
		require.NoError(t, err)

		// Beta must still be reachable by its original ClientID.
		retrieved, err := repo.GetByClientID(ctx, id.ClientID("shared-client"))
		require.NoError(t, err, "beta should still be findable by shared-client after alpha's client_id was changed")
		assert.Equal(t, beta.ID, retrieved.ID, "GetByClientID(shared-client) should return beta, not an error")
	})
}

func TestAgentRepository_List(t *testing.T) {
	ctx := context.Background()

	t.Run("returns all agents", func(t *testing.T) {
		repo := NewAgentRepository()

		agent1 := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("client-1")),
			DisplayName:    "Agent 1",
			Description:    "First agent",
			PermissionSets: testPermissionSets(),
		}
		agent2 := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("client-2")),
			DisplayName:    "Agent 2",
			Description:    "Second agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent1)
		require.NoError(t, err)
		err = repo.Create(ctx, agent2)
		require.NoError(t, err)

		agents, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Len(t, agents, 2)
	})

	t.Run("returns empty slice when no agents", func(t *testing.T) {
		repo := NewAgentRepository()

		agents, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Empty(t, agents)
		assert.NotNil(t, agents) // Should be empty slice, not nil
	})

	t.Run("returns copies prevent external mutation", func(t *testing.T) {
		repo := NewAgentRepository()
		agent := &storage.Agent{
			ClientID:       ptr.To(id.ClientID("test-client")),
			DisplayName:    "Original Name",
			Description:    "A test agent",
			PermissionSets: testPermissionSets(),
		}

		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		agents, err := repo.List(ctx)
		require.NoError(t, err)
		require.Len(t, agents, 1)

		// Modify returned agent
		agents[0].DisplayName = "Modified Name"

		// Original should be unchanged
		original, err := repo.Get(ctx, agents[0].ID)
		require.NoError(t, err)
		assert.Equal(t, "Original Name", original.DisplayName)
	})
}

func TestAgentRepository_GetByExternalID(t *testing.T) {
	ctx := context.Background()

	t.Run("exact matches only, including literal identifiers", func(t *testing.T) {
		repo := NewAgentRepository()
		shared := id.ExternalID("urn:example:ai-registry:agent:7f3a9c")
		other := id.ExternalID("urn:example:ai-registry:agent:other")
		canonical := "canonical-only"
		clientID := id.ClientID("client-only")
		agents := []*storage.Agent{
			{ExternalID: &shared, DisplayName: "Research Assistant", Description: "First deployment", PermissionSets: testPermissionSets()},
			{ExternalID: &other, DisplayName: "Other", Description: "Different external ID", PermissionSets: testPermissionSets()},
			{CanonicalID: &canonical, ClientID: &clientID, DisplayName: "No external ID", Description: "Other identifiers", PermissionSets: testPermissionSets()},
		}
		for _, agent := range agents {
			require.NoError(t, repo.Create(ctx, agent))
		}

		check := func(value id.ExternalID, expected ...id.AgentID) {
			t.Helper()
			found, err := repo.GetByExternalID(ctx, value)
			if len(expected) == 0 {
				require.ErrorIs(t, err, ports.ErrNotFound)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, found.ExternalID)
			assert.Equal(t, value, *found.ExternalID)
			assert.Equal(t, expected[0], found.ID)
		}
		check(shared, agents[0].ID)
		check(other, agents[1].ID)
		check(id.ExternalID("urn:example:ai-registry:agent:missing"))
		check(id.ExternalID("URN:EXAMPLE:AI-REGISTRY:AGENT:7F3A9C"))
		check(id.ExternalID(" " + string(shared)))
		check(id.ExternalID(canonical))
		check(id.ExternalID(clientID))
		check(id.ExternalID(agents[0].ID.String()))
		accented := id.ExternalID("urn:example:café")
		accentedAgent := &storage.Agent{ExternalID: &accented, DisplayName: "Accented", Description: "Unicode identifier", PermissionSets: testPermissionSets()}
		require.NoError(t, repo.Create(ctx, accentedAgent))
		check(accented, accentedAgent.ID)
		check(id.ExternalID("urn:example:cafe\u0301"))
	})

	t.Run("wildcards are ordinary characters", func(t *testing.T) {
		repo := NewAgentRepository()
		for _, value := range []id.ExternalID{"urn:example:*", "urn:example:%", "urn:example:_", "urn:example:?", "urn:example:literal"} {
			agent := &storage.Agent{ExternalID: &value, DisplayName: string(value), Description: "Literal identifier", PermissionSets: testPermissionSets()}
			require.NoError(t, repo.Create(ctx, agent))
			found, err := repo.GetByExternalID(ctx, value)
			require.NoError(t, err)
			assert.Equal(t, agent.ID, found.ID)
		}
	})

	t.Run("reads full independent copies and observes lifecycle", func(t *testing.T) {
		repo := NewAgentRepository()
		oldID := id.ExternalID("urn:example:old")
		newID := id.ExternalID("urn:example:new")
		canonical := "research-assistant"
		uri := "https://example.com/agent/client.json"
		agent := &storage.Agent{
			ExternalID: &oldID, CanonicalID: &canonical, DisplayName: "Original", Description: "Lookup copy",
			ClientURIs: []string{uri}, PermissionSets: testPermissionSets(),
		}
		_, err := repo.GetByExternalID(ctx, oldID)
		require.ErrorIs(t, err, ports.ErrNotFound)
		require.NoError(t, repo.Create(ctx, agent))
		found, err := repo.GetByExternalID(ctx, oldID)
		require.NoError(t, err)
		require.NotNil(t, found.ExternalID)
		require.NotNil(t, found.CanonicalID)
		require.Len(t, found.ClientURIs, 1)
		require.Len(t, found.PermissionSets, 1)
		assert.Equal(t, agent.ClientURIs, found.ClientURIs)
		assert.Equal(t, agent.PermissionSets, found.PermissionSets)
		found.DisplayName = "Changed"
		*found.ExternalID = id.ExternalID("modified")
		*found.CanonicalID = "modified"
		found.ClientURIs[0] = "https://example.com/changed.json"
		found.PermissionSets[0].RequirementType = storage.RequirementTypeMandatory

		again, err := repo.GetByExternalID(ctx, oldID)
		require.NoError(t, err)
		require.NotNil(t, again.ExternalID)
		require.NotNil(t, again.CanonicalID)
		assert.Equal(t, agent.ID, again.ID)
		assert.Equal(t, "Original", again.DisplayName)
		assert.Equal(t, oldID, *again.ExternalID)
		assert.Equal(t, canonical, *again.CanonicalID)
		assert.Equal(t, agent.ClientURIs, again.ClientURIs)
		assert.Equal(t, agent.PermissionSets, again.PermissionSets)

		agent.ExternalID = &newID
		require.NoError(t, repo.Update(ctx, agent))
		_, err = repo.GetByExternalID(ctx, oldID)
		require.ErrorIs(t, err, ports.ErrNotFound)
		moved, err := repo.GetByExternalID(ctx, newID)
		require.NoError(t, err)
		assert.Equal(t, agent.ID, moved.ID)

		deleted, err := repo.Delete(ctx, agent.ID)
		require.NoError(t, err)
		require.True(t, deleted)
		_, err = repo.GetByExternalID(ctx, newID)
		require.ErrorIs(t, err, ports.ErrNotFound)
	})
}

// T026b: Storage-layer mutual exclusivity — agent cannot have both ClientID and ClientURIs set.
func TestAgentRepository_Create_MutualExclusivity(t *testing.T) {
	ctx := context.Background()
	repo := NewAgentRepository()
	clientID := id.ClientID("upstream-client-id")

	agent := &storage.Agent{
		ClientID:    &clientID,
		ClientURIs:  []string{"https://agent.example.com/.well-known/openid-configuration"},
		DisplayName: "Ambiguous Agent",
		Description: "Both ClientID and ClientURIs set — must be rejected",
	}

	err := repo.Create(ctx, agent)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent validation failed")
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
}

func TestAgentRepository_Update_MutualExclusivity(t *testing.T) {
	ctx := context.Background()
	repo := NewAgentRepository()
	clientID := id.ClientID("upstream-client-id")

	// Create a valid proxy agent first
	agent := &storage.Agent{
		ClientID:       &clientID,
		DisplayName:    "Proxy Agent",
		Description:    "Valid proxy agent",
		PermissionSets: testPermissionSets(),
	}
	require.NoError(t, repo.Create(ctx, agent))

	// Update to add ClientURIs alongside existing ClientID — must be rejected
	agent.ClientURIs = []string{"https://agent.example.com/.well-known/openid-configuration"}
	err := repo.Update(ctx, agent)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agent validation failed")
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
}

func TestAgentRepository_GetByClientURIPattern(t *testing.T) {
	ctx := context.Background()
	repo := NewAgentRepository()
	newAgent := func(name, uri string) *storage.Agent {
		return &storage.Agent{DisplayName: name, Description: "CIMD pattern lookup test", ClientURIs: []string{uri}, PermissionSets: testPermissionSets()}
	}

	t.Run("resolves a concrete URL through a pattern", func(t *testing.T) {
		agent := newAgent("Pattern Agent", "https://chatgpt.com/oauth/codex/*/client.json")
		require.NoError(t, repo.Create(ctx, agent))

		resolved, err := repo.GetByClientURI(ctx, "https://chatgpt.com/oauth/codex/dIwd44EtAHp-/client.json")
		require.NoError(t, err)
		assert.Equal(t, agent.ID, resolved.ID)
	})

	t.Run("prefers an exact registration", func(t *testing.T) {
		pattern := newAgent("Matching Pattern Agent", "https://chatgpt.com/oauth/*/literal/client.json")
		exact := newAgent("Exact Agent", "https://chatgpt.com/oauth/codex/literal/client.json")
		require.NoError(t, repo.Create(ctx, pattern))
		require.NoError(t, repo.Create(ctx, exact))

		resolved, err := repo.GetByClientURI(ctx, "https://chatgpt.com/oauth/codex/literal/client.json")
		require.NoError(t, err)
		assert.Equal(t, exact.ID, resolved.ID)
	})

	t.Run("rejects patterns that resolve to different agents", func(t *testing.T) {
		first := newAgent("First Ambiguous Agent", "https://chatgpt.com/oauth/*/foo/client.json")
		second := newAgent("Second Ambiguous Agent", "https://chatgpt.com/oauth/test/*/client.json")
		require.NoError(t, repo.Create(ctx, first))
		require.NoError(t, repo.Create(ctx, second))

		_, err := repo.GetByClientURI(ctx, "https://chatgpt.com/oauth/test/foo/client.json")
		require.Error(t, err)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
	})
}

func TestAgentRepository_ListByPermissionSet(t *testing.T) {
	ctx := context.Background()
	repo := NewAgentRepository()
	setID := id.NewPermissionSetID()
	capabilityID := id.NewCapabilityID()
	declaring := &storage.Agent{
		ID: id.NewAgentID(), DisplayName: "Declaring", Description: "Declaring agent",
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: setID, RequirementType: storage.RequirementTypeMandatory, Capabilities: []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeMandatory}}},
		},
	}
	other := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Other", Description: "Other agent", PermissionSets: testPermissionSets()}
	require.NoError(t, repo.Create(ctx, declaring))
	require.NoError(t, repo.Create(ctx, other))

	agents, err := repo.ListByPermissionSet(ctx, setID)
	require.NoError(t, err)
	require.Len(t, agents, 1)
	assert.Equal(t, declaring.ID, agents[0].ID)
	assert.Equal(t, []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeMandatory}}, agents[0].PermissionSets[1].Capabilities)

	agents[0].PermissionSets[1].Capabilities[0].RequirementType = storage.RequirementTypeOptional
	stored, err := repo.Get(ctx, declaring.ID)
	require.NoError(t, err)
	assert.Equal(t, storage.RequirementTypeMandatory, stored.PermissionSets[1].Capabilities[0].RequirementType, "ListByPermissionSet returns copies")

	agents, err = repo.ListByPermissionSet(ctx, id.NewPermissionSetID())
	require.NoError(t, err)
	assert.Empty(t, agents)
}

func TestAgentRepository_ConsentGranularityRoundTrip(t *testing.T) {
	ctx := context.Background()
	repo := NewAgentRepository()
	explicit := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Ops Copilot", Description: "Incidents",
		PermissionSets: testPermissionSets(), ConsentGranularity: storage.ConsentGranularityCapabilities}
	omitted := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Docs Helper", Description: "Docs", PermissionSets: testPermissionSets()}
	require.NoError(t, repo.Create(ctx, explicit))
	require.NoError(t, repo.Create(ctx, omitted))

	got, err := repo.Get(ctx, explicit.ID)
	require.NoError(t, err)
	assert.Equal(t, storage.ConsentGranularityCapabilities, got.ConsentGranularity)
	got, err = repo.Get(ctx, omitted.ID)
	require.NoError(t, err)
	assert.Equal(t, storage.ConsentGranularityServices, got.ConsentGranularity, "an omitted value is derived")

	got.ConsentGranularity = storage.ConsentGranularityCapabilities
	require.NoError(t, repo.Update(ctx, got))
	listed, err := repo.List(ctx)
	require.NoError(t, err)
	for _, agent := range listed {
		assert.Equal(t, storage.ConsentGranularityCapabilities, agent.ConsentGranularity)
	}
	byIDs, err := repo.GetByIDs(ctx, []id.AgentID{explicit.ID, omitted.ID})
	require.NoError(t, err)
	require.Len(t, byIDs, 2)
	for _, agent := range byIDs {
		assert.Equal(t, storage.ConsentGranularityCapabilities, agent.ConsentGranularity)
	}
}
