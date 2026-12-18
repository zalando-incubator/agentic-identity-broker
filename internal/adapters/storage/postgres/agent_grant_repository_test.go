//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func agentGrantFixture(t *testing.T, adapter *Adapter) *storage.UserGrant {
	t.Helper()
	agent := createUserGrantTestAgent(t, NewAgentRepository(adapter), "self-grant")
	grant := newUserGrant(id.Principal(agent.ID.String()), agent.ID, newGrantedPermissionSetEntry(t, adapter))
	grant.PrincipalKind = id.PrincipalKindAgent
	return grant
}

// Seed persisted state independently of Save so each read/CAS contract reaches its own assertion.
func seedAgentGrant(t *testing.T, adapter *Adapter, grant *storage.UserGrant) {
	t.Helper()
	grant.ID = id.NewGrantID()
	grant.Version = 1
	grant.CreatedAt = grant.CreatedAt.Truncate(time.Microsecond)
	grant.UpdatedAt = grant.UpdatedAt.Truncate(time.Microsecond)
	selections, err := json.Marshal(grant.GrantedPermissionSets)
	require.NoError(t, err)
	_, err = adapter.db.ExecContext(context.Background(), `INSERT INTO user_grants
 (id, principal_kind, principal, agent_id, valid_until, granted_permission_sets, version, created_at, updated_at)
 VALUES ($1, 'agent', $2, $3, $4, $5, $6, $7, $8)`, grant.ID, grant.Principal, grant.AgentID, grant.ValidUntil,
		selections, grant.Version, grant.CreatedAt, grant.UpdatedAt)
	require.NoError(t, err)
}

func assertAgentGrantFailure(t *testing.T, err error, kind storage.ErrorKind, sentinel error) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
	if sentinel != nil {
		assert.ErrorIs(t, err, sentinel)
	}
}

func TestAgentGrantRepository_ReadAndHumanIsolation(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentGrantRepository(adapter)
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "expired"}[expired], func(t *testing.T) {
			grant := agentGrantFixture(t, adapter)
			human := grant.Copy()
			human.PrincipalKind = id.PrincipalKindHuman
			require.NoError(t, NewUserGrantRepository(adapter).Create(ctx, human))
			humanBefore := human.Copy()
			recorder := recordStorageSpans(t)
			absent, err := repo.Get(ctx, grant.AgentID)
			assert.Nil(t, absent)
			assertAgentGrantFailure(t, err, storage.ErrorKindNotFound, ports.ErrNotFound)
			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.get.agent_grant"), codes.Unset, "", "not_found")
			deletedHuman, deleteErr := repo.Delete(ctx, grant.AgentID, nil)
			assert.Nil(t, deletedHuman)
			assertAgentGrantFailure(t, deleteErr, storage.ErrorKindNotFound, ports.ErrNotFound)
			if expired {
				past := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
				grant.ValidUntil = &past
			}
			seedAgentGrant(t, adapter, grant)
			recorder = recordStorageSpans(t)
			got, err := repo.Get(ctx, grant.AgentID)
			require.NoError(t, err)
			assert.Equal(t, grant, got)
			span := requireOneStorageSpan(t, recorder, "storage.get.agent_grant")
			assertStorageSpanResult(t, span, codes.Unset, "", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "Get"}, spanAttributes(span))
			recorder = recordStorageSpans(t)
			deleted, err := repo.Delete(ctx, grant.AgentID, nil)
			require.NoError(t, err)
			assert.Equal(t, grant, deleted, "return the actual erased row, including expired selections and revision")
			span = requireOneStorageSpan(t, recorder, "storage.delete.agent_grant")
			assertStorageSpanResult(t, span, codes.Unset, "", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "Delete"}, spanAttributes(span))
			remaining, err := NewUserGrantRepository(adapter).Get(ctx, human.ID)
			require.NoError(t, err)
			assert.Equal(t, humanBefore, remaining)
			_, err = repo.Get(ctx, grant.AgentID)
			assertAgentGrantFailure(t, err, storage.ErrorKindNotFound, ports.ErrNotFound)
		})
	}
}

func TestAgentGrantRepository_SaveLifecycleAndIncarnations(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentGrantRepository(adapter)
	grant := agentGrantFixture(t, adapter)
	human := grant.Copy()
	human.PrincipalKind = id.PrincipalKindHuman
	require.NoError(t, NewUserGrantRepository(adapter).Create(ctx, human))
	recorder := recordStorageSpans(t)
	created, err := repo.Save(ctx, grant, nil)
	require.NoError(t, err)
	require.True(t, created)
	assert.False(t, grant.ID.IsZero())
	assert.EqualValues(t, 1, grant.Version)
	assert.False(t, grant.CreatedAt.IsZero())
	assert.False(t, grant.UpdatedAt.IsZero())
	span := requireOneStorageSpan(t, recorder, "storage.save.agent_grant")
	assertStorageSpanResult(t, span, codes.Unset, "", "")
	assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "Save"}, spanAttributes(span))
	first := grant.Copy()
	stored, err := repo.Get(ctx, grant.AgentID)
	require.NoError(t, err)
	assert.Equal(t, grant, stored, "publish committed, database-precision metadata")
	rev := &storage.GrantRevision{GrantID: grant.ID, Version: grant.Version}
	grant.ValidUntil = new(time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond))
	recorder = recordStorageSpans(t)
	created, err = repo.Save(ctx, grant, rev)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, first.ID, grant.ID)
	assert.Equal(t, first.CreatedAt, grant.CreatedAt)
	assert.Equal(t, first.Version+1, grant.Version)
	assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.save.agent_grant"), codes.Unset, "", "")
	// Even identical writes advance the stored revision; service-level no-op detection is separate.
	rev = &storage.GrantRevision{GrantID: grant.ID, Version: grant.Version}
	_, err = repo.Save(ctx, grant, rev)
	require.NoError(t, err)
	assert.Equal(t, rev.Version+1, grant.Version)
	old := &storage.GrantRevision{GrantID: grant.ID, Version: grant.Version}
	deleted, err := repo.Delete(ctx, grant.AgentID, old)
	require.NoError(t, err)
	assert.Equal(t, grant, deleted)
	recreated := deleted.Copy()
	created, err = repo.Save(ctx, recreated, nil)
	require.NoError(t, err)
	assert.True(t, created)
	assert.NotEqual(t, first.ID, recreated.ID)
	assert.EqualValues(t, 1, recreated.Version)
	assert.Equal(t, deleted.GrantedPermissionSets, recreated.GrantedPermissionSets)
	assert.Equal(t, deleted.ValidUntil, recreated.ValidUntil)
	// The old first revision has the same version as the new row, but the wrong incarnation.
	for _, stale := range []*storage.GrantRevision{{GrantID: first.ID, Version: 1}, old} {
		attempt := recreated.Copy()
		created, err = repo.Save(ctx, attempt, stale)
		assert.False(t, created)
		assertAgentGrantFailure(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)
		assert.Equal(t, recreated, attempt)
		removed, err := repo.Delete(ctx, recreated.AgentID, stale)
		assert.Nil(t, removed)
		assertAgentGrantFailure(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)
	}
	after, err := repo.Get(ctx, recreated.AgentID)
	require.NoError(t, err)
	assert.Equal(t, recreated, after)
	humanAfter, err := NewUserGrantRepository(adapter).Get(ctx, human.ID)
	require.NoError(t, err)
	assert.Equal(t, human, humanAfter)
}

func TestAgentGrantRepository_Preconditions(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentGrantRepository(adapter)
	for _, present := range []bool{false, true} {
		for _, operation := range []string{"save", "delete"} {
			for _, predicate := range []string{"nil", "wrong ID", "wrong version", "both wrong", "matching"} {
				t.Run(map[bool]string{false: "absent", true: "present"}[present]+"/"+operation+"/"+predicate, func(t *testing.T) {
					grant := agentGrantFixture(t, adapter)
					if present {
						seedAgentGrant(t, adapter, grant)
					}
					expected := &storage.GrantRevision{GrantID: grant.ID, Version: grant.Version}
					if !present {
						expected = &storage.GrantRevision{GrantID: id.NewGrantID(), Version: 1}
					}
					switch predicate {
					case "nil":
						expected = nil
					case "wrong ID":
						expected.GrantID = id.NewGrantID()
					case "wrong version":
						expected.Version++
					case "both wrong":
						expected.GrantID = id.NewGrantID()
						expected.Version++
					}
					before := grant.Copy()
					recorder := recordStorageSpans(t)
					var err error
					var created bool
					var deleted *storage.UserGrant
					if operation == "save" {
						created, err = repo.Save(ctx, grant, expected)
					} else {
						deleted, err = repo.Delete(ctx, grant.AgentID, expected)
					}
					conflict := expected != nil && (!present || predicate != "matching") || operation == "save" && present && expected == nil
					outcome := ""
					switch {
					case conflict:
						assertAgentGrantFailure(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)
						assert.False(t, created)
						assert.Nil(t, deleted)
						assert.Equal(t, before, grant)
						outcome = "conflict"
					case !present && operation == "delete":
						assertAgentGrantFailure(t, err, storage.ErrorKindNotFound, ports.ErrNotFound)
						assert.Nil(t, deleted)
						outcome = "not_found"
					default:
						require.NoError(t, err)
						if operation == "save" {
							assert.Equal(t, !present, created)
						} else {
							assert.Equal(t, before, deleted)
						}
					}
					assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage."+operation+".agent_grant"), codes.Unset, "", outcome)
					if conflict && present {
						got, getErr := repo.Get(ctx, grant.AgentID)
						require.NoError(t, getErr)
						assert.Equal(t, before, got)
					}
				})
			}
		}
	}
}

func TestAgentGrantRepository_ConcurrentInsertOnly(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	repo := NewAgentGrantRepository(adapter)
	first := agentGrantFixture(t, adapter)
	second := first.Copy()
	second.ValidUntil = new(time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond))
	grants := []*storage.UserGrant{first, second}
	before := []*storage.UserGrant{first.Copy(), second.Copy()}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	created := make([]bool, 2)
	for i := range grants {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			created[i], errs[i] = repo.Save(context.Background(), grants[i], nil)
		}(i)
	}
	close(start)
	wg.Wait()
	winners := 0
	for i, err := range errs {
		if err == nil {
			winners++
			assert.True(t, created[i])
			assert.EqualValues(t, 1, grants[i].Version)
			got, getErr := repo.Get(context.Background(), grants[i].AgentID)
			require.NoError(t, getErr)
			assert.Equal(t, grants[i], got)
		} else {
			assert.False(t, created[i])
			assertAgentGrantFailure(t, err, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch)
			assert.Equal(t, before[i], grants[i])
		}
	}
	assert.Equal(t, 1, winners)
}

func TestAgentGrantRepository_SaveRejectsNonAgentOwnership(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	repo := NewAgentGrantRepository(adapter)
	for _, ownership := range []string{"human", "missing kind", "different agent principal"} {
		t.Run(ownership, func(t *testing.T) {
			grant := agentGrantFixture(t, adapter)
			switch ownership {
			case "human":
				grant.PrincipalKind = id.PrincipalKindHuman
			case "missing kind":
				grant.PrincipalKind = ""
			case "different agent principal":
				grant.Principal = id.Principal(id.NewAgentID().String())
			}
			before := grant.Copy()
			recorder := recordStorageSpans(t)
			created, err := repo.Save(context.Background(), grant, nil)
			assert.False(t, created)
			assertAgentGrantFailure(t, err, storage.ErrorKindValidation, nil)
			assert.Equal(t, before, grant)
			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.save.agent_grant"), codes.Unset, "", "validation")
			var count int
			require.NoError(t, adapter.db.GetContext(context.Background(), &count, `SELECT COUNT(*) FROM user_grants WHERE agent_id = $1`, grant.AgentID))
			assert.Zero(t, count)
		})
	}
}

func TestAgentGrantRepository_CanceledAndFailedWrites(t *testing.T) {
	for _, failure := range []string{"canceled", "commit"} {
		for _, operation := range []string{"insert", "update", "delete"} {
			t.Run(failure+"/"+operation, func(t *testing.T) {
				adapter, cleanup := setupMigratedAdapter(t)
				defer cleanup()
				repo := NewAgentGrantRepository(adapter)
				grant := agentGrantFixture(t, adapter)
				var expected *storage.GrantRevision
				if operation != "insert" {
					seedAgentGrant(t, adapter, grant)
					expected = &storage.GrantRevision{GrantID: grant.ID, Version: grant.Version}
				}
				before := grant.Copy()
				ctx := context.Background()
				if failure == "canceled" {
					canceled, cancel := context.WithCancel(ctx)
					cancel()
					ctx = canceled
				} else {
					// Register cleanup before adapter teardown, including on an assertion failure.
					t.Run("write", func(t *testing.T) {
						installGrantCommitFailure(t, adapter)
						assertFailedAgentGrantWrite(t, repo, ctx, grant, expected, operation, failure)
					})
				}
				if failure == "canceled" {
					assertFailedAgentGrantWrite(t, repo, ctx, grant, expected, operation, failure)
				}
				assert.Equal(t, before, grant)
				var count int
				require.NoError(t, adapter.db.GetContext(context.Background(), &count, `SELECT COUNT(*) FROM user_grants WHERE principal_kind = 'agent' AND agent_id = $1`, grant.AgentID))
				if operation == "insert" {
					assert.Zero(t, count)
				} else {
					assert.Equal(t, 1, count)
					got, err := repo.Get(context.Background(), grant.AgentID)
					require.NoError(t, err)
					assert.Equal(t, before, got)
				}
			})
		}
	}
}

func assertFailedAgentGrantWrite(t *testing.T, repo *AgentGrantRepository, ctx context.Context, grant *storage.UserGrant, expected *storage.GrantRevision, operation, failure string) {
	t.Helper()
	recorder := recordStorageSpans(t)
	span := "storage.save.agent_grant"
	var err error
	if operation == "delete" {
		var deleted *storage.UserGrant
		deleted, err = repo.Delete(ctx, grant.AgentID, expected)
		assert.Nil(t, deleted)
		span = "storage.delete.agent_grant"
	} else {
		var created bool
		created, err = repo.Save(ctx, grant, expected)
		assert.False(t, created)
	}
	if failure == "canceled" {
		assertAgentGrantFailure(t, err, storage.ErrorKindConnection, context.Canceled)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, span), codes.Unset, "", "canceled")
	} else {
		assertAgentGrantFailure(t, err, storage.ErrorKindConnection, nil)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, span), codes.Error, "connection", "")
	}
}

func TestAgentGrantRepository_SaveStoresEmptySelectionAsArray(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentGrantRepository(adapter)
	grant := agentGrantFixture(t, adapter)
	grant.GrantedPermissionSets = nil

	storedType := func() string {
		t.Helper()
		var jsonType string
		require.NoError(t, adapter.db.QueryRowContext(ctx,
			`SELECT jsonb_typeof(granted_permission_sets) FROM user_grants WHERE principal_kind = 'agent' AND agent_id = $1`,
			grant.AgentID).Scan(&jsonType))
		return jsonType
	}
	assertServiceReferenceQueryWorks := func() {
		t.Helper()
		var referenced bool
		require.NoError(t, adapter.db.QueryRowContext(ctx, activeProviderGrantReferenceQuery, id.NewServiceID().String()).Scan(&referenced),
			"service deletion reads every grant's selections")
		assert.False(t, referenced)
	}

	created, err := repo.Save(ctx, grant, nil)
	require.NoError(t, err)
	require.True(t, created)
	assert.Equal(t, "array", storedType())
	assertServiceReferenceQueryWorks()

	grant.GrantedPermissionSets = nil
	_, err = repo.Save(ctx, grant, &storage.GrantRevision{GrantID: grant.ID, Version: grant.Version})
	require.NoError(t, err)
	assert.Equal(t, "array", storedType())
	assertServiceReferenceQueryWorks()
}
