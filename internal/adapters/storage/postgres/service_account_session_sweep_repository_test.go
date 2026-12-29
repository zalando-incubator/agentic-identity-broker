//go:build integration

package postgres

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestServiceAccountSessionSweepRepository_ListsInIDOrderWithoutTokens(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	var stored []id.SessionID
	for range 3 {
		agent := newLinkTestAgent(t, f.adapter, "sweep agent")
		require.NoError(t, NewAgentRepository(f.adapter).Create(ctx, agent))
		session := storeServiceAccountSession(t, f.repo, newServiceAccountSession(agent.ID, f.account, "token", []string{"read"}))
		stored = append(stored, session.ID)
	}
	require.NoError(t, NewUserSessionRepository(f.adapter).Create(ctx, &storage.UserSession{ID: id.NewSessionID(),
		PrincipalKind: id.PrincipalKindHuman, Principal: "alice@example.test", ServiceID: f.account.ServiceID,
		EncryptedAccessToken: []byte("human"), TokenType: "Bearer", Scope: []string{"read"}, EncryptionContext: storage.EncryptionContext{ServiceID: f.account.ServiceID}}))
	slices.SortFunc(stored, func(a, b id.SessionID) int { return compareSessionIDs(a, b) })

	first, err := f.repo.ListServiceAccountSessions(ctx, id.SessionID{}, 2)
	require.NoError(t, err)
	require.Len(t, first, 2)
	listed := []id.SessionID{first[0].ID, first[1].ID}
	assert.Equal(t, stored[:2], listed)
	second, err := f.repo.ListServiceAccountSessions(ctx, first[1].ID, 2)
	require.NoError(t, err)
	require.Len(t, second, 1, "human sessions are never listed")
	assert.Equal(t, stored[2], second[0].ID)
	for _, session := range append(first, second...) {
		assert.Equal(t, id.PrincipalKindAgent, session.PrincipalKind)
		assert.Empty(t, session.EncryptedAccessToken, "no token column is selected")
		assert.Empty(t, session.EncryptedRefreshToken)
		assert.Equal(t, f.account.ServiceID, session.ServiceID)
		assert.Equal(t, f.account.ID, *session.ServiceAccountID)
		assert.Equal(t, f.account.Version, *session.ServiceAccountVersion)
		assert.False(t, session.UpdatedAt.IsZero())
	}
	empty, err := f.repo.ListServiceAccountSessions(ctx, second[0].ID, 2)
	require.NoError(t, err)
	assert.Empty(t, empty)
	_, err = f.repo.ListServiceAccountSessions(ctx, id.SessionID{}, 0)
	requireServiceAccountSessionErrorKind(t, err, storage.ErrorKindValidation)
}

func compareSessionIDs(a, b id.SessionID) int {
	return slices.Compare(a[:], b[:])
}

func TestServiceAccountSessionSweepRepository_DeleteUnchanged(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	session := storeServiceAccountSession(t, f.repo, f.newSession("token", []string{"read"}))
	listed, err := f.repo.ListServiceAccountSessions(ctx, id.SessionID{}, 10)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	removed, err := f.repo.DeleteUnchanged(ctx, session.ID, listed[0].UpdatedAt.Add(-time.Second))
	require.NoError(t, err)
	assert.False(t, removed, "a session replaced after it was listed survives")
	_, err = f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)

	removed, err = f.repo.DeleteUnchanged(ctx, session.ID, listed[0].UpdatedAt)
	require.NoError(t, err)
	assert.True(t, removed)
	_, err = f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	requireServiceAccountSessionErrorKind(t, err, storage.ErrorKindNotFound)

	removed, err = f.repo.DeleteUnchanged(ctx, session.ID, listed[0].UpdatedAt)
	require.NoError(t, err)
	assert.False(t, removed)
}

func TestServiceAccountSessionSweepRepository_DeleteWaitsForALockedReplacement(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	session := storeServiceAccountSession(t, f.repo, f.newSession("token-old", []string{"read"}))
	listed, err := f.repo.ListServiceAccountSessions(ctx, id.SessionID{}, 10)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	done := make(chan deletion, 1)
	var early *deletion
	waited := false
	_, err = f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
		func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
			require.NotNil(t, current)
			go func() {
				removed, err := f.repo.DeleteUnchanged(ctx, session.ID, listed[0].UpdatedAt)
				done <- deletion{removed, err}
			}()
			early, waited = waitForSweepLockWait(t, f.adapter, done)
			return f.newSession("token-new", []string{"read"}), nil
		})
	require.Nil(t, early, "the sweep finished while the acquisition held the row")
	require.True(t, waited, "the sweep's DELETE never waited on the row lock")
	require.NoError(t, err, "the acquisition replaces the row it read")

	result := <-done
	require.NoError(t, result.err)
	assert.False(t, result.removed, "the sweep finds the row replaced after it was listed")
	found, err := f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, []byte("token-new"), found.EncryptedAccessToken)
}

// waitForSweepLockWait polls until the sweep's DELETE waits on a lock, or reports the result the
// DELETE returned without waiting. It gives up after five seconds.
func waitForSweepLockWait(t *testing.T, adapter *Adapter, done <-chan deletion) (*deletion, bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		err := adapter.db.GetContext(context.Background(), &waiting, `SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE 'DELETE FROM user_sessions%'`)
		require.NoError(t, err)
		if waiting > 0 {
			return nil, true
		}
		select {
		case result := <-done:
			return &result, false
		case <-deadline:
			return nil, false
		case <-ticker.C:
		}
	}
}

type deletion struct {
	removed bool
	err     error
}
