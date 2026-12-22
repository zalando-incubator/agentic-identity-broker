//go:build integration
// +build integration

package postgres

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// TestAgentRepository_Get_EmitsSpan verifies that AgentRepository.Get emits an OTel span
// named "storage.get.agent" with db.system=postgresql attribute (T030).
// TDD Red Phase: this test must fail before T033 implements the child span.
func TestAgentRepository_Get_EmitsSpan(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	// Set up an in-memory SpanRecorder as the global TracerProvider
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(recorder),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		require.NoError(t, tp.Shutdown(context.Background()))
		otel.SetTracerProvider(prevTP)
	})

	repo := NewAgentRepository(adapter)
	ctx := context.Background()

	// Create an agent so Get can find it
	now := time.Now().UTC()
	agent := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ClientID:           ptr.To(id.ClientID("span-test-client")),
		DisplayName:        "Span Test Agent",
		Description:        "Agent for span testing",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	attachTestPermissionSet(t, adapter, agent)
	err := repo.Create(ctx, agent)
	require.NoError(t, err)

	// Call Get — should emit a span named "storage.get.agent"
	_, err = repo.Get(ctx, agent.ID)
	require.NoError(t, err)

	// Flush spans
	require.NoError(t, tp.ForceFlush(ctx))

	// Assert span was emitted
	ended := recorder.Ended()
	require.NotEmpty(t, ended, "expected at least one span to be recorded")

	var foundSpan bool
	for _, span := range ended {
		if span.Name() == "storage.get.agent" {
			foundSpan = true
			// Verify db.system=postgresql attribute
			foundAttr := false
			for _, attr := range span.Attributes() {
				if string(attr.Key) == "db.system" && attr.Value.AsString() == "postgresql" {
					foundAttr = true
					break
				}
			}
			assert.True(t, foundAttr, "expected span to have attribute db.system=postgresql")
			break
		}
	}
	assert.True(t, foundSpan, "expected a span named 'storage.get.agent' to be recorded")
}

// TestAgentRepository_Get_SpanResult checks the span of each way a real query can end.
func TestAgentRepository_Get_SpanResult(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)
	ctx := context.Background()
	now := time.Now().UTC()
	agent := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ClientID:           ptr.To(id.ClientID("span-result-client")),
		DisplayName:        "Span Result Agent",
		Description:        "Agent for span result testing",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	attachTestPermissionSet(t, adapter, agent)
	require.NoError(t, repo.Create(ctx, agent))

	getAgentSpan := func(t *testing.T, ctx context.Context, agentID id.AgentID) (sdktrace.ReadOnlySpan, error) {
		t.Helper()
		recorder := recordStorageSpans(t)
		_, err := repo.Get(ctx, agentID)
		for _, span := range recorder.Ended() {
			if span.Name() == "storage.get.agent" {
				return span, err
			}
		}
		require.Fail(t, "expected a storage.get.agent span")
		return nil, err
	}

	t.Run("found", func(t *testing.T) {
		span, err := getAgentSpan(t, ctx, agent.ID)
		require.NoError(t, err)
		assertStorageSpanResult(t, span, codes.Unset, "", "")
	})

	t.Run("not found", func(t *testing.T) {
		span, err := getAgentSpan(t, ctx, id.NewAgentID())
		require.Error(t, err)
		assertStorageSpanResult(t, span, codes.Unset, "", "not_found")
	})

	t.Run("canceled by the caller", func(t *testing.T) {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		span, err := getAgentSpan(t, canceled, agent.ID)
		require.Error(t, err)
		assertStorageSpanResult(t, span, codes.Unset, "", "canceled")
	})

	// blockAgentQueries makes the next read of the agents table wait until the test ends.
	blockAgentQueries := func(t *testing.T) {
		t.Helper()
		tx, err := adapter.db.BeginTx(ctx, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = tx.Rollback() })
		_, err = tx.ExecContext(ctx, `LOCK TABLE agents IN ACCESS EXCLUSIVE MODE`)
		require.NoError(t, err)
	}

	t.Run("canceled while the query runs", func(t *testing.T) {
		blockAgentQueries(t)
		running, cancel := context.WithCancel(ctx)
		defer cancel()
		time.AfterFunc(100*time.Millisecond, cancel)
		span, err := getAgentSpan(t, running, agent.ID)
		require.Error(t, err)
		assertStorageSpanResult(t, span, codes.Unset, "", "canceled")
	})

	t.Run("query exceeds the read timeout", func(t *testing.T) {
		blockAgentQueries(t)
		readTimeout := adapter.timeouts.Read
		adapter.timeouts.Read = 100 * time.Millisecond
		t.Cleanup(func() { adapter.timeouts.Read = readTimeout })
		span, err := getAgentSpan(t, ctx, agent.ID)
		require.Error(t, err)
		assertStorageSpanResult(t, span, codes.Error, "timeout", "")
	})

	t.Run("query exceeds the statement timeout", func(t *testing.T) {
		var database string
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database))
		_, err := adapter.db.ExecContext(ctx, `ALTER DATABASE "`+database+`" SET statement_timeout = '100ms'`)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := adapter.db.ExecContext(ctx, `ALTER DATABASE "`+database+`" RESET statement_timeout`)
			require.NoError(t, err)
		})
		adapter.db.SetMaxIdleConns(0) // The setting only applies to new connections.
		blockAgentQueries(t)
		span, err := getAgentSpan(t, ctx, agent.ID)
		require.Error(t, err)
		assertStorageSpanResult(t, span, codes.Error, "timeout", "")
	})

	t.Run("database unavailable", func(t *testing.T) {
		require.NoError(t, adapter.db.Close())
		span, err := getAgentSpan(t, ctx, agent.ID)
		require.Error(t, err)
		assertStorageSpanResult(t, span, codes.Error, "connection", "")
	})
}

// TestAgentRepository_UndecodableStoredValue checks that a stored value that cannot be decoded is
// reported as a failure, not as rejected input.
func TestAgentRepository_UndecodableStoredValue(t *testing.T) {
	const (
		clientID  = id.ClientID("undecodable-client")
		clientURI = "https://example.com/undecodable-client"
	)
	corruptions := map[string]string{
		"service_requirements": `UPDATE agents SET service_requirements = '"not a list"'`,
		"permission_sets":      `UPDATE agents SET permission_sets = '"not a list"'`,
	}

	for column, corrupt := range corruptions {
		t.Run(column, func(t *testing.T) {
			adapter, cleanup := setupAgentTestDB(t)
			defer cleanup()

			repo := NewAgentRepository(adapter)
			ctx := context.Background()
			now := time.Now().UTC()
			withClientID := &storage.Agent{ClientID: ptr.To(clientID), DisplayName: "Client ID", Description: "Client ID", CreatedAt: now, UpdatedAt: now, ConsentGranularity: storage.ConsentGranularityServices}
			withClientURI := &storage.Agent{ClientURIs: []string{clientURI}, DisplayName: "Client URI", Description: "Client URI", CreatedAt: now, UpdatedAt: now, ConsentGranularity: storage.ConsentGranularityServices}
			for _, agent := range []*storage.Agent{withClientID, withClientURI} {
				attachTestPermissionSet(t, adapter, agent)
				require.NoError(t, repo.Create(ctx, agent))
			}
			_, err := adapter.db.ExecContext(ctx, corrupt)
			require.NoError(t, err)

			recorder := recordStorageSpans(t)
			_, err = repo.Get(ctx, withClientID.ID)
			assertStorageErrorKind(t, err, "GetAgent", storage.ErrorKindUnknown)
			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.get.agent"), codes.Error, "unknown", "")

			_, err = repo.GetByClientID(ctx, clientID)
			assertStorageErrorKind(t, err, "GetAgentByClientID", storage.ErrorKindUnknown)
			_, err = repo.GetByClientURI(ctx, clientURI)
			assertStorageErrorKind(t, err, "GetAgentByClientURI", storage.ErrorKindUnknown)
			_, err = repo.List(ctx)
			assertStorageErrorKind(t, err, "ListAgents", storage.ErrorKindUnknown)
		})
	}
}

// setupAgentTestDB creates an isolated migrated test database backed by the shared PostgreSQL server.
func setupAgentTestDB(t *testing.T) (*Adapter, func()) {
	t.Helper()
	return setupMigratedAdapter(t)
}

func TestAgentRepository_BasicCRUD(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)
	ctx := context.Background()
	createAgent := func(t *testing.T, agent *storage.Agent) error {
		t.Helper()
		attachTestPermissionSet(t, adapter, agent)
		return repo.Create(ctx, agent)
	}

	t.Run("Create", func(t *testing.T) {
		t.Run("successful creation", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-create-client-1")),
				DisplayName:        "Test Agent",
				Description:        "Test agent description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			err := createAgent(t, agent)
			require.NoError(t, err)
			assert.NotEmpty(t, agent.ID, "ID should be generated")

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, agent.ClientID, retrieved.ClientID)
			assert.Equal(t, agent.DisplayName, retrieved.DisplayName)
			assert.Equal(t, agent.Description, retrieved.Description)
		})

		t.Run("with optional fields", func(t *testing.T) {
			now := time.Now().UTC()
			externalID := id.ExternalID("ext-123")
			govURL := "https://example.com/governance"
			docURL := "https://example.com/docs"
			agentURL := "https://example.com/agent"

			agent := &storage.Agent{
				ConsentGranularity:   storage.ConsentGranularityServices,
				ClientID:             ptr.To(id.ClientID("basic-create-client-2")),
				ExternalID:           &externalID,
				DisplayName:          "Test Agent 2",
				Description:          "Test agent with optional fields",
				GovernanceURL:        &govURL,
				UserDocumentationURL: &docURL,
				AgentInterfaceURL:    &agentURL,
				CreatedAt:            now,
				UpdatedAt:            now,
			}

			err := createAgent(t, agent)
			require.NoError(t, err)

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, id.ExternalID(externalID), *retrieved.ExternalID)
			assert.Equal(t, govURL, *retrieved.GovernanceURL)
			assert.Equal(t, docURL, *retrieved.UserDocumentationURL)
			assert.Equal(t, agentURL, *retrieved.AgentInterfaceURL)
		})

		t.Run("duplicate client_id", func(t *testing.T) {
			now := time.Now().UTC()
			sharedClientID := id.ClientID("basic-duplicate-client")
			agent1 := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           &sharedClientID,
				DisplayName:        "Agent 1",
				Description:        "First agent",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent1))

			agent2 := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           &sharedClientID,
				DisplayName:        "Agent 2",
				Description:        "Second agent",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			err := createAgent(t, agent2)
			require.NoError(t, err)
			assert.NotEqual(t, agent1.ID, agent2.ID, "both agents must have distinct IDs")
		})

		t.Run("validation failure - blank client_id", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("")),
				DisplayName:        "Test Agent",
				Description:        "Test description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			err := repo.Create(ctx, agent)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		})

		t.Run("validation failure - empty display_name", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-create-client-3")),
				DisplayName:        "",
				Description:        "Test description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			err := repo.Create(ctx, agent)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		})

		t.Run("validation failure - invalid URL", func(t *testing.T) {
			now := time.Now().UTC()
			invalidURL := "not-a-url"
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-create-client-4")),
				DisplayName:        "Test Agent",
				Description:        "Test description",
				GovernanceURL:      &invalidURL,
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			err := repo.Create(ctx, agent)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		})
	})

	t.Run("Get", func(t *testing.T) {
		t.Run("existing agent", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-get-client")),
				DisplayName:        "Get Test Agent",
				Description:        "Agent for get testing",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			require.NoError(t, createAgent(t, agent))

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, agent.ID, retrieved.ID)
			assert.Equal(t, agent.ClientID, retrieved.ClientID)
			assert.Equal(t, agent.DisplayName, retrieved.DisplayName)
		})

		t.Run("non-existent agent", func(t *testing.T) {
			retrieved, err := repo.Get(ctx, id.MustParseAgentID("00000000-0000-0000-0000-000000000001"))
			require.Error(t, err)
			assert.Nil(t, retrieved)

			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("empty ID", func(t *testing.T) {
			retrieved, err := repo.Get(ctx, id.AgentID{})
			require.Error(t, err)
			assert.Nil(t, retrieved)

			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		})

		t.Run("returns copy prevents mutation", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-mutation-client")),
				DisplayName:        "Mutation Test",
				Description:        "Test mutation protection",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			require.NoError(t, createAgent(t, agent))

			retrieved1, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			retrieved1.DisplayName = "Modified Name"

			retrieved2, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, "Mutation Test", retrieved2.DisplayName)
			assert.NotEqual(t, retrieved1.DisplayName, retrieved2.DisplayName)
		})
	})

	t.Run("Update", func(t *testing.T) {
		t.Run("successful update", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-update-client")),
				DisplayName:        "Original Name",
				Description:        "Original description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent))

			agent.DisplayName = "Updated Name"
			agent.Description = "Updated description"
			agent.UpdatedAt = time.Now().UTC()

			err := repo.Update(ctx, agent)
			require.NoError(t, err)

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, "Updated Name", retrieved.DisplayName)
			assert.Equal(t, "Updated description", retrieved.Description)
		})

		t.Run("update with client_id change", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-update-original-client-id")),
				DisplayName:        "Test Agent",
				Description:        "Test description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent))

			agent.ClientID = ptr.To(id.ClientID("basic-update-new-client-id"))
			agent.UpdatedAt = time.Now().UTC()

			err := repo.Update(ctx, agent)
			require.NoError(t, err)

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, ptr.To(id.ClientID("basic-update-new-client-id")), retrieved.ClientID)
		})

		t.Run("update non-existent agent", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ID:                 id.MustParseAgentID("00000000-0000-0000-0000-000000000002"),
				ClientID:           ptr.To(id.ClientID("basic-update-missing-client")),
				DisplayName:        "Test Agent",
				Description:        "Test description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			attachTestPermissionSet(t, adapter, agent)
			err := repo.Update(ctx, agent)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("update with duplicate client_id", func(t *testing.T) {
			now := time.Now().UTC()
			sharedClientID := id.ClientID("basic-update-shared-client")
			agent1 := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           &sharedClientID,
				DisplayName:        "Agent 1",
				Description:        "First agent",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent1))

			agent2 := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-update-second-client")),
				DisplayName:        "Agent 2",
				Description:        "Second agent",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent2))

			agent2.ClientID = &sharedClientID
			err := repo.Update(ctx, agent2)
			require.NoError(t, err)

			retrieved, err := repo.Get(ctx, agent2.ID)
			require.NoError(t, err)
			assert.Equal(t, &sharedClientID, retrieved.ClientID)
		})

		t.Run("validation failure on update", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-update-validation-client")),
				DisplayName:        "Test Agent",
				Description:        "Test description",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent))

			agent.DisplayName = ""
			err := repo.Update(ctx, agent)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		})
	})

	t.Run("Delete", func(t *testing.T) {
		t.Run("successful deletion", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           ptr.To(id.ClientID("basic-delete-client")),
				DisplayName:        "Delete Test Agent",
				Description:        "Agent for delete testing",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			require.NoError(t, createAgent(t, agent))

			deleted, err := repo.Delete(ctx, agent.ID)
			require.NoError(t, err)
			assert.True(t, deleted)
			deleted, err = repo.Delete(ctx, agent.ID)
			require.NoError(t, err)
			assert.False(t, deleted)

			_, err = repo.Get(ctx, agent.ID)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("idempotent deletion", func(t *testing.T) {
			deleted, err := repo.Delete(ctx, id.MustParseAgentID("00000000-0000-0000-0000-000000000003"))
			require.NoError(t, err)
			assert.False(t, deleted)
		})

		t.Run("empty ID validation", func(t *testing.T) {
			deleted, err := repo.Delete(ctx, id.AgentID{})
			require.Error(t, err)
			assert.False(t, deleted)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		})
	})
}

func TestAgentRepository_CIMD(t *testing.T) {
	adapter, cleanup := setupAgentTestDBWithCIMD(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)
	ctx := context.Background()

	t.Run("ClientURIs", func(t *testing.T) {
		t.Run("round-trip through Create and Get", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "CIMD Create/Get Agent",
				Description:        "Tests ClientURIs round-trip",
				ClientURIs:         []string{"https://example.com/client1"},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent)
			require.NoError(t, repo.Create(ctx, agent))

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.ElementsMatch(t, agent.ClientURIs, retrieved.ClientURIs)
		})

		t.Run("round-trip through Create and List", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "CIMD List Agent",
				Description:        "Tests ClientURIs in List",
				ClientURIs:         []string{"https://example.com/list-client1"},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent)
			require.NoError(t, repo.Create(ctx, agent))

			agents, err := repo.List(ctx)
			require.NoError(t, err)
			var found *storage.Agent
			for _, a := range agents {
				if a.ID == agent.ID {
					found = a
					break
				}
			}
			require.NotNil(t, found)
			assert.Equal(t, agent.ClientURIs, found.ClientURIs)
		})

		t.Run("round-trip through Update and Get", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "CIMD Update Agent",
				Description:        "Tests ClientURIs update",
				ClientURIs:         []string{"https://example.com/update-original"},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent)
			require.NoError(t, repo.Create(ctx, agent))

			agent.ClientURIs = []string{"https://example.com/update-new"}
			agent.UpdatedAt = time.Now().UTC()
			require.NoError(t, repo.Update(ctx, agent))

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, []string{"https://example.com/update-new"}, retrieved.ClientURIs)
		})

		t.Run("GetByClientID returns empty ClientURIs for proxy agent", func(t *testing.T) {
			now := time.Now().UTC()
			clientID := id.ClientID("proxy-getclientid-client")
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				ClientID:           &clientID,
				DisplayName:        "Proxy GetByClientID Agent",
				Description:        "Tests GetByClientID returns empty ClientURIs for proxy agents",
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent)
			require.NoError(t, repo.Create(ctx, agent))

			retrieved, err := repo.GetByClientID(ctx, clientID)
			require.NoError(t, err)
			assert.Empty(t, retrieved.ClientURIs)
		})
	})

	t.Run("GetByClientURI", func(t *testing.T) {
		t.Run("returns agent with ClientURIs populated", func(t *testing.T) {
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "CIMD GetByClientURI Agent",
				Description:        "Tests GetByClientURI",
				ClientURIs:         []string{"https://example.com/lookup-uri"},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent)
			require.NoError(t, repo.Create(ctx, agent))

			retrieved, err := repo.GetByClientURI(ctx, "https://example.com/lookup-uri")
			require.NoError(t, err)
			assert.Equal(t, agent.ID, retrieved.ID)
			assert.ElementsMatch(t, agent.ClientURIs, retrieved.ClientURIs)
		})

		t.Run("returns not-found for unregistered URI", func(t *testing.T) {
			_, err := repo.GetByClientURI(ctx, "https://example.com/not-registered")
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		})

		t.Run("duplicate URI on Create rolls back entire operation", func(t *testing.T) {
			now := time.Now().UTC()
			sharedURI := "https://example.com/conflict-uri"
			agent1 := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "Conflict Agent 1",
				Description:        "Agent with the URI that will conflict",
				ClientURIs:         []string{sharedURI},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent1)
			require.NoError(t, repo.Create(ctx, agent1))

			agent2 := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "Conflict Agent 2",
				Description:        "Agent that conflicts on URI",
				ClientURIs:         []string{sharedURI},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent2)
			err := repo.Create(ctx, agent2)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)

			_, getErr := repo.Get(ctx, agent2.ID)
			require.Error(t, getErr)
			conflictStorageErr, ok := getErr.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindNotFound, conflictStorageErr.Kind)
		})

		t.Run("duplicate URI on Update rolls back entire operation", func(t *testing.T) {
			now := time.Now().UTC()
			uri1 := "https://example.com/update-conflict-uri1"
			uri2 := "https://example.com/update-conflict-uri2"
			agentA := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "Update Conflict Agent A",
				Description:        "Holds URI1 permanently",
				ClientURIs:         []string{uri1},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agentA)
			require.NoError(t, repo.Create(ctx, agentA))

			agentB := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "Update Conflict Agent B",
				Description:        "Tries to steal URI1 on update",
				ClientURIs:         []string{uri2},
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agentB)
			require.NoError(t, repo.Create(ctx, agentB))

			agentB.ClientURIs = []string{uri1}
			agentB.UpdatedAt = time.Now().UTC()
			err := repo.Update(ctx, agentB)
			require.Error(t, err)
			storageErr, ok := err.(*storage.StorageError)
			require.True(t, ok)
			assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)

			retrieved, getErr := repo.Get(ctx, agentB.ID)
			require.NoError(t, getErr)
			assert.Equal(t, []string{uri2}, retrieved.ClientURIs)
		})
	})
	t.Run("RedirectURIs", func(t *testing.T) {
		t.Run("private-use redirect URIs round-trip through Create, Get, and Update", func(t *testing.T) {
			redirectURIs := []string{
				"github-app://oauth/callback",
				"com.example.app:/oauth2redirect/example-provider",
				"http://127.0.0.1/callback",
			}
			now := time.Now().UTC()
			agent := &storage.Agent{
				ConsentGranularity: storage.ConsentGranularityServices,
				DisplayName:        "Native CIMD Agent",
				Description:        "Tests private-use redirect URI persistence",
				ClientURIs:         []string{"https://example.com/native-client"},
				RedirectURIs:       redirectURIs,
				CreatedAt:          now,
				UpdatedAt:          now,
			}
			attachTestPermissionSet(t, adapter, agent)
			require.NoError(t, repo.Create(ctx, agent))

			retrieved, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, redirectURIs, retrieved.RedirectURIs)

			reversed := []string{redirectURIs[2], redirectURIs[1], redirectURIs[0]}
			agent.RedirectURIs = reversed
			agent.UpdatedAt = time.Now().UTC()
			require.NoError(t, repo.Update(ctx, agent))

			retrieved, err = repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			assert.Equal(t, reversed, retrieved.RedirectURIs)
		})
	})

}

func TestAgentRepository_List_Empty(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)

	agents, err := repo.List(context.Background())
	require.NoError(t, err)
	assert.Empty(t, agents)
}

func TestAgentRepository_GetByIDs(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	first := createTestAgent(t, adapter)
	second := createTestAgent(t, adapter)
	second.ClientID = nil
	second.ClientURIs = []string{"https://client.example.com/metadata.json"}
	require.NoError(t, repo.Update(ctx, second))

	agents, err := repo.GetByIDs(ctx, []id.AgentID{second.ID, id.NewAgentID(), first.ID, second.ID})
	require.NoError(t, err)
	require.Len(t, agents, 2)
	assert.Equal(t, second.ID, agents[0].ID)
	assert.Equal(t, second.ClientURIs, agents[0].ClientURIs)
	assert.Equal(t, first.ID, agents[1].ID)
	assert.Equal(t, first.PermissionSets, agents[1].PermissionSets)
}

func TestAgentRepository_List(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)
	ctx := context.Background()

	t.Run("list multiple agents", func(t *testing.T) {
		before, err := repo.List(ctx)
		require.NoError(t, err)

		now := time.Now().UTC()

		// Create multiple agents
		agent1 := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           ptr.To(id.ClientID("list-client-1")),
			DisplayName:        "Agent 1",
			Description:        "First agent",
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		attachTestPermissionSet(t, adapter, agent1)
		err = repo.Create(ctx, agent1)
		require.NoError(t, err)

		agent2 := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           ptr.To(id.ClientID("list-client-2")),
			DisplayName:        "Agent 2",
			Description:        "Second agent",
			CreatedAt:          now.Add(1 * time.Second),
			UpdatedAt:          now.Add(1 * time.Second),
		}
		attachTestPermissionSet(t, adapter, agent2)
		err = repo.Create(ctx, agent2)
		require.NoError(t, err)

		agent3 := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           ptr.To(id.ClientID("list-client-3")),
			DisplayName:        "Agent 3",
			Description:        "Third agent",
			CreatedAt:          now.Add(2 * time.Second),
			UpdatedAt:          now.Add(2 * time.Second),
		}
		attachTestPermissionSet(t, adapter, agent3)
		err = repo.Create(ctx, agent3)
		require.NoError(t, err)

		// List all agents
		agents, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Len(t, agents, len(before)+3)

		// Verify order (should be DESC by created_at)
		assert.Equal(t, agent3.ID, agents[0].ID)
		assert.Equal(t, agent2.ID, agents[1].ID)
		assert.Equal(t, agent1.ID, agents[2].ID)
	})

	t.Run("returns copies prevent mutation", func(t *testing.T) {
		now := time.Now().UTC()
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           ptr.To(id.ClientID("list-mutation-client")),
			DisplayName:        "Mutation Test",
			Description:        "Test mutation protection",
			CreatedAt:          now,
			UpdatedAt:          now,
		}

		attachTestPermissionSet(t, adapter, agent)
		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		agents1, err := repo.List(ctx)
		require.NoError(t, err)
		require.NotEmpty(t, agents1)

		// Mutate list item
		for _, a := range agents1 {
			if a.ID == agent.ID {
				a.DisplayName = "Modified Name"
			}
		}

		// List again and verify original is unchanged
		agents2, err := repo.List(ctx)
		require.NoError(t, err)
		for _, a := range agents2 {
			if a.ID == agent.ID {
				assert.Equal(t, "Mutation Test", a.DisplayName)
			}
		}
	})
}

func TestAgentRepository_ExternalIDFormat(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	valid := &storage.Agent{DisplayName: "Valid", Description: "Definition", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(), ConsentGranularity: storage.ConsentGranularityServices}
	attachTestPermissionSet(t, adapter, valid)
	require.NoError(t, repo.Create(ctx, valid))
	before, err := repo.Get(ctx, valid.ID)
	require.NoError(t, err)
	for _, value := range []id.ExternalID{"bad\x00id", "\xff", id.ExternalID(strings.Repeat("界", 256))} {
		t.Run(string(value), func(t *testing.T) {
			candidate := valid.Copy()
			candidate.ID = id.NewAgentID()
			candidate.ExternalID = &value
			require.Error(t, repo.Create(ctx, candidate))
			candidate.ID = valid.ID
			require.Error(t, repo.Update(ctx, candidate))
			actual, err := repo.Get(ctx, valid.ID)
			require.NoError(t, err)
			require.Equal(t, before, actual)
		})
	}
}

func TestAgentRepository_GetByExternalID(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	missing, err := repo.GetByExternalID(ctx, "missing-registry-entry")
	require.Nil(t, missing)
	require.ErrorIs(t, err, ports.ErrNotFound)

	newAgent := func(t *testing.T, name string, externalID *id.ExternalID) *storage.Agent {
		t.Helper()
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ExternalID:         externalID, DisplayName: name, Description: "External ID lookup test",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		attachTestPermissionSet(t, adapter, agent)
		require.NoError(t, repo.Create(ctx, agent))
		return agent
	}
	check := func(t *testing.T, value id.ExternalID, expected ...id.AgentID) *storage.Agent {
		t.Helper()
		found, err := repo.GetByExternalID(ctx, value)
		if len(expected) == 0 {
			require.ErrorIs(t, err, ports.ErrNotFound)
			return nil
		}
		require.NoError(t, err)
		require.NotNil(t, found.ExternalID)
		assert.Equal(t, value, *found.ExternalID)
		assert.Equal(t, expected[0], found.ID)
		return found
	}

	t.Run("zero or one exact match with full representation", func(t *testing.T) {
		shared := id.ExternalID("urn:example:ai-registry:agent:7f3a9c")
		other := id.ExternalID("urn:example:ai-registry:agent:other")
		first := newAgent(t, "Research Assistant", &shared)
		first.ClientURIs = []string{"https://example.com/research/client.json"}
		require.NoError(t, repo.Update(ctx, first))
		different := newAgent(t, "Other", &other)
		canonical := "canonical-only"
		clientID := id.ClientID("client-only")
		withoutExternalID := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			CanonicalID:        &canonical, ClientID: &clientID, DisplayName: "No external ID", Description: "Other identifiers",
			CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		}
		attachTestPermissionSet(t, adapter, withoutExternalID)
		require.NoError(t, repo.Create(ctx, withoutExternalID))

		found := check(t, shared, first.ID)
		assert.Equal(t, first.ClientURIs, found.ClientURIs)
		assert.Equal(t, first.PermissionSets, found.PermissionSets)
		check(t, other, different.ID)
		check(t, id.ExternalID("urn:example:ai-registry:agent:missing"))
		check(t, id.ExternalID("URN:EXAMPLE:AI-REGISTRY:AGENT:7F3A9C"))
		check(t, id.ExternalID(" "+string(shared)))
		check(t, id.ExternalID(canonical))
		check(t, id.ExternalID(clientID.String()))
		check(t, id.ExternalID(first.ID.String()))
		accented := id.ExternalID("urn:example:café")
		accentedAgent := newAgent(t, "Accented", &accented)
		check(t, accented, accentedAgent.ID)
		check(t, id.ExternalID("urn:example:cafe\u0301"))
	})

	t.Run("wildcards and regular-expression metacharacters remain literal", func(t *testing.T) {
		for _, value := range []id.ExternalID{"urn:example:*", "urn:example:%", "urn:example:_", "urn:example:?", "urn:example:literal"} {
			agent := newAgent(t, string(value), &value)
			check(t, value, agent.ID)
		}
	})

	t.Run("created, updated and deleted state is visible on the next lookup", func(t *testing.T) {
		oldID := id.ExternalID("urn:example:old")
		newID := id.ExternalID("urn:example:new")
		check(t, oldID)
		agent := newAgent(t, "Lifecycle", &oldID)
		check(t, oldID, agent.ID)
		agent.ExternalID = &newID
		agent.UpdatedAt = time.Now().UTC()
		require.NoError(t, repo.Update(ctx, agent))
		check(t, oldID)
		check(t, newID, agent.ID)
		deleted, err := repo.Delete(ctx, agent.ID)
		require.NoError(t, err)
		require.True(t, deleted)
		check(t, newID)
	})
}

// TestAgentRepository_PermissionSets_RoundTrip verifies that permission_sets
// are persisted and retrieved correctly through Create, Update, Get, List,
// and GetByClientID. Create/Update call verifyPermissionSetExistenceInTx, so
// permission_sets rows must be seeded before the test references their IDs.
func TestAgentRepository_PermissionSets_RoundTrip(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)
	ctx := context.Background()

	psID1 := id.NewPermissionSetID()
	psID2 := id.NewPermissionSetID()

	// Seed permission_sets rows so verifyPermissionSetExistenceInTx can find them.
	_, err := adapter.db.ExecContext(ctx, `
		INSERT INTO permission_sets (id, name, description, created_at, updated_at)
		VALUES ($1, 'PS One', 'Test permission set one', NOW(), NOW()),
		       ($2, 'PS Two', 'Test permission set two', NOW(), NOW())
	`, psID1.String(), psID2.String())
	require.NoError(t, err, "failed to seed permission_sets for round-trip test")

	now := time.Now().UTC()
	psRoundtripClientID := id.ClientID("ps-roundtrip-client")
	agent := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ClientID:           &psRoundtripClientID,
		DisplayName:        "Permission Sets Round-trip",
		Description:        "Agent to verify permission_sets persistence",
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: psID1, RequirementType: storage.RequirementTypeMandatory},
			{PermissionSetID: psID2, RequirementType: storage.RequirementTypeOptional},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}

	t.Run("Create preserves permission_sets", func(t *testing.T) {
		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		require.Len(t, retrieved.PermissionSets, 2)
		assert.Equal(t, psID1, retrieved.PermissionSets[0].PermissionSetID)
		assert.Equal(t, storage.RequirementTypeMandatory, retrieved.PermissionSets[0].RequirementType)
		assert.Equal(t, psID2, retrieved.PermissionSets[1].PermissionSetID)
		assert.Equal(t, storage.RequirementTypeOptional, retrieved.PermissionSets[1].RequirementType)
	})

	t.Run("List returns permission_sets", func(t *testing.T) {
		agents, err := repo.List(ctx)
		require.NoError(t, err)
		var found *storage.Agent
		for _, a := range agents {
			if a.ID == agent.ID {
				found = a
				break
			}
		}
		require.NotNil(t, found)
		require.Len(t, found.PermissionSets, 2)
		assert.Equal(t, psID1, found.PermissionSets[0].PermissionSetID)
	})

	t.Run("GetByClientID returns permission_sets", func(t *testing.T) {
		retrieved, err := repo.GetByClientID(ctx, *agent.ClientID)
		require.NoError(t, err)
		require.Len(t, retrieved.PermissionSets, 2)
		assert.Equal(t, psID1, retrieved.PermissionSets[0].PermissionSetID)
	})

	t.Run("Update replaces permission_sets", func(t *testing.T) {
		psID3 := id.NewPermissionSetID()

		_, err := adapter.db.ExecContext(ctx, `
			INSERT INTO permission_sets (id, name, description, created_at, updated_at)
			VALUES ($1, 'PS Three', 'Test permission set three', NOW(), NOW())
		`, psID3.String())
		require.NoError(t, err, "failed to seed psID3 for update subtest")

		updated := agent.Copy()
		updated.PermissionSets = []storage.AgentPermissionSetEntry{
			{PermissionSetID: psID3, RequirementType: storage.RequirementTypeMandatory},
		}
		updated.UpdatedAt = time.Now().UTC()

		err = repo.Update(ctx, updated)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		require.Len(t, retrieved.PermissionSets, 1)
		assert.Equal(t, psID3, retrieved.PermissionSets[0].PermissionSetID)

		agents, err := repo.List(ctx)
		require.NoError(t, err)
		var foundInList *storage.Agent
		for _, a := range agents {
			if a.ID == agent.ID {
				foundInList = a
				break
			}
		}
		require.NotNil(t, foundInList)
		require.Len(t, foundInList.PermissionSets, 1)
		assert.Equal(t, psID3, foundInList.PermissionSets[0].PermissionSetID)

		byClientID, err := repo.GetByClientID(ctx, *agent.ClientID)
		require.NoError(t, err)
		require.Len(t, byClientID.PermissionSets, 1)
		assert.Equal(t, psID3, byClientID.PermissionSets[0].PermissionSetID)
	})
}

func TestAgentRepository_ServiceRequirements_RoundTrip(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	repo := NewAgentRepository(adapter)
	ctx := context.Background()

	findListedAgent := func(t *testing.T, agentID id.AgentID) *storage.Agent {
		t.Helper()

		agents, err := repo.List(ctx)
		require.NoError(t, err)
		for _, agent := range agents {
			if agent.ID == agentID {
				return agent
			}
		}

		t.Fatalf("agent %s not found in list", agentID)
		return nil
	}

	t.Run("create preserves service requirements across read methods", func(t *testing.T) {
		now := time.Now().UTC()
		githubID := id.MustParseServiceID("c1234567-1111-1111-1111-111111111111")
		gitlabID := id.MustParseServiceID("c1234567-2222-2222-2222-222222222222")
		clientID := id.ClientID("sr-roundtrip-client")
		insertTestService(t, adapter, githubID)
		insertTestService(t, adapter, gitlabID)
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           &clientID,
			DisplayName:        "Service Requirements Round-trip",
			Description:        "Agent to verify service requirement persistence",
			ServiceRequirements: []storage.ServiceRequirement{
				{
					ServiceID:       githubID,
					RequirementType: storage.RequirementTypeMandatory,
					RequiredScopes:  []string{"repo", "user:email"},
				},
				{
					ServiceID:       gitlabID,
					RequirementType: storage.RequirementTypeOptional,
					RequiredScopes:  []string{"api"},
				},
			},
			CreatedAt: now,
			UpdatedAt: now,
		}

		attachTestPermissionSet(t, adapter, agent)
		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		assert.Equal(t, agent.ServiceRequirements, retrieved.ServiceRequirements)

		listed := findListedAgent(t, agent.ID)
		assert.Equal(t, agent.ServiceRequirements, listed.ServiceRequirements)

		byClientID, err := repo.GetByClientID(ctx, *agent.ClientID)
		require.NoError(t, err)
		assert.Equal(t, agent.ServiceRequirements, byClientID.ServiceRequirements)
	})

	t.Run("update replaces service requirements", func(t *testing.T) {
		now := time.Now().UTC()
		githubID := id.MustParseServiceID("c1234567-3333-3333-3333-333333333333")
		slackID := id.MustParseServiceID("c1234567-4444-4444-4444-444444444444")
		clientID := id.ClientID("sr-update-client")
		insertTestService(t, adapter, githubID)
		insertTestService(t, adapter, slackID)
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           &clientID,
			DisplayName:        "Service Requirements Update",
			Description:        "Agent to verify service requirement replacement",
			ServiceRequirements: []storage.ServiceRequirement{
				{
					ServiceID:       githubID,
					RequirementType: storage.RequirementTypeMandatory,
					RequiredScopes:  []string{"repo"},
				},
			},
			CreatedAt: now,
			UpdatedAt: now,
		}

		attachTestPermissionSet(t, adapter, agent)
		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		updated := agent.Copy()
		updated.ServiceRequirements = []storage.ServiceRequirement{
			{
				ServiceID:       slackID,
				RequirementType: storage.RequirementTypeOptional,
				RequiredScopes:  []string{"users:read", "channels:read"},
			},
		}
		updated.UpdatedAt = time.Now().UTC()

		err = repo.Update(ctx, updated)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		assert.Equal(t, updated.ServiceRequirements, retrieved.ServiceRequirements)
	})

	t.Run("create rejects a missing service without persisting the agent", func(t *testing.T) {
		now := time.Now().UTC()
		clientID := id.ClientID("sr-missing-service-client")
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ID:                 id.NewAgentID(),
			ClientID:           &clientID,
			DisplayName:        "Missing Service Requirement",
			Description:        "Must not persist when its service is missing",
			ServiceRequirements: []storage.ServiceRequirement{{
				ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"read"},
			}},
			CreatedAt: now,
			UpdatedAt: now,
		}

		attachTestPermissionSet(t, adapter, agent)
		err := repo.Create(ctx, agent)
		require.Error(t, err)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)

		_, err = repo.Get(ctx, agent.ID)
		require.Error(t, err)
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
	})

	t.Run("nil service requirements remain nil", func(t *testing.T) {
		now := time.Now().UTC()
		clientID := id.ClientID("sr-nil-client")
		agent := &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			ClientID:           &clientID,
			DisplayName:        "Service Requirements Nil",
			Description:        "Agent without service requirements",
			CreatedAt:          now,
			UpdatedAt:          now,
		}

		attachTestPermissionSet(t, adapter, agent)
		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		assert.Nil(t, retrieved.ServiceRequirements)
	})

	t.Run("empty service requirements remain an empty slice", func(t *testing.T) {
		now := time.Now().UTC()
		clientID := id.ClientID("sr-empty-client")
		agent := &storage.Agent{
			ConsentGranularity:  storage.ConsentGranularityServices,
			ClientID:            &clientID,
			DisplayName:         "Service Requirements Empty",
			Description:         "Agent with empty service requirements",
			ServiceRequirements: []storage.ServiceRequirement{},
			CreatedAt:           now,
			UpdatedAt:           now,
		}

		attachTestPermissionSet(t, adapter, agent)
		err := repo.Create(ctx, agent)
		require.NoError(t, err)

		retrieved, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		require.NotNil(t, retrieved.ServiceRequirements)
		assert.Len(t, retrieved.ServiceRequirements, 0)
	})
}

func TestAgentRepository_GetByClientURIPattern(t *testing.T) {
	adapter, cleanup := setupAgentTestDBWithCIMD(t)
	defer cleanup()

	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	newAgent := func(name, uri string) *storage.Agent {
		now := time.Now().UTC()
		return &storage.Agent{
			ConsentGranularity: storage.ConsentGranularityServices,
			DisplayName:        name,
			Description:        "CIMD pattern lookup test",
			ClientURIs:         []string{uri},
			CreatedAt:          now,
			UpdatedAt:          now,
		}
	}

	t.Run("resolves a concrete URL through a pattern", func(t *testing.T) {
		agent := newAgent("Pattern Agent", "https://chatgpt.com/oauth/codex/*/client.json")
		attachTestPermissionSet(t, adapter, agent)
		require.NoError(t, repo.Create(ctx, agent))

		resolved, err := repo.GetByClientURI(ctx, "https://chatgpt.com/oauth/codex/dIwd44EtAHp-/client.json")
		require.NoError(t, err)
		assert.Equal(t, agent.ID, resolved.ID)
	})

	t.Run("prefers an exact registration", func(t *testing.T) {
		pattern := newAgent("Matching Pattern Agent", "https://chatgpt.com/oauth/*/literal/client.json")
		exact := newAgent("Exact Agent", "https://chatgpt.com/oauth/codex/literal/client.json")
		attachTestPermissionSet(t, adapter, pattern)
		require.NoError(t, repo.Create(ctx, pattern))
		attachTestPermissionSet(t, adapter, exact)
		require.NoError(t, repo.Create(ctx, exact))

		resolved, err := repo.GetByClientURI(ctx, "https://chatgpt.com/oauth/codex/literal/client.json")
		require.NoError(t, err)
		assert.Equal(t, exact.ID, resolved.ID)
	})

	t.Run("rejects patterns that resolve to different agents", func(t *testing.T) {
		first := newAgent("First Ambiguous Agent", "https://chatgpt.com/oauth/*/foo/client.json")
		second := newAgent("Second Ambiguous Agent", "https://chatgpt.com/oauth/test/*/client.json")
		attachTestPermissionSet(t, adapter, first)
		require.NoError(t, repo.Create(ctx, first))
		attachTestPermissionSet(t, adapter, second)
		require.NoError(t, repo.Create(ctx, second))

		_, err := repo.GetByClientURI(ctx, "https://chatgpt.com/oauth/test/foo/client.json")
		require.Error(t, err)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
	})
}

func TestAgentRepositoryConcurrentDeleteOutcome(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	repo := NewAgentRepository(adapter)
	ctx := context.Background()
	agent := createUserGrantTestAgent(t, repo, "concurrent-delete")
	unrelated := createUserGrantTestAgent(t, repo, "unrelated-delete")
	type result struct {
		deleted bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			deleted, err := repo.Delete(ctx, agent.ID)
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
	assert.Equal(t, 1, deletedCount)
	_, err := repo.Get(ctx, unrelated.ID)
	require.NoError(t, err)
}

func TestAgentRepository_ServiceAccountLinks_ReadForms(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	firstAccount, secondAccount := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	otherAccount := serviceAccountIntegrationFixture(firstAccount.ServiceID, "other-account")
	require.NoError(t, NewServiceAccountRepository(adapter).Create(ctx, otherAccount))
	first := newLinkTestAgent(t, adapter, "linked proxy")
	first.CanonicalID = ptr.To("linked-proxy")
	first.ExternalID = ptr.To(id.ExternalID("linked-external"))
	first.ClientID = ptr.To(id.ClientID("linked-client"))
	second := newLinkTestAgent(t, adapter, "linked CIMD")
	second.ClientURIs = []string{"https://client.example.test/client.json", "https://client.example.test/clients/*"}
	second.PermissionSets = first.PermissionSets
	empty := newLinkTestAgent(t, adapter, "no automatic account")
	empty.PermissionSets = first.PermissionSets
	for _, agent := range []*storage.Agent{first, second, empty} {
		require.NoError(t, repo.Create(ctx, agent))
	}
	first.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{
		firstAccount.ServiceID: firstAccount.ID, secondAccount.ServiceID: secondAccount.ID,
	}
	second.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{firstAccount.ServiceID: otherAccount.ID}
	seedAgentAccountLinks(t, adapter, first.ID, first.ServiceAccountLinks)
	seedAgentAccountLinks(t, adapter, second.ID, second.ServiceAccountLinks)
	for _, tc := range []struct {
		name string
		read func() (*storage.Agent, error)
		want *storage.Agent
	}{
		{"Get", func() (*storage.Agent, error) { return repo.Get(ctx, first.ID) }, first},
		{"GetByCanonicalID", func() (*storage.Agent, error) { return repo.GetByCanonicalID(ctx, *first.CanonicalID) }, first},
		{"GetByExternalID", func() (*storage.Agent, error) { return repo.GetByExternalID(ctx, *first.ExternalID) }, first},
		{"GetByClientID", func() (*storage.Agent, error) { return repo.GetByClientID(ctx, *first.ClientID) }, first},
		{"GetByClientURI exact", func() (*storage.Agent, error) { return repo.GetByClientURI(ctx, second.ClientURIs[0]) }, second},
		{"GetByClientURI pattern", func() (*storage.Agent, error) {
			return repo.GetByClientURI(ctx, "https://client.example.test/clients/one")
		}, second},
		{"Get without links", func() (*storage.Agent, error) { return repo.Get(ctx, empty.ID) }, empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.read()
			require.NoError(t, err)
			require.Equal(t, tc.want.ID, got.ID)
			assert.Empty(t, got.ServiceAccountLinks, "agent reads do not query account links")
			require.NoError(t, repo.LoadServiceAccountLinks(ctx, []*storage.Agent{got}))
			assert.NotNil(t, got.ServiceAccountLinks)
			assert.True(t, maps.Equal(tc.want.ServiceAccountLinks, got.ServiceAccountLinks), "want links %v, got %v", tc.want.ServiceAccountLinks, got.ServiceAccountLinks)
			if len(got.ServiceAccountLinks) > 0 {
				delete(got.ServiceAccountLinks, firstAccount.ServiceID)
				fresh, err := tc.read()
				require.NoError(t, err)
				require.NoError(t, repo.LoadServiceAccountLinks(ctx, []*storage.Agent{fresh}))
				assert.Equal(t, tc.want.ServiceAccountLinks, fresh.ServiceAccountLinks, "loads are independent")
			}
		})
	}
	for _, tc := range []struct {
		name string
		read func() ([]*storage.Agent, error)
		want []*storage.Agent
	}{
		{"List", func() ([]*storage.Agent, error) { return repo.List(ctx) }, []*storage.Agent{first, second, empty}},
		{"ListByPermissionSet", func() ([]*storage.Agent, error) {
			return repo.ListByPermissionSet(ctx, first.PermissionSets[0].PermissionSetID)
		}, []*storage.Agent{first, second, empty}},
		{"GetByIDs", func() ([]*storage.Agent, error) {
			return repo.GetByIDs(ctx, []id.AgentID{second.ID, id.NewAgentID(), empty.ID, first.ID, second.ID})
		}, []*storage.Agent{second, empty, first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.read()
			require.NoError(t, err)
			require.Len(t, got, len(tc.want))
			for _, agent := range got {
				assert.Empty(t, agent.ServiceAccountLinks, "agent reads do not query account links")
			}
			require.NoError(t, repo.LoadServiceAccountLinks(ctx, got))
			byID := map[id.AgentID]*storage.Agent{}
			for i, agent := range got {
				byID[agent.ID] = agent
				if tc.name == "GetByIDs" {
					assert.Equal(t, tc.want[i].ID, agent.ID)
				}
			}
			for _, want := range tc.want {
				require.Contains(t, byID, want.ID)
				assert.True(t, maps.Equal(want.ServiceAccountLinks, byID[want.ID].ServiceAccountLinks), "agent %s: want links %v, got %v", want.ID, want.ServiceAccountLinks, byID[want.ID].ServiceAccountLinks)
			}
		})
	}
}

func TestAgentRepository_ServiceAccountLinks_CreateAndReplace(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	first, second, third := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	alternate := serviceAccountIntegrationFixture(first.ServiceID, "replacement-account")
	require.NoError(t, NewServiceAccountRepository(adapter).Create(ctx, alternate))
	t.Run("create persists the exact explicit choices", func(t *testing.T) {
		agent := newLinkTestAgent(t, adapter, "created with links")
		agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: second.ID}
		require.NoError(t, repo.Create(ctx, agent))
		assert.Equal(t, agent.ServiceAccountLinks, storedAgentAccountLinks(t, adapter, agent.ID))
		got, err := repo.Get(ctx, agent.ID)
		require.NoError(t, err)
		require.NoError(t, repo.LoadServiceAccountLinks(ctx, []*storage.Agent{got}))
		assert.Equal(t, agent.ServiceAccountLinks, got.ServiceAccountLinks)
	})
	for _, tc := range []struct {
		name  string
		links map[id.ServiceID]id.ServiceAccountID
	}{
		{"replace switches removes and adds", map[id.ServiceID]id.ServiceAccountID{first.ServiceID: alternate.ID, third.ServiceID: third.ID}},
		{"nil clears", nil},
		{"empty clears", map[id.ServiceID]id.ServiceAccountID{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := newLinkTestAgent(t, adapter, "before replacement")
			require.NoError(t, repo.Create(ctx, agent))
			seedAgentAccountLinks(t, adapter, agent.ID, map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: second.ID})
			agent.DisplayName = "after replacement"
			agent.ServiceAccountLinks = tc.links
			require.NoError(t, repo.Update(ctx, agent))
			stored := storedAgentAccountLinks(t, adapter, agent.ID)
			assert.Len(t, stored, len(tc.links))
			for serviceID, accountID := range tc.links {
				assert.Equal(t, accountID, stored[serviceID])
			}
			got, err := repo.Get(ctx, agent.ID)
			require.NoError(t, err)
			require.NoError(t, repo.LoadServiceAccountLinks(ctx, []*storage.Agent{got}))
			assert.Equal(t, agent.DisplayName, got.DisplayName)
			assert.Len(t, got.ServiceAccountLinks, len(tc.links))
			for serviceID, accountID := range tc.links {
				assert.Equal(t, accountID, got.ServiceAccountLinks[serviceID])
			}
		})
	}
}

func TestAgentRepository_ServiceAccountLinks_InvalidWriteRollback(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	first, second := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	for _, invalid := range []struct {
		name      string
		serviceID id.ServiceID
		accountID id.ServiceAccountID
	}{
		{"missing account", second.ServiceID, id.NewServiceAccountID()},
		{"foreign service", second.ServiceID, first.ID},
		{"missing service", id.NewServiceID(), second.ID},
	} {
		for _, update := range []bool{false, true} {
			operation := "create"
			if update {
				operation = "update"
			}
			t.Run(operation+"/"+invalid.name, func(t *testing.T) {
				agent := newLinkTestAgent(t, adapter, "before failed link write")
				agent.ClientURIs = []string{"https://client.example.test/" + agent.ID.String()}
				before := agent.Copy()
				oldLinks := map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: second.ID}
				if update {
					require.NoError(t, repo.Create(ctx, agent))
					seedAgentAccountLinks(t, adapter, agent.ID, oldLinks)
				}
				agent.DisplayName = "must roll back"
				agent.ClientURIs = []string{"https://client.example.test/replacement/" + agent.ID.String()}
				agent.UpdatedAt = agent.UpdatedAt.Add(time.Minute)
				agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, invalid.serviceID: invalid.accountID}
				var err error
				if update {
					err = repo.Update(ctx, agent)
				} else {
					err = repo.Create(ctx, agent)
				}
				assert.ErrorIs(t, err, ports.ErrServiceAccountLinkInvalid)
				var storageErr *storage.StorageError
				if assert.ErrorAs(t, err, &storageErr) {
					assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
				}
				got, err := repo.Get(ctx, agent.ID)
				if update {
					require.NoError(t, err)
					assert.Equal(t, before.DisplayName, got.DisplayName)
					assert.Equal(t, before.ClientURIs, got.ClientURIs)
					assert.True(t, before.UpdatedAt.Equal(got.UpdatedAt))
					assert.Equal(t, oldLinks, storedAgentAccountLinks(t, adapter, agent.ID))
				} else {
					assert.True(t, ports.IsNotFoundErr(err), "failed create must leave no agent")
					assert.Empty(t, storedAgentAccountLinks(t, adapter, agent.ID))
					var uriCount int
					require.NoError(t, adapter.db.GetContext(ctx, &uriCount, `SELECT COUNT(*) FROM agent_client_uris WHERE agent_id = $1`, agent.ID))
					assert.Zero(t, uriCount, "failed create must leave no client URI")
				}
			})
		}
	}
}

func TestAgentRepository_ServiceAccountLinks_DeleteCascade(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	account, other := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	first, second := newLinkTestAgent(t, adapter, "deleted owner"), newLinkTestAgent(t, adapter, "surviving owner")
	for _, agent := range []*storage.Agent{first, second} {
		require.NoError(t, repo.Create(ctx, agent))
	}
	seedAgentAccountLinks(t, adapter, first.ID, map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID, other.ServiceID: other.ID})
	secondLinks := map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID}
	seedAgentAccountLinks(t, adapter, second.ID, secondLinks)
	deleted, err := repo.Delete(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	assert.Empty(t, storedAgentAccountLinks(t, adapter, first.ID))
	assert.Equal(t, secondLinks, storedAgentAccountLinks(t, adapter, second.ID))
	for serviceID, accountID := range map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID, other.ServiceID: other.ID} {
		_, err := NewServiceAccountRepository(adapter).Get(ctx, serviceID, accountID)
		require.NoError(t, err, "agent cascade must not delete accounts")
	}
}

func TestAgentRepository_ListByPermissionSet(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()

	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	setID, otherSetID := id.NewPermissionSetID(), id.NewPermissionSetID()
	seedPermissionSet(t, adapter, setID)
	seedPermissionSet(t, adapter, otherSetID)
	capabilityID := id.NewCapabilityID()
	now := time.Now().UTC()
	newAgent := func(name string, entries ...storage.AgentPermissionSetEntry) *storage.Agent {
		return &storage.Agent{ID: id.NewAgentID(), DisplayName: name, Description: name, PermissionSets: entries, CreatedAt: now, UpdatedAt: now, ConsentGranularity: storage.ConsentGranularityServices}
	}
	tightened := newAgent("tightened",
		storage.AgentPermissionSetEntry{PermissionSetID: otherSetID, RequirementType: storage.RequirementTypeOptional},
		storage.AgentPermissionSetEntry{PermissionSetID: setID, RequirementType: storage.RequirementTypeMandatory,
			Capabilities: []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeMandatory}}},
	)
	whole := newAgent("whole", storage.AgentPermissionSetEntry{PermissionSetID: setID, RequirementType: storage.RequirementTypeOptional})
	unrelated := newAgent("unrelated", storage.AgentPermissionSetEntry{PermissionSetID: otherSetID, RequirementType: storage.RequirementTypeOptional})
	for _, agent := range []*storage.Agent{tightened, whole, unrelated} {
		require.NoError(t, repo.Create(ctx, agent))
	}

	agents, err := repo.ListByPermissionSet(ctx, setID)
	require.NoError(t, err)
	byID := map[id.AgentID]*storage.Agent{}
	for _, agent := range agents {
		byID[agent.ID] = agent
	}
	require.Len(t, byID, 2)
	require.Contains(t, byID, tightened.ID)
	require.Contains(t, byID, whole.ID)
	assert.Equal(t, tightened.PermissionSets, byID[tightened.ID].PermissionSets, "capability lists round-trip")
	assert.Nil(t, byID[whole.ID].PermissionSets[0].Capabilities, "an entry without a capability list stays without one")
	stored, err := repo.Get(ctx, tightened.ID)
	require.NoError(t, err)
	assert.True(t, stored.UpdatedAt.Equal(byID[tightened.ID].UpdatedAt))

	agents, err = repo.ListByPermissionSet(ctx, id.NewPermissionSetID())
	require.NoError(t, err)
	assert.Empty(t, agents)
}

func TestAgentRepository_ConsentGranularity(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	repo := NewAgentRepository(adapter)
	ctx := context.Background()
	now := time.Now().UTC()
	newAgent := func(name string, granularity storage.ConsentGranularity) *storage.Agent {
		agent := &storage.Agent{DisplayName: name, Description: "Consent granularity", ConsentGranularity: granularity,
			ExternalID: ptr.To(id.ExternalID("granularity-" + name)), CreatedAt: now, UpdatedAt: now}
		attachTestPermissionSet(t, adapter, agent)
		require.NoError(t, repo.Create(ctx, agent))
		return agent
	}
	explicit := newAgent("explicit", storage.ConsentGranularityCapabilities)
	missing := &storage.Agent{DisplayName: "missing", Description: "Consent granularity", CreatedAt: now, UpdatedAt: now}
	attachTestPermissionSet(t, adapter, missing)
	require.ErrorContains(t, repo.Create(ctx, missing), "consent_granularity must be services or capabilities",
		"the repository never derives a missing value")
	omitted := newAgent("omitted", storage.ConsentGranularityServices)

	read := func(agentID id.AgentID) []storage.ConsentGranularity {
		t.Helper()
		var values []storage.ConsentGranularity
		got, err := repo.Get(ctx, agentID)
		require.NoError(t, err)
		values = append(values, got.ConsentGranularity)
		byIDs, err := repo.GetByIDs(ctx, []id.AgentID{agentID})
		require.NoError(t, err)
		require.Len(t, byIDs, 1)
		values = append(values, byIDs[0].ConsentGranularity)
		byExternalID, err := repo.GetByExternalID(ctx, *got.ExternalID)
		require.NoError(t, err)
		values = append(values, byExternalID.ConsentGranularity)
		listed, err := repo.List(ctx)
		require.NoError(t, err)
		for _, agent := range listed {
			if agent.ID == agentID {
				values = append(values, agent.ConsentGranularity)
			}
		}
		return values
	}
	capabilities := storage.ConsentGranularityCapabilities
	services := storage.ConsentGranularityServices
	assert.Equal(t, []storage.ConsentGranularity{capabilities, capabilities, capabilities, capabilities}, read(explicit.ID))
	assert.Equal(t, []storage.ConsentGranularity{services, services, services, services}, read(omitted.ID))

	updated, err := repo.Get(ctx, omitted.ID)
	require.NoError(t, err)
	updated.ConsentGranularity = ""
	require.ErrorContains(t, repo.Update(ctx, updated), "consent_granularity must be services or capabilities")
	updated.ConsentGranularity = storage.ConsentGranularityCapabilities
	require.NoError(t, repo.Update(ctx, updated))
	assert.Equal(t, []storage.ConsentGranularity{capabilities, capabilities, capabilities, capabilities}, read(omitted.ID))
}
