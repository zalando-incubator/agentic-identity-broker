//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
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
