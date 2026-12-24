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

func TestUpdateWithClientIdentityChangeAppendsOneHistoryRowPerChange(t *testing.T) {
	store := newClientIdentityStore(t)
	serviceID := store.seedService(t, "client-A")
	changedAt := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	for epoch, clientID := range []id.ClientID{"client-B", "client-A"} {
		entity, err := store.providers.Get(store.ctx, serviceID)
		require.NoError(t, err)
		entity.ClientID = clientID
		version := entity.Version

		require.NoError(t, store.providers.UpdateWithClientIdentityChange(store.ctx, entity, version, clientID, changedAt.Add(time.Duration(epoch)*time.Minute)))

		assert.Equal(t, int64(epoch+1), entity.ClientIdentityEpoch)
		assert.Equal(t, version+1, entity.Version)
		read, err := store.providers.Get(store.ctx, serviceID)
		require.NoError(t, err)
		assert.Equal(t, int64(epoch+1), read.ClientIdentityEpoch)
		assert.Equal(t, clientID, read.ClientID)
	}

	history := store.history(t, serviceID)
	require.Len(t, history, 2)
	assert.Equal(t, model.ClientIdentityChange{Epoch: 1, ClientID: "client-B", ChangedAt: changedAt}, normalizedChange(history[0]))
	assert.Equal(t, model.ClientIdentityChange{Epoch: 2, ClientID: "client-A", ChangedAt: changedAt.Add(time.Minute)}, normalizedChange(history[1]))
}

func TestUpdateNeverChangesTheClientIdentityEpoch(t *testing.T) {
	store := newClientIdentityStore(t)
	serviceID := store.seedService(t, "client-A", model.ClientIdentityChange{Epoch: 1, ClientID: "client-A", ChangedAt: time.Now().UTC()})
	entity, err := store.providers.Get(store.ctx, serviceID)
	require.NoError(t, err)
	entity.ClientID = "client-B"
	entity.DisplayName = "Renamed"

	require.NoError(t, store.providers.Update(store.ctx, entity, &entity.Version))

	read, err := store.providers.Get(store.ctx, serviceID)
	require.NoError(t, err)
	assert.Equal(t, int64(1), read.ClientIdentityEpoch)
	assert.Len(t, store.history(t, serviceID), 1)
}

func TestUpdateWithClientIdentityChangeWritesNothingWhenRejected(t *testing.T) {
	store := newClientIdentityStore(t)
	for _, test := range []struct {
		name    string
		prepare func(*testing.T, id.ServiceID, *model.ThirdpartyOAuth2ProviderEntity) (int64, id.ClientID)
		kind    storage.ErrorKind
		cause   error
	}{
		{name: "version conflict", kind: storage.ErrorKindConflict, prepare: func(_ *testing.T, _ id.ServiceID, entity *model.ThirdpartyOAuth2ProviderEntity) (int64, id.ClientID) {
			return entity.Version - 1, entity.ClientID
		}},
		{name: "issuer change with sessions", kind: storage.ErrorKindConflict, cause: storage.ErrIssuerChangeHasSessions, prepare: func(t *testing.T, serviceID id.ServiceID, entity *model.ThirdpartyOAuth2ProviderEntity) (int64, id.ClientID) {
			store.seedSession(t, "issuer@example.com", serviceID, seededSession{established: clientIDPointer("client-A")})
			resource := "https://api.example.test/mcp"
			attempted := time.Now().UTC()
			entity.Discovery = model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &resource}
			entity.DiscoveryStatus = model.DiscoveryStatus{LastAttemptAt: &attempted, LastSuccessAt: &attempted}
			entity.IssuerURI = "https://other-issuer.example.test"
			return entity.Version, entity.ClientID
		}},
		{name: "empty changed client ID", kind: storage.ErrorKindValidation, prepare: func(_ *testing.T, _ id.ServiceID, entity *model.ThirdpartyOAuth2ProviderEntity) (int64, id.ClientID) {
			return entity.Version, ""
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			serviceID := store.seedService(t, "client-A")
			entity, err := store.providers.Get(store.ctx, serviceID)
			require.NoError(t, err)
			before := entity.Copy()
			entity.ClientID = "client-B"
			version, current := test.prepare(t, serviceID, entity)

			err = store.providers.UpdateWithClientIdentityChange(store.ctx, entity, version, current, time.Now().UTC())

			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, test.kind, storageErr.Kind)
			if test.cause != nil {
				require.ErrorIs(t, err, test.cause)
			}
			read, err := store.providers.Get(store.ctx, serviceID)
			require.NoError(t, err)
			assert.Equal(t, before.Version, read.Version)
			assert.Equal(t, before.ClientID, read.ClientID)
			assert.Zero(t, read.ClientIdentityEpoch)
			assert.Empty(t, store.history(t, serviceID))
		})
	}
}

func TestUpdateWithClientIdentityChangeDoesNotWaitForALockedSession(t *testing.T) {
	store := newClientIdentityStore(t)
	serviceID := store.seedService(t, "client-A")
	sessionID := store.seedSession(t, "locked@example.com", serviceID, seededSession{established: clientIDPointer("client-A")})
	locker, err := store.db.BeginTx(store.ctx, nil)
	require.NoError(t, err)
	defer func() { _ = locker.Rollback() }()
	_, err = locker.ExecContext(store.ctx, `SELECT id FROM user_sessions WHERE id = $1 FOR UPDATE`, sessionID)
	require.NoError(t, err)
	entity, err := store.providers.Get(store.ctx, serviceID)
	require.NoError(t, err)
	entity.ClientID = "client-B"
	bounded, cancel := context.WithTimeout(store.ctx, 5*time.Second)
	defer cancel()

	require.NoError(t, store.providers.UpdateWithClientIdentityChange(bounded, entity, entity.Version, "client-B", time.Now().UTC()))

	assert.Len(t, store.history(t, serviceID), 1)
}

func normalizedChange(change model.ClientIdentityChange) model.ClientIdentityChange {
	change.ChangedAt = change.ChangedAt.UTC()
	return change
}
