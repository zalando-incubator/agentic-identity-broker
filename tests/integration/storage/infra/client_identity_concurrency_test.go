//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestFirstSessionReadAfterAClientIDChangeSeesTheInvalidationWhileTheSessionIsLocked(t *testing.T) {
	store := newClientIdentityStore(t)
	serviceID := store.seedService(t, "client-A")
	principal := id.Principal("refreshing@example.com")
	sessionID := store.seedSession(t, principal, serviceID, seededSession{established: clientIDPointer("client-A"), epoch: epochPointer(0)})
	refresh, err := store.db.BeginTx(store.ctx, nil)
	require.NoError(t, err)
	defer func() { _ = refresh.Rollback() }()
	_, err = refresh.ExecContext(store.ctx, `SELECT id FROM user_sessions WHERE id = $1 FOR UPDATE`, sessionID)
	require.NoError(t, err)
	entity, err := store.providers.Get(store.ctx, serviceID)
	require.NoError(t, err)
	entity.ClientID = "client-B"
	require.NoError(t, store.providers.UpdateWithClientIdentityChange(store.ctx, entity, entity.Version, "client-B", time.Now().UTC()))

	session, err := store.sessions.FindByPrincipalAndService(store.ctx, principal, serviceID)

	require.NoError(t, err)
	require.NotNil(t, session)
	assert.True(t, session.ClientIdentitySuperseded)
	assert.True(t, session.ClientIDInvalidated())
}
