//go:build integration

package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func requirementTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// awaitLockWait returns when a session of the database waits for another one. It fails if the
// operation that reports to done ends without waiting.
func awaitLockWait(t *testing.T, ctx context.Context, adapter *Adapter, done <-chan error) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		require.NoError(t, adapter.db.GetContext(ctx, &waiting, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0)`))
		if waiting {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("the operation ended without waiting for the lock: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}

// holdChange starts change on the first adapter and returns while it holds the agent row. resume
// lets it finish.
func (f *requirementLockFixture) holdChange(t *testing.T, ctx context.Context, change requirementChangeFunc) (resume func(), done <-chan error) {
	t.Helper()
	entered, released, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		result <- NewAgentRepository(f.first).WithLockedServiceRequirements(ctx, f.agent.ID, func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			close(entered)
			select {
			case <-released:
				return change(ctx, current)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	}()
	awaitGrantSignal(t, ctx, entered)
	return func() { close(released) }, result
}

func inBackground(operation func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- operation() }()
	return done
}

func TestAgentServiceRequirementsLock_SecondChangeReadsFirstResult(t *testing.T) {
	f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
	resume, first := f.holdChange(t, ctx, f.add(1))
	second := inBackground(func() error {
		return NewAgentRepository(f.second).WithLockedServiceRequirements(ctx, f.agent.ID, f.add(2))
	})
	awaitLockWait(t, ctx, f.first, second)
	resume()

	require.NoError(t, awaitGrantResult(t, ctx, first))
	require.NoError(t, awaitGrantResult(t, ctx, second))
	assert.Equal(t, []storage.ServiceRequirement{f.requirement(0), f.requirement(1), f.requirement(2)}, f.stored(t))
}

func TestAgentServiceRequirementsLock_AgentDeletion(t *testing.T) {
	t.Run("a deletion that comes first gives not found", func(t *testing.T) {
		f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
		tx, err := f.second.db.BeginTxx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(ctx, `DELETE FROM agents WHERE id = $1`, f.agent.ID)
		require.NoError(t, err)
		change := inBackground(func() error {
			return NewAgentRepository(f.first).WithLockedServiceRequirements(ctx, f.agent.ID, f.add(1))
		})
		awaitLockWait(t, ctx, f.second, change)
		require.NoError(t, tx.Commit())

		err = awaitGrantResult(t, ctx, change)
		require.ErrorIs(t, err, ports.ErrNotFound)
		require.NotErrorIs(t, err, ports.ErrRequiredServiceNotFound)
	})

	t.Run("a deletion that comes second waits", func(t *testing.T) {
		f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
		resume, change := f.holdChange(t, ctx, f.add(1))
		deletion := inBackground(func() error {
			_, err := NewAgentRepository(f.second).Delete(ctx, f.agent.ID)
			return err
		})
		awaitLockWait(t, ctx, f.second, deletion)
		resume()

		require.NoError(t, awaitGrantResult(t, ctx, change))
		require.NoError(t, awaitGrantResult(t, ctx, deletion))
		_, err := NewAgentRepository(f.first).Get(ctx, f.agent.ID)
		require.ErrorIs(t, err, ports.ErrNotFound)
	})
}

func TestAgentServiceRequirementsLock_WrittenServiceCannotBeDeletedBeforeCommit(t *testing.T) {
	f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
	repo := NewAgentRepository(f.first)
	tx, err := f.first.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	current, err := repo.readDefinition(ctx, tx, "test", f.agent.ID)
	require.NoError(t, err)
	write, err := f.add(1)(ctx, current)
	require.NoError(t, err)
	require.NoError(t, storeServiceRequirements(ctx, tx, "test", f.agent.ID, write))

	// A service with an account cannot be deleted for another reason.
	_, err = f.first.db.ExecContext(ctx, `DELETE FROM service_accounts WHERE service_id = $1`, f.services[1])
	require.NoError(t, err)
	deletion := inBackground(func() error {
		return NewPostgresThirdpartyOAuth2ProviderRepository(f.second).Delete(ctx, f.services[1])
	})
	awaitLockWait(t, ctx, f.second, deletion)
	require.NoError(t, tx.Commit())

	assert.Equal(t, storage.ErrorKindConflict, requireStorageErrorKind(t, awaitGrantResult(t, ctx, deletion)))
	assert.Equal(t, []storage.ServiceRequirement{f.requirement(0), f.requirement(1)}, f.stored(t))
}

func TestAgentServiceRequirementsLock_RefreshRotationDoesNotWait(t *testing.T) {
	f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
	session := refreshRaceSession(t, f.first, "requirement-lock", f.agent.ID)
	resume, change := f.holdChange(t, ctx, f.add(1))

	require.NoError(t, awaitGrantResult(t, ctx, inBackground(func() error {
		return NewRefreshTokenSessionRepo(f.second).MarkUsed(ctx, session.Signature)
	})))

	resume()
	require.NoError(t, awaitGrantResult(t, ctx, change))
}

func TestAgentServiceRequirementsLock_WriteTimeout(t *testing.T) {
	t.Run("a wait for the row lock ends with a timeout", func(t *testing.T) {
		f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
		resume, holder := f.holdChange(t, ctx, func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error) { return nil, nil })
		before := f.row(t)
		f.second.timeouts.Write = 100 * time.Millisecond
		recorder := recordStorageSpans(t)

		err := NewAgentRepository(f.second).WithLockedServiceRequirements(ctx, f.agent.ID, f.add(1))

		assert.Equal(t, storage.ErrorKindTimeout, requireStorageErrorKind(t, err))
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, requirementLockSpan), codes.Error, "timeout", "")
		resume()
		require.NoError(t, awaitGrantResult(t, ctx, holder))
		assert.Equal(t, before, f.row(t))
	})

	t.Run("a wait for the written service ends with a timeout", func(t *testing.T) {
		f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
		before := f.row(t)
		tx, err := f.first.db.BeginTxx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		var locked id.ServiceID
		require.NoError(t, tx.GetContext(ctx, &locked, `SELECT id FROM thirdparty_oauth2_services WHERE id = $1 FOR UPDATE`, f.services[1]))
		f.second.timeouts.Write = 100 * time.Millisecond

		err = NewAgentRepository(f.second).WithLockedServiceRequirements(ctx, f.agent.ID, f.add(1))

		assert.Equal(t, storage.ErrorKindTimeout, requireStorageErrorKind(t, err))
		assert.Equal(t, before, f.row(t))
	})

	t.Run("a wait for a connection ends with a timeout", func(t *testing.T) {
		f, ctx := newRequirementLockFixture(t), requirementTestContext(t)
		f.second.db.SetMaxOpenConns(1)
		conn, err := f.second.db.Connx(ctx)
		require.NoError(t, err)
		defer func() { _ = conn.Close() }()
		f.second.timeouts.Write = 100 * time.Millisecond

		err = NewAgentRepository(f.second).WithLockedServiceRequirements(ctx, f.agent.ID, f.add(1))

		assert.Equal(t, storage.ErrorKindTimeout, requireStorageErrorKind(t, err))
	})
}

// The writers of this test must not touch a client secret: a call panics.
type (
	unusedRequirementEncryption struct{ ports.EncryptionPort }
	unusedRequirementBranchKeys struct{ ports.BranchKeyManager }
)

// requirementReplica holds the domain services of one broker replica.
type requirementReplica struct {
	agents *agents.Service
	sets   *permissionset.Service
	groups *capability.Service
}

// requirementServiceFixture has one agent with a requirement for the first service. Its optional
// permission set has one capability for each service.
type requirementServiceFixture struct {
	first, second *Adapter
	services      []id.ServiceID
	group         *storage.CapabilityGroup
	set           *storage.PermissionSet
	agent         *storage.Agent
}

func newRequirementServiceFixture(t *testing.T, services int) *requirementServiceFixture {
	t.Helper()
	ctx := context.Background()
	replicas := newRequirementLockFixture(t)
	f := &requirementServiceFixture{first: replicas.first, second: replicas.second,
		group: &storage.CapabilityGroup{Name: "requirement writers", Description: "requirement writers"}}
	now := time.Now().UTC().Truncate(time.Microsecond)
	f.set = &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: "requirement writers", Description: "requirement writers", CreatedAt: now, UpdatedAt: now}
	for i := range services {
		service := &model.ThirdpartyOAuth2ProviderEntity{
			ID: id.NewServiceID(), DisplayName: fmt.Sprintf("Service %d", i), ClientID: "client", IssuerURI: "https://idp.example.test",
			Secret:    model.NewEncryptedSecret([]byte("ciphertext")),
			Endpoints: model.OAuth2Endpoints{TokenEndpoint: "https://idp.example.test/token", AuthorizeEndpoint: "https://idp.example.test/authorize"},
			Scopes:    []model.OAuthScope{{ScopeValue: "read", Description: "read"}},
		}
		require.NoError(t, NewPostgresThirdpartyOAuth2ProviderRepository(f.first).Create(ctx, service))
		f.services = append(f.services, service.ID)
		f.group.Capabilities = append(f.group.Capabilities, storage.Capability{
			CanonicalID: fmt.Sprintf("requirement-%d", i), Name: "read", Description: "read",
			ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: service.ID, Scopes: []string{"read"}}},
		})
	}
	require.NoError(t, NewCapabilityRepository(f.first).Create(ctx, f.group))
	for _, definition := range f.group.Capabilities {
		f.set.Capabilities = append(f.set.Capabilities, storage.CapabilityEntry{CapabilityID: definition.ID, RequirementType: storage.RequirementTypeOptional})
	}
	require.NoError(t, NewPermissionSetRepository(f.first).Create(ctx, f.set))
	f.agent = &storage.Agent{
		ID: id.NewAgentID(), DisplayName: "requirement writers", Description: "requirement writers", CreatedAt: now, UpdatedAt: now,
		PermissionSets:      []storage.AgentPermissionSetEntry{{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}},
		ServiceRequirements: []storage.ServiceRequirement{f.requirement(0)},
	}
	require.NoError(t, NewAgentRepository(f.first).Create(ctx, f.agent))
	return f
}

func (f *requirementServiceFixture) requirement(index int) storage.ServiceRequirement {
	return storage.ServiceRequirement{ServiceID: f.services[index], RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"read"}}
}

func (f *requirementServiceFixture) replica(t *testing.T, adapter *Adapter, lock ports.CapabilityModelWriteLock) *requirementReplica {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	repo, sets, definitions := NewAgentRepository(adapter), NewPermissionSetRepository(adapter), NewCapabilityRepository(adapter)
	services := NewPostgresThirdpartyOAuth2ProviderRepository(adapter)
	provider := thirdparty.NewThirdpartyOAuth2ProviderService(services, unusedRequirementEncryption{}, unusedRequirementBranchKeys{}, sets, false, logger)
	replica := &requirementReplica{
		agents: agents.NewService(repo, provider, logger, true, sets).WithCapabilities(definitions).
			WithServiceAccountLinks(repo).WithServiceRequirements(repo).WithWriteLock(lock),
		sets: permissionset.NewPermissionSetService(sets, NewUserGrantRepository(adapter), logger).
			WithCapabilities(definitions, repo).WithWriteLock(lock),
		groups: capability.NewService(definitions, definitions, NewUserGrantRepository(adapter), services, logger).WithWriteLock(lock),
	}
	t.Cleanup(replica.sets.Close)
	return replica
}

func (f *requirementServiceFixture) stored(t *testing.T) []storage.ServiceRequirement {
	t.Helper()
	agent, err := NewAgentRepository(f.first).Get(context.Background(), f.agent.ID)
	require.NoError(t, err)
	return agent.ServiceRequirements
}

type replicaOperation = func(context.Context, *requirementReplica) error

func (f *requirementServiceFixture) add(index int) replicaOperation {
	return func(ctx context.Context, replica *requirementReplica) error {
		_, err := replica.agents.AddServiceRequirement(ctx, f.agent.ID.String(), f.services[index].String(), f.requirement(index))
		return err
	}
}

// inOrder runs first on one replica and, while it holds the write lock, second on the other one.
// It fails if second does not wait.
func (f *requirementServiceFixture) inOrder(t *testing.T, first, second replicaOperation) (firstErr, secondErr error) {
	t.Helper()
	ctx := requirementTestContext(t)
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	holder := f.replica(t, f.first, gatedGrantDefinitionLock{CapabilityModelWriteLock: NewCapabilityModelLock(f.first), entered: entered, resume: resume})
	waiter := f.replica(t, f.second, NewCapabilityModelLock(f.second))

	firstDone := inBackground(func() error { return first(ctx, holder) })
	awaitGrantSignal(t, ctx, entered)
	secondDone := inBackground(func() error { return second(ctx, waiter) })
	waitGrantAdvisoryBlock(t, f.first, ctx, secondDone)
	release()
	return awaitGrantResult(t, ctx, firstDone), awaitGrantResult(t, ctx, secondDone)
}

func TestServiceRequirementChanges_KeepEveryParallelAddition(t *testing.T) {
	const additions = 50
	f, ctx := newRequirementServiceFixture(t, additions+1), requirementTestContext(t)
	replicas := []*requirementReplica{
		f.replica(t, f.first, NewCapabilityModelLock(f.first)), f.replica(t, f.second, NewCapabilityModelLock(f.second)),
	}
	start := make(chan struct{})
	results := make([]<-chan error, additions)
	want := []storage.ServiceRequirement{f.requirement(0)}
	for i := range additions {
		want = append(want, f.requirement(i+1))
		results[i] = inBackground(func() error {
			<-start
			return f.add(i+1)(ctx, replicas[i%len(replicas)])
		})
	}
	close(start)
	for _, result := range results {
		require.NoError(t, awaitGrantResult(t, ctx, result))
	}
	stored := f.stored(t)
	assert.Equal(t, f.requirement(0), stored[0])
	assert.ElementsMatch(t, want, stored)
}

func TestServiceRequirementChanges_SameServiceIsAddedOnce(t *testing.T) {
	f := newRequirementServiceFixture(t, 2)
	firstErr, secondErr := f.inOrder(t, f.add(1), f.add(1))
	require.NoError(t, firstErr)
	require.ErrorIs(t, secondErr, agents.ErrServiceRequirementExists)
	assert.Equal(t, []storage.ServiceRequirement{f.requirement(0), f.requirement(1)}, f.stored(t))
}

func TestServiceRequirementChanges_WithFullReplacement(t *testing.T) {
	newReplacement := func(f *requirementServiceFixture) replicaOperation {
		return func(ctx context.Context, replica *requirementReplica) error {
			desired := f.agent.Copy()
			desired.ServiceRequirements = []storage.ServiceRequirement{f.requirement(2)}
			return replica.agents.Update(ctx, f.agent.ID, desired, agents.UpdateInput{})
		}
	}
	t.Run("the change uses the result of the replacement", func(t *testing.T) {
		f := newRequirementServiceFixture(t, 3)
		firstErr, secondErr := f.inOrder(t, newReplacement(f), f.add(1))
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assert.Equal(t, []storage.ServiceRequirement{f.requirement(2), f.requirement(1)}, f.stored(t))
	})
	t.Run("a later replacement overwrites the change", func(t *testing.T) {
		f := newRequirementServiceFixture(t, 3)
		firstErr, secondErr := f.inOrder(t, f.add(1), newReplacement(f))
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assert.Equal(t, []storage.ServiceRequirement{f.requirement(2)}, f.stored(t))
	})
}

func TestServiceRequirementChanges_WithAgentDeletion(t *testing.T) {
	f, ctx := newRequirementServiceFixture(t, 2), requirementTestContext(t)
	tx, err := f.first.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `DELETE FROM agents WHERE id = $1`, f.agent.ID)
	require.NoError(t, err)
	replica := f.replica(t, f.second, NewCapabilityModelLock(f.second))
	change := inBackground(func() error { return f.add(1)(ctx, replica) })
	awaitLockWait(t, ctx, f.first, change)
	require.NoError(t, tx.Commit())

	err = awaitGrantResult(t, ctx, change)
	require.ErrorIs(t, err, ports.ErrNotFound)
	require.NotErrorIs(t, err, ports.ErrRequiredServiceNotFound)
}

func TestServiceRequirementChanges_NeverBreakCoverageWithPermissionSetUpdate(t *testing.T) {
	newUncovering := func(f *requirementServiceFixture) replicaOperation {
		return func(ctx context.Context, replica *requirementReplica) error {
			set := f.set.Copy()
			set.Capabilities = set.Capabilities[:1]
			return replica.sets.Update(ctx, set)
		}
	}
	for _, changeFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("change first %t", changeFirst), func(t *testing.T) {
			f := newRequirementServiceFixture(t, 2)
			first, second, wantKind := f.add(1), newUncovering(f), storage.ErrorKindConflict
			want := []storage.ServiceRequirement{f.requirement(0), f.requirement(1)}
			if !changeFirst {
				first, second, wantKind = second, first, storage.ErrorKindValidation
				want = want[:1]
			}

			firstErr, secondErr := f.inOrder(t, first, second)

			require.NoError(t, firstErr)
			assert.Equal(t, wantKind, requireStorageErrorKind(t, secondErr), "%v", secondErr)
			assert.Equal(t, want, f.stored(t))
			set, err := NewPermissionSetRepository(f.first).Get(context.Background(), f.set.ID)
			require.NoError(t, err)
			assert.Len(t, set.Capabilities, len(want))
		})
	}
}

func TestServiceRequirementChanges_WithCapabilityGroupUpdate(t *testing.T) {
	for _, changeFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("change first %t", changeFirst), func(t *testing.T) {
			f := newRequirementServiceFixture(t, 2)
			first := f.add(1)
			second := func(ctx context.Context, replica *requirementReplica) error {
				f.group.Capabilities[1].Name = "renamed"
				return replica.groups.Update(ctx, f.group)
			}
			if !changeFirst {
				first, second = second, first
			}

			firstErr, secondErr := f.inOrder(t, first, second)

			require.NoError(t, firstErr)
			require.NoError(t, secondErr)
			assert.Equal(t, []storage.ServiceRequirement{f.requirement(0), f.requirement(1)}, f.stored(t))
			group, err := NewCapabilityRepository(f.first).Get(context.Background(), f.group.ID)
			require.NoError(t, err)
			assert.Equal(t, "renamed", group.Capabilities[1].Name)
		})
	}
}
