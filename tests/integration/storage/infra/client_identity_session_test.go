//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// TestClientIdentitySessionProjections covers every session read that projects usability: a
// superseded row and a persisted-invalidated row are unusable, a current row stays usable.
func TestClientIdentitySessionProjections(t *testing.T) {
	store := newClientIdentityStore(t)
	principal := id.NewPrincipal("projections@example.com")
	expired := time.Now().Add(-time.Minute)
	invalidatedAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)

	usableService := store.seedService(t, "A")
	store.seedSession(t, principal, usableService, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0), accessExpiry: expired, refresh: true})
	supersededService := store.seedService(t, "B", model.ClientIdentityChange{Epoch: 1, ClientID: "B", ChangedAt: time.Now()})
	store.seedSession(t, principal, supersededService, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0), accessExpiry: expired, refresh: true})
	invalidatedService := store.seedService(t, "")
	store.seedSession(t, principal, invalidatedService, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0), invalidatedAt: &invalidatedAt, accessExpiry: expired, refresh: true})

	t.Run("FindByPrincipalAndService", func(t *testing.T) {
		usable, err := store.sessions.FindByPrincipalAndService(store.ctx, principal, usableService)
		require.NoError(t, err)
		assert.False(t, usable.ClientIDInvalidated())
		assert.True(t, usable.CanRefresh())

		superseded, err := store.sessions.FindByPrincipalAndService(store.ctx, principal, supersededService)
		require.NoError(t, err)
		assert.True(t, superseded.ClientIdentitySuperseded)
		assert.Nil(t, superseded.ClientIDInvalidatedAt)
		assert.True(t, superseded.RequiresReauthentication())
		assert.False(t, superseded.CanRefresh())
		assert.Nil(t, superseded.LockedService, "only the locked read fills the locked service state")

		invalidated, err := store.sessions.FindByPrincipalAndService(store.ctx, principal, invalidatedService)
		require.NoError(t, err)
		assert.False(t, invalidated.ClientIdentitySuperseded)
		require.NotNil(t, invalidated.ClientIDInvalidatedAt)
		assert.True(t, invalidated.ClientIDInvalidatedAt.Equal(invalidatedAt))
		assert.True(t, invalidated.RequiresReauthentication())
	})

	t.Run("ListSummariesByPrincipal", func(t *testing.T) {
		summaries, err := store.sessions.ListSummariesByPrincipal(store.ctx, principal)
		require.NoError(t, err)
		requires := map[id.ServiceID]bool{}
		for _, summary := range summaries {
			requires[summary.ServiceID] = summary.RequiresReauthentication
			assert.Equal(t, summary.RequiresReauthentication, summary.IsExpired)
		}
		assert.Equal(t, map[id.ServiceID]bool{usableService: false, supersededService: true, invalidatedService: true}, requires)
	})

	t.Run("ListActiveServiceIDsByPrincipal", func(t *testing.T) {
		serviceIDs, err := store.sessions.ListActiveServiceIDsByPrincipal(store.ctx, principal)
		require.NoError(t, err)
		assert.Equal(t, []id.ServiceID{usableService}, serviceIDs)
	})

	t.Run("ListActiveByPrincipal", func(t *testing.T) {
		sessions, err := store.sessions.ListActiveByPrincipal(store.ctx, principal)
		require.NoError(t, err)
		require.Len(t, sessions, 1)
		assert.Equal(t, usableService, sessions[0].ServiceID)
	})

	t.Run("ListExpiringSessions", func(t *testing.T) {
		// A zero lookahead selects by access-token expiry alone.
		now := time.Now()
		sessions, err := store.sessions.ListExpiringSessions(store.ctx, storage.SessionSweepSelection{Now: now, Threshold: now}, storage.SessionExpiryCursor{}, 1000)
		require.NoError(t, err)
		listed := map[id.ServiceID]bool{}
		for _, session := range sessions {
			listed[session.ServiceID] = true
		}
		assert.Equal(t, map[id.ServiceID]bool{usableService: true}, listed)
	})

	t.Run("CountSessionsByExpiry", func(t *testing.T) {
		groups, err := store.sessions.CountSessionsByExpiry(store.ctx, time.Now(), time.Now())
		require.NoError(t, err)
		usable := map[id.ServiceID]bool{}
		for _, group := range groups {
			usable[group.ServiceID] = group.RefreshUsable
		}
		assert.Equal(t, map[id.ServiceID]bool{usableService: true, supersededService: false, invalidatedService: false}, usable)
	})
}

func TestClientIdentityLockedSessionRead(t *testing.T) {
	t.Run("does not lock the service row and fills the locked service state", func(t *testing.T) {
		store := newClientIdentityStore(t)
		principal := id.NewPrincipal("binding@example.com")
		serviceID := store.seedService(t, "")
		store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0)})

		tx, err := store.db.BeginTx(store.ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback() //nolint:errcheck // the test only holds the lock
		_, err = tx.ExecContext(store.ctx, `SELECT id FROM thirdparty_oauth2_services WHERE id = $1 FOR UPDATE`, serviceID)
		require.NoError(t, err)

		ctx, cancel := context.WithTimeout(store.ctx, 5*time.Second)
		defer cancel()
		var binding *storage.LockedServiceState
		_, err = store.sessions.WithLockedSession(ctx, principal, serviceID, func(_ context.Context, session *storage.UserSession) (bool, error) {
			binding = session.LockedService
			return false, nil
		})
		require.NoError(t, err)
		require.NotNil(t, binding)
		assert.Equal(t, int64(1), binding.Version)
		assert.Equal(t, model.CredentialSourceFilesystem, binding.CredentialSource)
		require.NotNil(t, binding.CanonicalID)
		assert.Equal(t, "fs-"+serviceID.String()[:8], *binding.CanonicalID)
	})

	t.Run("a read that waited for the row lock sees a client-ID change committed during the wait", func(t *testing.T) {
		store := newClientIdentityStore(t)
		principal := id.NewPrincipal("waiting@example.com")
		serviceID := store.seedService(t, "A")
		sessionID := store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0), refresh: true})

		holder, err := store.db.BeginTx(store.ctx, nil)
		require.NoError(t, err)
		defer holder.Rollback() //nolint:errcheck // committed below; the rollback is a no-op afterwards
		_, err = holder.ExecContext(store.ctx, `SELECT id FROM user_sessions WHERE id = $1 FOR UPDATE`, sessionID)
		require.NoError(t, err)

		type observed struct {
			superseded bool
			canRefresh bool
			err        error
		}
		done := make(chan observed, 1)
		go func() {
			var seen observed
			_, seen.err = store.sessions.WithLockedSession(store.ctx, principal, serviceID, func(_ context.Context, session *storage.UserSession) (bool, error) {
				seen.superseded, seen.canRefresh = session.ClientIdentitySuperseded, session.CanRefresh()
				return false, nil
			})
			done <- seen
		}()

		require.Eventually(t, func() bool {
			var waiting int
			if err := store.db.QueryRowContext(store.ctx, `SELECT COUNT(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
				return false
			}
			return waiting > 0
		}, 5*time.Second, 20*time.Millisecond, "the locked read must wait for the session row")

		_, err = store.db.ExecContext(store.ctx, `UPDATE thirdparty_oauth2_services SET client_id = 'B', client_identity_epoch = 1 WHERE id = $1`, serviceID)
		require.NoError(t, err)
		_, err = store.db.ExecContext(store.ctx, `INSERT INTO service_client_identity_changes (service_id, epoch, client_id, changed_at) VALUES ($1, 1, 'B', NOW())`, serviceID)
		require.NoError(t, err)
		require.NoError(t, holder.Commit())

		select {
		case seen := <-done:
			require.NoError(t, seen.err)
			assert.True(t, seen.superseded)
			assert.False(t, seen.canRefresh, "a superseded session must not reach the provider")
		case <-time.After(10 * time.Second):
			t.Fatal("the locked read did not finish")
		}
	})
}

func TestClientIdentitySessionWrites(t *testing.T) {
	store := newClientIdentityStore(t)

	newSession := func(principal id.Principal, serviceID id.ServiceID, callbackID string, epoch int64) *storage.UserSession {
		now := time.Now().UTC().Truncate(time.Microsecond)
		expiry := now.Add(time.Hour)
		return &storage.UserSession{
			ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID, CallbackID: callbackID,
			UpstreamClientID: clientIDPointer("A"), ClientIdentityEpoch: epoch,
			EncryptedAccessToken: []byte("access"), EncryptedRefreshToken: []byte("refresh"), TokenType: "Bearer",
			AccessTokenExpiresAt: &expiry, Scope: []string{"read"},
			EncryptionContext: storage.EncryptionContext{ServiceID: serviceID},
			InitiatedAt:       now, CreatedAt: now, UpdatedAt: now,
		}
	}
	persisted := func(t *testing.T, sessionID id.SessionID) (epoch *int64, invalidatedAt *time.Time) {
		t.Helper()
		require.NoError(t, store.db.QueryRowContext(store.ctx, `SELECT client_identity_epoch, client_id_invalidated_at FROM user_sessions WHERE id = $1`, sessionID).Scan(&epoch, &invalidatedAt))
		return epoch, invalidatedAt
	}

	t.Run("insert stores the epoch and no invalidation", func(t *testing.T) {
		serviceID := store.seedService(t, "A")
		session := newSession(id.NewPrincipal("insert@example.com"), serviceID, "callback-1", 4)
		require.NoError(t, store.sessions.Create(store.ctx, session))
		epoch, invalidatedAt := persisted(t, session.ID)
		require.NotNil(t, epoch)
		assert.Equal(t, int64(4), *epoch)
		assert.Nil(t, invalidatedAt)
	})

	t.Run("CreateIfAbsent stores the epoch and no invalidation", func(t *testing.T) {
		serviceID := store.seedService(t, "A")
		session := newSession(id.NewPrincipal("absent@example.com"), serviceID, "callback-1", 2)
		stored, err := store.sessions.CreateIfAbsent(store.ctx, session)
		require.NoError(t, err)
		epoch, invalidatedAt := persisted(t, stored.ID)
		require.NotNil(t, epoch)
		assert.Equal(t, int64(2), *epoch)
		assert.Nil(t, invalidatedAt)
	})

	t.Run("upsert replaces the epoch and clears a persisted invalidation", func(t *testing.T) {
		serviceID := store.seedService(t, "")
		principal := id.NewPrincipal("upsert@example.com")
		invalidatedAt := time.Now()
		sessionID := store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("X"), epoch: epochPointer(0), invalidatedAt: &invalidatedAt})
		require.NoError(t, store.sessions.Create(store.ctx, newSession(principal, serviceID, "callback-2", 3)))
		epoch, storedInvalidation := persisted(t, sessionID)
		require.NotNil(t, epoch)
		assert.Equal(t, int64(3), *epoch)
		assert.Nil(t, storedInvalidation)
	})

	t.Run("the same generation persists a detected invalidation", func(t *testing.T) {
		serviceID := store.seedService(t, "")
		principal := id.NewPrincipal("detect@example.com")
		sessionID := store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0)})
		detectedAt := time.Now().UTC().Truncate(time.Microsecond)
		_, err := store.sessions.WithLockedSession(store.ctx, principal, serviceID, func(_ context.Context, session *storage.UserSession) (bool, error) {
			session.ClientIDInvalidatedAt = &detectedAt
			return true, nil
		})
		require.NoError(t, err)
		epoch, invalidatedAt := persisted(t, sessionID)
		require.NotNil(t, invalidatedAt)
		assert.True(t, invalidatedAt.Equal(detectedAt))
		require.NotNil(t, epoch)
		assert.Equal(t, int64(0), *epoch)
	})

	t.Run("the same generation keeps a stored invalidation and the epoch", func(t *testing.T) {
		serviceID := store.seedService(t, "")
		principal := id.NewPrincipal("keep@example.com")
		storedAt := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
		sessionID := store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("A"), epoch: epochPointer(1), invalidatedAt: &storedAt})
		_, err := store.sessions.WithLockedSession(store.ctx, principal, serviceID, func(_ context.Context, session *storage.UserSession) (bool, error) {
			session.ClientIDInvalidatedAt, session.ClientIdentityEpoch = nil, 7
			return true, nil
		})
		require.NoError(t, err)
		epoch, invalidatedAt := persisted(t, sessionID)
		require.NotNil(t, invalidatedAt)
		assert.True(t, invalidatedAt.Equal(storedAt))
		require.NotNil(t, epoch)
		assert.Equal(t, int64(1), *epoch)
	})

	t.Run("a new generation writes the epoch and clears the invalidation", func(t *testing.T) {
		serviceID := store.seedService(t, "")
		principal := id.NewPrincipal("generation@example.com")
		storedAt := time.Now().Add(-time.Hour)
		sessionID := store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("A"), epoch: epochPointer(0), invalidatedAt: &storedAt})
		_, err := store.sessions.WithLockedSession(store.ctx, principal, serviceID, func(_ context.Context, session *storage.UserSession) (bool, error) {
			session.CallbackID, session.UpstreamClientID = "callback-2", clientIDPointer("B")
			session.ClientIDInvalidatedAt, session.ClientIdentityEpoch = nil, 5
			return true, nil
		})
		require.NoError(t, err)
		epoch, invalidatedAt := persisted(t, sessionID)
		assert.Nil(t, invalidatedAt)
		require.NotNil(t, epoch)
		assert.Equal(t, int64(5), *epoch)
	})
}
