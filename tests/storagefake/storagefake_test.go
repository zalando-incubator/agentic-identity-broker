package storagefake_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
)

// TestSessionReadsDeriveClientIdentitySuperseded checks that the fake derives the superseded
// flag with storage.ClientIdentitySuperseded, as the PostgreSQL session reads do.
func TestSessionReadsDeriveClientIdentitySuperseded(t *testing.T) {
	ctx := context.Background()
	fake := storagefake.New()
	service := &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), ClientID: "client-A", CredentialSource: model.CredentialSourceStored}
	require.NoError(t, fake.Services().Create(ctx, service))
	clientA, clientB := id.ClientID("client-A"), id.ClientID("client-B")
	oldSession := &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: "old@example.com", ServiceID: service.ID, UpstreamClientID: &clientA}
	legacySession := &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: "legacy@example.com", ServiceID: service.ID}
	for _, session := range []*storage.UserSession{oldSession, legacySession} {
		require.NoError(t, fake.UserSessions().Create(ctx, session))
	}

	read := func(t *testing.T, principal id.Principal) map[string]bool {
		t.Helper()
		found, err := fake.UserSessions().FindByPrincipalAndService(ctx, principal, service.ID)
		require.NoError(t, err)
		require.NotNil(t, found)
		byID, err := fake.UserSessions().Get(ctx, found.ID)
		require.NoError(t, err)
		locked, err := fake.SessionRefresh().WithLockedSession(ctx, principal, service.ID, func(context.Context, *storage.UserSession) (bool, error) { return false, nil })
		require.NoError(t, err)
		return map[string]bool{"find": found.ClientIdentitySuperseded, "get": byID.ClientIdentitySuperseded, "locked": locked.ClientIdentitySuperseded}
	}
	assert.Equal(t, map[string]bool{"find": false, "get": false, "locked": false}, read(t, oldSession.Principal))

	updated := service.Copy()
	updated.ClientID = clientB
	require.NoError(t, fake.Services().UpdateWithClientIdentityChange(ctx, updated, 1, clientB, time.Now()))
	newSession := &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: "new@example.com", ServiceID: service.ID, UpstreamClientID: &clientB, ClientIdentityEpoch: updated.ClientIdentityEpoch}
	require.NoError(t, fake.UserSessions().Create(ctx, newSession))

	superseded := map[string]bool{"find": true, "get": true, "locked": true}
	current := map[string]bool{"find": false, "get": false, "locked": false}
	assert.Equal(t, superseded, read(t, oldSession.Principal), "a session established with the old client ID")
	assert.Equal(t, superseded, read(t, legacySession.Principal), "a session without an Established Client ID before a recorded change")
	assert.Equal(t, current, read(t, newSession.Principal), "a session established with the current client ID")

	reverted := updated.Copy()
	reverted.ClientID = clientA
	require.NoError(t, fake.Services().UpdateWithClientIdentityChange(ctx, reverted, updated.Version, clientA, time.Now()))
	assert.Equal(t, superseded, read(t, oldSession.Principal), "a revert keeps the old session superseded")
	assert.Equal(t, superseded, read(t, newSession.Principal), "the revert supersedes the session established with client B")
}
