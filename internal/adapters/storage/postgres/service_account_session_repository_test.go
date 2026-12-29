//go:build integration

package postgres

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type serviceAccountSessionFixture struct {
	adapter *Adapter
	repo    *ServiceAccountSessionRepository
	agent   *storage.Agent
	account *model.ServiceAccount
}

func newServiceAccountSessionFixture(t *testing.T) *serviceAccountSessionFixture {
	t.Helper()
	adapter, cleanup := setupMigratedAdapter(t)
	t.Cleanup(cleanup)
	account := newLinkTestAccount(t, adapter)
	agent := newLinkTestAgent(t, adapter, "session owner")
	require.NoError(t, NewAgentRepository(adapter).Create(context.Background(), agent))
	return &serviceAccountSessionFixture{adapter: adapter, repo: NewServiceAccountSessionRepository(adapter), agent: agent, account: account}
}

func (f *serviceAccountSessionFixture) newSession(token string, scopes []string) *storage.UserSession {
	return newServiceAccountSession(f.agent.ID, f.account, token, scopes)
}

func newServiceAccountSession(agentID id.AgentID, account *model.ServiceAccount, token string, scopes []string) *storage.UserSession {
	now := time.Now().UTC().Truncate(time.Microsecond)
	expiry := now.Add(time.Hour)
	accountID, version := account.ID, account.Version
	return &storage.UserSession{
		ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindAgent, Principal: id.NewPrincipal(agentID.String()),
		ServiceID: account.ServiceID, EncryptedAccessToken: []byte(token), TokenType: "Bearer",
		AccessTokenExpiresAt: &expiry, Scope: []string{"read"}, EncryptionContext: storage.EncryptionContext{ServiceID: account.ServiceID},
		InitiatedAt: now, CreatedAt: now, UpdatedAt: now,
		ServiceAccountID: &accountID, ServiceAccountVersion: &version, RequestedScopes: scopes,
	}
}

func storeServiceAccountSession(t *testing.T, repo *ServiceAccountSessionRepository, session *storage.UserSession) *storage.UserSession {
	t.Helper()
	agentID, err := id.ParseAgentID(session.Principal.String())
	require.NoError(t, err)
	stored, err := repo.WithLockedServiceAccountSession(context.Background(), agentID, session.ServiceID,
		func(context.Context, *storage.UserSession) (*storage.UserSession, error) { return session, nil })
	require.NoError(t, err)
	return stored
}

func requireServiceAccountSessionErrorKind(t *testing.T, err error, kind storage.ErrorKind) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
}

func TestServiceAccountSessionRepository_FindByAgentAndService(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	_, err := f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	requireServiceAccountSessionErrorKind(t, err, storage.ErrorKindNotFound)
	require.ErrorIs(t, err, ports.ErrNotFound)

	human := &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: id.NewPrincipal(f.agent.ID.String()),
		ServiceID: f.account.ServiceID, EncryptedAccessToken: []byte("human-token"), TokenType: "Bearer", Scope: []string{"read"},
		EncryptionContext: storage.EncryptionContext{ServiceID: f.account.ServiceID}}
	require.NoError(t, NewUserSessionRepository(f.adapter).Create(ctx, human))
	_, err = f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	requireServiceAccountSessionErrorKind(t, err, storage.ErrorKindNotFound)

	session := f.newSession("agent-token", []string{"read"})
	storeServiceAccountSession(t, f.repo, session)
	found, err := f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, session.ID, found.ID)
	assert.Equal(t, id.PrincipalKindAgent, found.PrincipalKind)
	assert.Equal(t, []byte("agent-token"), found.EncryptedAccessToken)
	assert.Empty(t, found.EncryptedRefreshToken)
	assert.Equal(t, f.account.ID, *found.ServiceAccountID)
	assert.Equal(t, f.account.Version, *found.ServiceAccountVersion)
	assert.Equal(t, []string{"read"}, found.RequestedScopes)
	assert.Equal(t, []string{"read"}, found.Scope)
	assert.WithinDuration(t, *session.AccessTokenExpiresAt, *found.AccessTokenExpiresAt, 0)

	humanFound, err := NewUserSessionRepository(f.adapter).FindByPrincipalAndService(ctx, id.NewPrincipal(f.agent.ID.String()), f.account.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, human.ID, humanFound.ID, "the same-text human session is untouched")
	assert.Nil(t, humanFound.ServiceAccountID)
}

func TestServiceAccountSessionRepository_LockedReplaceInsertsAndUpdatesInPlace(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	var seen []*storage.UserSession
	kept, err := f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
		func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
			seen = append(seen, current)
			return nil, nil
		})
	require.NoError(t, err)
	assert.Nil(t, kept, "nothing stored and nothing current")
	require.Equal(t, []*storage.UserSession{nil}, seen)

	first := storeServiceAccountSession(t, f.repo, f.newSession("token-v1", []string{"read"}))
	replacement := f.newSession("token-v2", []string{"read", "write"})
	stored, err := f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
		func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
			require.NotNil(t, current)
			assert.Equal(t, first.ID, current.ID)
			assert.Equal(t, []byte("token-v1"), current.EncryptedAccessToken)
			return replacement, nil
		})
	require.NoError(t, err)
	assert.Equal(t, first.ID, stored.ID, "a replacement keeps the session ID")
	found, err := f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, found.ID)
	assert.Equal(t, []byte("token-v2"), found.EncryptedAccessToken)
	assert.Equal(t, []string{"read", "write"}, found.RequestedScopes)

	kept, err = f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
		func(context.Context, *storage.UserSession) (*storage.UserSession, error) { return nil, nil })
	require.NoError(t, err)
	assert.Equal(t, first.ID, kept.ID, "a nil replacement keeps the current session")
	assert.Equal(t, []byte("token-v2"), kept.EncryptedAccessToken)
}

func TestServiceAccountSessionRepository_LockedReplaceKeepsStoredIdentityWhenCallbackMutatesCurrent(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	first := storeServiceAccountSession(t, f.repo, f.newSession("token-v1", []string{"read"}))
	reloadedFirst, err := f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)

	stored, err := f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
		func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
			*current = *f.newSession("token-v2", []string{"read"})
			current.InitiatedAt = current.InitiatedAt.Add(time.Hour)
			return current, nil
		})
	require.NoError(t, err)
	assert.Equal(t, first.ID, stored.ID, "the locked row's ID wins over a callback that overwrites current in place")

	found, err := f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, found.ID)
	assert.Equal(t, []byte("token-v2"), found.EncryptedAccessToken)
	assert.WithinDuration(t, reloadedFirst.InitiatedAt, found.InitiatedAt, 0, "a replacement keeps the stored initiation time")
	assert.WithinDuration(t, found.InitiatedAt, stored.InitiatedAt, 0, "the returned session matches the stored row")
	assert.WithinDuration(t, found.CreatedAt, stored.CreatedAt, 0)
}

func TestServiceAccountSessionRepository_ScopeLessSessionRoundTrips(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	storeServiceAccountSession(t, f.repo, f.newSession("scope-less", []string{}))
	found, err := f.repo.FindByAgentAndService(context.Background(), f.agent.ID, f.account.ServiceID)
	require.NoError(t, err)
	require.NotNil(t, found.RequestedScopes)
	assert.Empty(t, found.RequestedScopes)
}

func TestServiceAccountSessionRepository_ConcurrentReplacementsAreSerialized(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	other := NewServiceAccountSessionRepository(f.adapter)
	var active, maxActive, calls atomic.Int32
	var wg sync.WaitGroup
	for i, repo := range []*ServiceAccountSessionRepository{f.repo, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.WithLockedServiceAccountSession(context.Background(), f.agent.ID, f.account.ServiceID,
				func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
					now := active.Add(1)
					for {
						previous := maxActive.Load()
						if now <= previous || maxActive.CompareAndSwap(previous, now) {
							break
						}
					}
					calls.Add(1)
					time.Sleep(100 * time.Millisecond)
					active.Add(-1)
					if current != nil {
						return nil, nil
					}
					return f.newSession([]string{"first", "second"}[i], []string{"read"}), nil
				})
			assert.NoError(t, err)
		}()
	}
	wg.Wait()
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, int32(1), maxActive.Load(), "the advisory lock serializes replacement per agent and service")
	count := 0
	require.NoError(t, f.adapter.db.GetContext(context.Background(), &count,
		`SELECT COUNT(*) FROM user_sessions WHERE principal_kind = 'agent' AND principal = $1`, f.agent.ID.String()))
	assert.Equal(t, 1, count)
}

func TestServiceAccountSessionRepository_RejectsInvalidReplacements(t *testing.T) {
	f := newServiceAccountSessionFixture(t)
	ctx := context.Background()
	otherAccount := newLinkTestAccount(t, f.adapter)
	for _, tc := range []struct {
		name   string
		mutate func(*storage.UserSession)
		kind   storage.ErrorKind
	}{
		{"human kind", func(s *storage.UserSession) { s.PrincipalKind = id.PrincipalKindHuman }, storage.ErrorKindValidation},
		{"another owner", func(s *storage.UserSession) { s.Principal = id.NewPrincipal(id.NewAgentID().String()) }, storage.ErrorKindValidation},
		{"missing source", func(s *storage.UserSession) { s.ServiceAccountVersion = nil }, storage.ErrorKindValidation},
		{"account of another service", func(s *storage.UserSession) {
			accountID := otherAccount.ID
			s.ServiceAccountID = &accountID
		}, storage.ErrorKindValidation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := f.newSession("invalid", []string{"read"})
			tc.mutate(session)
			_, err := f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
				func(context.Context, *storage.UserSession) (*storage.UserSession, error) { return session, nil })
			requireServiceAccountSessionErrorKind(t, err, tc.kind)
		})
	}
	callbackErr := errors.New("source failed")
	_, err := f.repo.WithLockedServiceAccountSession(ctx, f.agent.ID, f.account.ServiceID,
		func(context.Context, *storage.UserSession) (*storage.UserSession, error) { return nil, callbackErr })
	require.ErrorIs(t, err, callbackErr)
	_, err = f.repo.FindByAgentAndService(ctx, f.agent.ID, f.account.ServiceID)
	requireServiceAccountSessionErrorKind(t, err, storage.ErrorKindNotFound)
}
