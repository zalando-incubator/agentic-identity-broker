//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type grantKindFixture struct {
	adapter      *Adapter
	repo         *UserGrantRepository
	human, agent *storage.UserGrant
	serviceID    id.ServiceID
}

func newGrantKindFixture(t *testing.T) *grantKindFixture {
	t.Helper()
	adapter, agents, repo, cleanup := setupUserGrantTestDB(t)
	t.Cleanup(cleanup)
	agent := createUserGrantTestAgent(t, agents, "kind-isolation")
	serviceID := id.NewServiceID()
	entry := newGrantedPermissionSetEntry(t, adapter, serviceID)
	f := &grantKindFixture{adapter: adapter, repo: repo, serviceID: serviceID}
	for i, kind := range []id.PrincipalKind{id.PrincipalKindHuman, id.PrincipalKindAgent} {
		grant := newUserGrant(id.Principal(agent.ID.String()), agent.ID, entry)
		grant.ID, grant.PrincipalKind, grant.Version = id.NewGrantID(), kind, int64(4+i)
		entries, err := json.Marshal(grant.GrantedPermissionSets)
		require.NoError(t, err)
		_, err = adapter.db.ExecContext(context.Background(), `
			INSERT INTO user_grants (id, principal_kind, principal, agent_id, version, granted_permission_sets, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
			grant.ID, kind, grant.Principal, grant.AgentID, grant.Version, entries, grant.CreatedAt)
		require.NoError(t, err)
		stored := readGrantKindRow(t, adapter, grant.ID)
		if kind == id.PrincipalKindHuman {
			f.human = stored
		} else {
			f.agent = stored
		}
	}
	return f
}

func readGrantKindRow(t *testing.T, adapter *Adapter, grantID id.GrantID) *storage.UserGrant {
	t.Helper()
	var grant storage.UserGrant
	var entries []byte
	err := adapter.db.QueryRowContext(context.Background(), `
		SELECT id, principal_kind, principal, agent_id, version, valid_until, granted_permission_sets, created_at, updated_at
		FROM user_grants WHERE id = $1`, grantID).Scan(&grant.ID, &grant.PrincipalKind, &grant.Principal,
		&grant.AgentID, &grant.Version, &grant.ValidUntil, &entries, &grant.CreatedAt, &grant.UpdatedAt)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(entries, &grant.GrantedPermissionSets))
	return &grant
}

func (f *grantKindFixture) removeHuman(t *testing.T) {
	t.Helper()
	_, err := f.adapter.db.ExecContext(context.Background(), `DELETE FROM user_grants WHERE id = $1`, f.human.ID)
	require.NoError(t, err)
}

func copyKindSession(session *storage.UserSession) *storage.UserSession {
	copied := *session
	return &copied
}

type sessionKindFixture struct {
	adapter      *Adapter
	repo         *PostgresUserSessionRepository
	human, agent *storage.UserSession
	owner        id.AgentID
	account      *model.ServiceAccount
}

func readSessionKindRow(t *testing.T, adapter *Adapter, sessionID id.SessionID) *storage.UserSession {
	t.Helper()
	var rec userSessionRecord
	require.NoError(t, adapter.db.GetContext(context.Background(), &rec, `SELECT `+userSessionColumns+` FROM user_sessions WHERE id = $1`, sessionID))
	session := recordToSession(&rec)
	// Read the kind independently so this fixture also detects missing adapter scanning.
	require.NoError(t, adapter.db.GetContext(context.Background(), &session.PrincipalKind, `SELECT principal_kind FROM user_sessions WHERE id = $1`, sessionID))
	return session
}

func newSessionKindFixture(t *testing.T) *sessionKindFixture {
	t.Helper()
	adapter, agents, _, cleanup := setupUserGrantTestDB(t)
	t.Cleanup(cleanup)
	owner := createUserGrantTestAgent(t, agents, "session-kind-isolation")
	serviceID := id.NewServiceID()
	insertTestService(t, adapter, serviceID)
	account := serviceAccountIntegrationFixture(serviceID, "session-kind-account")
	require.NoError(t, NewServiceAccountRepository(adapter).Create(context.Background(), account))
	f := &sessionKindFixture{adapter: adapter, repo: NewUserSessionRepository(adapter), owner: owner.ID, account: account}
	now := time.Now().UTC().Truncate(time.Microsecond)
	expiry := now.Add(-time.Minute)
	for _, kind := range []id.PrincipalKind{id.PrincipalKindHuman, id.PrincipalKindAgent} {
		// An agent row is a Service Account Session: it names its source and has no refresh token.
		refresh, accountID, version, requested := []byte(kind+"-refresh"), any(nil), any(nil), any(nil)
		if kind == id.PrincipalKindAgent {
			expiry = expiry.Add(500 * time.Millisecond)
			refresh, accountID, version, requested = nil, account.ID, account.Version, pq.Array([]string{"read"})
		}
		sessionID := id.NewSessionID()
		_, err := adapter.db.ExecContext(context.Background(), `INSERT INTO user_sessions
			(id, principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token,
			 token_type, access_token_expires_at, scope, encryption_context, initiated_at, created_at, updated_at,
			 service_account_id, service_account_version, requested_scopes)
			VALUES ($1, $2, $3, $4, $5, $6, 'Bearer', $7, ARRAY['read'], $8, $9, $9, $9, $10, $11, $12)`,
			sessionID, kind, owner.ID.String(), serviceID, []byte(kind+"-access"), refresh,
			expiry, storage.EncryptionContext{ServiceID: serviceID}, now, accountID, version, requested)
		require.NoError(t, err)
		if kind == id.PrincipalKindHuman {
			f.human = readSessionKindRow(t, adapter, sessionID)
		} else {
			f.agent = readSessionKindRow(t, adapter, sessionID)
		}
	}
	return f
}

func (f *sessionKindFixture) removeHuman(t *testing.T) {
	t.Helper()
	_, err := f.adapter.db.ExecContext(context.Background(), `DELETE FROM user_sessions WHERE id = $1`, f.human.ID)
	require.NoError(t, err)
}

func TestSessionPrincipalKindMethodInventory(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *sessionKindFixture){
		"UserSessionRepository.Create": func(t *testing.T, f *sessionKindFixture) {
			f.removeHuman(t)
			session := copyKindSession(f.human)
			session.ID = id.NewSessionID()
			require.NoError(t, f.repo.Create(ctx, session))
			assert.Equal(t, session, readSessionKindRow(t, f.adapter, session.ID))
			session.EncryptedAccessToken = []byte("reconnected-human")
			require.NoError(t, f.repo.Create(ctx, session))
			stored := readSessionKindRow(t, f.adapter, session.ID)
			assert.Equal(t, session.EncryptedAccessToken, stored.EncryptedAccessToken)
			assert.Equal(t, id.PrincipalKindHuman, stored.PrincipalKind)
		},
		"UserSessionRepository.CreateIfAbsent": func(t *testing.T, f *sessionKindFixture) {
			candidate := copyKindSession(f.human)
			candidate.ID = id.NewSessionID()
			candidate.EncryptedAccessToken = []byte("competing-human")
			winner, err := f.repo.CreateIfAbsent(ctx, candidate)
			require.NoError(t, err)
			assert.Equal(t, f.human, winner)
			f.removeHuman(t)
			winner, err = f.repo.CreateIfAbsent(ctx, candidate)
			require.NoError(t, err)
			assert.Equal(t, candidate, winner)
			assert.Equal(t, candidate, readSessionKindRow(t, f.adapter, candidate.ID))
		},
		"UserSessionRepository.Get": func(t *testing.T, f *sessionKindFixture) {
			session, err := f.repo.Get(ctx, f.human.ID)
			require.NoError(t, err)
			assert.Equal(t, f.human, session)
			session, err = f.repo.Get(ctx, f.agent.ID)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
			assert.Nil(t, session)
		},
		"UserSessionRepository.FindByPrincipalAndService": func(t *testing.T, f *sessionKindFixture) {
			session, err := f.repo.FindByPrincipalAndService(ctx, f.human.Principal, f.human.ServiceID)
			require.NoError(t, err)
			assert.Equal(t, f.human, session)
			f.removeHuman(t)
			session, err = f.repo.FindByPrincipalAndService(ctx, f.human.Principal, f.human.ServiceID)
			require.NoError(t, err)
			assert.Nil(t, session)
		},
		"UserSessionRepository.Delete": func(t *testing.T, f *sessionKindFixture) {
			require.NoError(t, f.repo.Delete(ctx, f.agent.ID))
			assert.Equal(t, f.human, readSessionKindRow(t, f.adapter, f.human.ID))
			require.NoError(t, f.repo.Delete(ctx, f.human.ID))
			require.NoError(t, f.repo.Delete(ctx, f.human.ID))
			session, err := f.repo.FindByPrincipalAndService(ctx, f.human.Principal, f.human.ServiceID)
			require.NoError(t, err)
			assert.Nil(t, session)
		},
		"UserSessionRepository.DeleteByPrincipalAndService": func(t *testing.T, f *sessionKindFixture) {
			require.NoError(t, f.repo.DeleteByPrincipalAndService(ctx, f.human.Principal, f.human.ServiceID))
			require.NoError(t, f.repo.DeleteByPrincipalAndService(ctx, f.human.Principal, f.human.ServiceID))
			session, err := f.repo.FindByPrincipalAndService(ctx, f.human.Principal, f.human.ServiceID)
			require.NoError(t, err)
			assert.Nil(t, session)
		},
		"UserSessionQueryRepository.ListByPrincipal": func(t *testing.T, f *sessionKindFixture) {
			sessions, err := f.repo.ListByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Equal(t, []*storage.UserSession{f.human}, sessions)
			f.removeHuman(t)
			sessions, err = f.repo.ListByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Empty(t, sessions)
		},
		"UserSessionQueryRepository.ListActiveByPrincipal": func(t *testing.T, f *sessionKindFixture) {
			sessions, err := f.repo.ListActiveByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Equal(t, []*storage.UserSession{f.human}, sessions)
			f.removeHuman(t)
			sessions, err = f.repo.ListActiveByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Empty(t, sessions)
		},
		"UserSessionQueryRepository.ListSummariesByPrincipal": func(t *testing.T, f *sessionKindFixture) {
			summaries, err := f.repo.ListSummariesByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			require.Len(t, summaries, 1)
			assert.Equal(t, f.human.ID, summaries[0].ID)
			assert.True(t, summaries[0].HasRefreshToken)
			assert.False(t, summaries[0].RequiresReauthentication)
			f.removeHuman(t)
			summaries, err = f.repo.ListSummariesByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Empty(t, summaries)
		},
		"UserSessionQueryRepository.ListActiveServiceIDsByPrincipal": func(t *testing.T, f *sessionKindFixture) {
			ids, err := f.repo.ListActiveServiceIDsByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Equal(t, []id.ServiceID{f.human.ServiceID}, ids)
			f.removeHuman(t)
			ids, err = f.repo.ListActiveServiceIDsByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Empty(t, ids)
		},
		"UserSessionRefreshRepository.WithLockedSession": func(t *testing.T, f *sessionKindFixture) {
			called := false
			session, err := f.repo.WithLockedSession(ctx, f.human.Principal, f.human.ServiceID, func(_ context.Context, current *storage.UserSession) (bool, error) {
				called = true
				require.NotNil(t, current.LockedService, "the locked read carries the service state it compared")
				locked := *current
				locked.LockedService = nil
				assert.Equal(t, f.human, &locked)
				current.EncryptedAccessToken = []byte("refreshed-human")
				return true, nil
			})
			require.NoError(t, err)
			assert.True(t, called)
			stored := readSessionKindRow(t, f.adapter, f.human.ID)
			assert.False(t, stored.UpdatedAt.Before(session.UpdatedAt))
			session.UpdatedAt = stored.UpdatedAt
			session.LockedService = nil
			assert.Equal(t, session, stored)
			before := readSessionKindRow(t, f.adapter, f.human.ID)
			failure := errors.New("provider refresh failed")
			for _, updated := range []bool{false, true} {
				result, err := f.repo.WithLockedSession(ctx, f.human.Principal, f.human.ServiceID, func(_ context.Context, current *storage.UserSession) (bool, error) {
					locked := *current
					locked.LockedService = nil
					assert.Equal(t, before, &locked)
					current.EncryptedAccessToken = []byte("must-rollback")
					if updated {
						return true, failure
					}
					return false, nil
				})
				if updated {
					require.ErrorIs(t, err, failure)
					assert.Nil(t, result)
				} else {
					require.NoError(t, err)
				}
				assert.Equal(t, before, readSessionKindRow(t, f.adapter, f.human.ID))
			}
			for name, mutate := range map[string]func(*storage.UserSession){
				"kind":      func(s *storage.UserSession) { s.PrincipalKind = id.PrincipalKindAgent },
				"agent ID":  func(s *storage.UserSession) { s.ID = f.agent.ID },
				"principal": func(s *storage.UserSession) { s.Principal = id.NewPrincipal("another-human") },
				"service":   func(s *storage.UserSession) { s.ServiceID = id.NewServiceID() },
			} {
				for _, updated := range []bool{false, true} {
					result, err := f.repo.WithLockedSession(ctx, f.human.Principal, f.human.ServiceID, func(_ context.Context, current *storage.UserSession) (bool, error) {
						mutate(current)
						return updated, nil
					})
					var storageErr *storage.StorageError
					require.ErrorAs(t, err, &storageErr, name)
					assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind, name)
					assert.Nil(t, result)
					assert.Equal(t, before, readSessionKindRow(t, f.adapter, f.human.ID))
					assert.Equal(t, f.agent, readSessionKindRow(t, f.adapter, f.agent.ID))
				}
			}
			f.removeHuman(t)
			session, err = f.repo.WithLockedSession(ctx, f.human.Principal, f.human.ServiceID, func(context.Context, *storage.UserSession) (bool, error) {
				t.Error("agent-only row must never reach human refresh callback")
				return true, nil
			})
			require.NoError(t, err)
			assert.Nil(t, session)
		},
		"UserSessionExpiryRepository.ListExpiringSessions": func(t *testing.T, f *sessionKindFixture) {
			// The agent expires between the human pages, exercising the cursor predicate.
			second := copyKindSession(f.human)
			second.ID = id.NewSessionID()
			second.ServiceID = id.NewServiceID()
			second.EncryptionContext = storage.EncryptionContext{ServiceID: second.ServiceID}
			insertTestService(t, f.adapter, second.ServiceID)
			expiry := f.human.AccessTokenExpiresAt.Add(time.Second)
			second.AccessTokenExpiresAt = &expiry
			require.NoError(t, f.repo.Create(ctx, second))
			cursor := storage.SessionExpiryCursor{}
			for _, expected := range []*storage.UserSession{f.human, second} {
				page, err := f.repo.ListExpiringSessions(ctx, expiryOnly(time.Now()), cursor, 1)
				require.NoError(t, err)
				require.Len(t, page, 1)
				assert.Equal(t, expected, page[0])
				cursor = expiryCursor(page[0])
			}
			page, err := f.repo.ListExpiringSessions(ctx, expiryOnly(time.Now()), cursor, 1)
			require.NoError(t, err)
			assert.Empty(t, page)
			f.removeHuman(t)
			require.NoError(t, f.repo.Delete(ctx, second.ID))
			page, err = f.repo.ListExpiringSessions(ctx, expiryOnly(time.Now()), storage.SessionExpiryCursor{}, 10)
			require.NoError(t, err)
			assert.Empty(t, page)
		},
		"UserSessionHealthRepository.CountSessionsByExpiry": func(t *testing.T, f *sessionKindFixture) {
			groups, err := f.repo.CountSessionsByExpiry(ctx, time.Now().Add(time.Hour), time.Now())
			require.NoError(t, err)
			assert.Equal(t, []storage.SessionExpiryGroup{{ServiceID: f.human.ServiceID, AccessExpiry: storage.AccessExpiryExpired, RefreshUsable: true, Count: 1}}, groups)
			f.removeHuman(t)
			groups, err = f.repo.CountSessionsByExpiry(ctx, time.Now().Add(time.Hour), time.Now())
			require.NoError(t, err)
			assert.Empty(t, groups)
		},
	}
	interfaces := []reflect.Type{
		reflect.TypeFor[ports.UserSessionRepository](),
		reflect.TypeFor[ports.UserSessionQueryRepository](),
		reflect.TypeFor[ports.UserSessionRefreshRepository](),
		reflect.TypeFor[ports.UserSessionExpiryRepository](),
		reflect.TypeFor[ports.UserSessionHealthRepository](),
	}
	var inventory, registered, executed []string
	for _, port := range interfaces {
		require.LessOrEqual(t, port.NumMethod(), 7)
		for i := 0; i < port.NumMethod(); i++ {
			inventory = append(inventory, port.Name()+"."+port.Method(i).Name)
		}
	}
	for key := range cases {
		registered = append(registered, key)
	}
	slices.Sort(registered)
	require.ElementsMatch(t, inventory, registered, "missing or stale same-text behavioral case")
	for _, key := range registered {
		if t.Run(key, func(t *testing.T) {
			f := newSessionKindFixture(t)
			cases[key](t, f)
			assert.Equal(t, f.agent, readSessionKindRow(t, f.adapter, f.agent.ID), "human operation changed agent row")
		}) {
			executed = append(executed, key)
		}
	}
	assert.ElementsMatch(t, inventory, executed, "every interface method must execute its isolation assertions")
}

// TestServiceAccountSessionPrincipalKindMethodInventory runs every method of the agent-kind
// session ports against a same-text human row and requires that row to stay unchanged.
func TestServiceAccountSessionPrincipalKindMethodInventory(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *sessionKindFixture, *ServiceAccountSessionRepository){
		"ServiceAccountSessionRepository.FindByAgentAndService": func(t *testing.T, f *sessionKindFixture, repo *ServiceAccountSessionRepository) {
			session, err := repo.FindByAgentAndService(ctx, f.owner, f.human.ServiceID)
			require.NoError(t, err)
			assert.Equal(t, f.agent.ID, session.ID)
			assert.Equal(t, id.PrincipalKindAgent, session.PrincipalKind)
			_, err = f.adapter.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE id = $1`, f.agent.ID)
			require.NoError(t, err)
			_, err = repo.FindByAgentAndService(ctx, f.owner, f.human.ServiceID)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr, "the same-text human row is never returned")
			assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
		},
		"ServiceAccountSessionRepository.WithLockedServiceAccountSession": func(t *testing.T, f *sessionKindFixture, repo *ServiceAccountSessionRepository) {
			replacement := newServiceAccountSession(f.owner, f.account, "replaced-agent", []string{"read"})
			stored, err := repo.WithLockedServiceAccountSession(ctx, f.owner, f.human.ServiceID,
				func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
					require.NotNil(t, current)
					assert.Equal(t, f.agent.ID, current.ID, "the callback sees the agent row, never the human row")
					return replacement, nil
				})
			require.NoError(t, err)
			assert.Equal(t, f.agent.ID, stored.ID)
			_, err = f.adapter.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE id = $1`, f.agent.ID)
			require.NoError(t, err)
			kept, err := repo.WithLockedServiceAccountSession(ctx, f.owner, f.human.ServiceID,
				func(_ context.Context, current *storage.UserSession) (*storage.UserSession, error) {
					assert.Nil(t, current, "the same-text human row never reaches the callback")
					return nil, nil
				})
			require.NoError(t, err)
			assert.Nil(t, kept)
		},
		"ServiceAccountSessionSweepRepository.ListServiceAccountSessions": func(t *testing.T, f *sessionKindFixture, repo *ServiceAccountSessionRepository) {
			sessions, err := repo.ListServiceAccountSessions(ctx, id.SessionID{}, 10)
			require.NoError(t, err)
			require.Len(t, sessions, 1)
			assert.Equal(t, f.agent.ID, sessions[0].ID)
		},
		"ServiceAccountSessionSweepRepository.DeleteUnchanged": func(t *testing.T, f *sessionKindFixture, repo *ServiceAccountSessionRepository) {
			removed, err := repo.DeleteUnchanged(ctx, f.human.ID, f.human.UpdatedAt)
			require.NoError(t, err)
			assert.False(t, removed, "a human row is never removed")
			removed, err = repo.DeleteUnchanged(ctx, f.agent.ID, f.agent.UpdatedAt)
			require.NoError(t, err)
			assert.True(t, removed)
		},
	}
	interfaces := []reflect.Type{
		reflect.TypeFor[ports.ServiceAccountSessionRepository](),
		reflect.TypeFor[ports.ServiceAccountSessionSweepRepository](),
	}
	var inventory, registered, executed []string
	for _, port := range interfaces {
		for i := 0; i < port.NumMethod(); i++ {
			inventory = append(inventory, port.Name()+"."+port.Method(i).Name)
		}
	}
	for key := range cases {
		registered = append(registered, key)
	}
	slices.Sort(registered)
	require.ElementsMatch(t, inventory, registered, "missing or stale same-text behavioral case")
	for _, key := range registered {
		if t.Run(key, func(t *testing.T) {
			f := newSessionKindFixture(t)
			cases[key](t, f, NewServiceAccountSessionRepository(f.adapter))
			assert.Equal(t, f.human, readSessionKindRow(t, f.adapter, f.human.ID), "agent operation changed the same-text human row")
		}) {
			executed = append(executed, key)
		}
	}
	assert.ElementsMatch(t, inventory, executed, "every interface method must execute its isolation assertions")
}

func TestSessionPrincipalKindAllKindReferences(t *testing.T) {
	f := newSessionKindFixture(t)
	var counter ports.ServiceSessionReferenceCounter = f.repo
	ctx := context.Background()
	for _, want := range []int{2, 1, 0} {
		count, err := counter.CountByService(ctx, f.human.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, want, count)
		if want == 2 {
			f.removeHuman(t)
		} else if want == 1 {
			providers := NewPostgresThirdpartyOAuth2ProviderRepository(f.adapter)
			provider, err := providers.Get(ctx, f.human.ServiceID)
			require.NoError(t, err)
			resourceURL := "https://protected.example.test"
			issuerChange := *provider
			issuerChange.Discovery.ResourceURL = &resourceURL
			issuerChange.Discovery.EnableDiscovery = true
			now := time.Now().UTC()
			issuerChange.DiscoveryStatus.LastAttemptAt, issuerChange.DiscoveryStatus.LastSuccessAt = &now, &now
			issuerChange.IssuerURI = "https://changed-issuer.example.test"
			require.ErrorIs(t, providers.Update(ctx, &issuerChange, nil), storage.ErrIssuerChangeHasSessions,
				"agent-only sessions protect issuer changes")
			resourceChange := *provider
			resourceChange.Discovery.ResourceURL = &resourceURL
			resourceChange.Discovery.EnableDiscovery = true
			resourceChange.DiscoveryStatus.LastAttemptAt, resourceChange.DiscoveryStatus.LastSuccessAt = &now, &now
			resourceChange.AuthorizationParams = map[string]string{"resource": resourceURL}
			require.ErrorIs(t, providers.Update(ctx, &resourceChange, nil), storage.ErrResourceChangeHasSessions,
				"agent-only sessions protect resource/audience changes")
			stored, err := providers.Get(ctx, f.human.ServiceID)
			require.NoError(t, err)
			assert.Equal(t, provider, stored)
			err = providers.Delete(ctx, f.human.ServiceID)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind, "agent-only session protects service")
			_, err = f.adapter.db.ExecContext(ctx, `DELETE FROM user_sessions WHERE id = $1`, f.agent.ID)
			require.NoError(t, err)
		}
	}
	// The agent row's source account is held by the service; accounts protect a service on their own.
	_, err := f.adapter.db.ExecContext(ctx, `DELETE FROM service_accounts WHERE id = $1`, f.account.ID)
	require.NoError(t, err)
	require.NoError(t, NewPostgresThirdpartyOAuth2ProviderRepository(f.adapter).Delete(ctx, f.human.ServiceID), "last session removal releases service protection")
}

func TestGrantPrincipalKindMethodInventory(t *testing.T) {
	ctx := context.Background()
	cases := map[string]func(*testing.T, *grantKindFixture){
		"UserGrantRepository.Create": func(t *testing.T, f *grantKindFixture) {
			f.removeHuman(t)
			grant := newUserGrant(f.human.Principal, f.human.AgentID, f.human.GrantedPermissionSets...)
			grant.Version = 99
			require.NoError(t, f.repo.Create(ctx, grant))
			require.NotEqual(t, f.agent.ID, grant.ID)
			require.EqualValues(t, 1, grant.Version)
			assert.Equal(t, grant, readGrantKindRow(t, f.adapter, grant.ID))
			originalID := grant.ID
			grant.ID = id.NewGrantID()
			grant.UpdatedAt = grant.UpdatedAt.Add(time.Minute)
			require.NoError(t, f.repo.Create(ctx, grant))
			assert.Equal(t, originalID, grant.ID)
			assert.EqualValues(t, 2, grant.Version)
			assert.Equal(t, grant, readGrantKindRow(t, f.adapter, grant.ID))
		},
		"UserGrantRepository.Get": func(t *testing.T, f *grantKindFixture) {
			grant, err := f.repo.Get(ctx, f.human.ID)
			require.NoError(t, err)
			assert.Equal(t, f.human, grant)
			grant, err = f.repo.Get(ctx, f.agent.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, grant)
		},
		"UserGrantRepository.Update": func(t *testing.T, f *grantKindFixture) {
			grant := f.human.Copy()
			grant.UpdatedAt = grant.UpdatedAt.Add(time.Minute)
			grant.Version = 99
			require.NoError(t, f.repo.Update(ctx, grant))
			assert.Equal(t, f.human.Version+1, grant.Version)
			assert.Equal(t, grant, readGrantKindRow(t, f.adapter, grant.ID))
			grant.ID = f.agent.ID
			before := grant.Copy()
			require.ErrorIs(t, f.repo.Update(ctx, grant), ports.ErrNotFound)
			assert.Equal(t, before, grant)
		},
		"UserGrantRepository.Delete": func(t *testing.T, f *grantKindFixture) {
			require.NoError(t, f.repo.Delete(ctx, f.agent.ID))
			assert.Equal(t, f.human, readGrantKindRow(t, f.adapter, f.human.ID))
			require.NoError(t, f.repo.Delete(ctx, f.human.ID))
			require.NoError(t, f.repo.Delete(ctx, f.human.ID))
			_, err := f.repo.Get(ctx, f.human.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
		},
		"UserGrantRepository.DeleteByAgent": func(t *testing.T, f *grantKindFixture) {
			require.NoError(t, f.repo.DeleteByAgent(ctx, f.human.AgentID))
			require.NoError(t, f.repo.DeleteByAgent(ctx, f.human.AgentID))
			_, err := f.repo.Get(ctx, f.human.ID)
			require.ErrorIs(t, err, ports.ErrNotFound)
		},
		"UserGrantRepository.DeleteByPrincipalAndAgentID": func(t *testing.T, f *grantKindFixture) {
			grant, err := f.repo.DeleteByPrincipalAndAgentID(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Equal(t, f.human, grant)
			grant, err = f.repo.DeleteByPrincipalAndAgentID(ctx, f.human.Principal, f.human.AgentID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, grant)
		},
		"UserGrantQueryRepository.ListByPrincipalAndAgent": func(t *testing.T, f *grantKindFixture) {
			grants, err := f.repo.ListByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Equal(t, []*storage.UserGrant{f.human}, grants)
			f.removeHuman(t)
			grants, err = f.repo.ListByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Empty(t, grants)
		},
		"UserGrantQueryRepository.FindByPrincipalAndAgent": func(t *testing.T, f *grantKindFixture) {
			grant, err := f.repo.FindByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.NoError(t, err)
			assert.Equal(t, f.human, grant)
			f.removeHuman(t)
			grant, err = f.repo.FindByPrincipalAndAgent(ctx, f.human.Principal, f.human.AgentID)
			require.ErrorIs(t, err, ports.ErrNotFound)
			assert.Nil(t, grant)
		},
		"UserGrantQueryRepository.ListByPrincipal": func(t *testing.T, f *grantKindFixture) {
			grants, err := f.repo.ListByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Equal(t, []storage.UserGrant{*f.human}, grants)
			f.removeHuman(t)
			grants, err = f.repo.ListByPrincipal(ctx, f.human.Principal)
			require.NoError(t, err)
			assert.Empty(t, grants)
		},
		"UserGrantQueryRepository.CountAgentsByPrincipalAndServiceID": func(t *testing.T, f *grantKindFixture) {
			count, err := f.repo.CountAgentsByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Equal(t, 1, count)
			f.removeHuman(t)
			count, err = f.repo.CountAgentsByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Zero(t, count)
		},
		"UserGrantQueryRepository.ListByPrincipalAndServiceID": func(t *testing.T, f *grantKindFixture) {
			agents, err := f.repo.ListByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Equal(t, []id.AgentID{f.human.AgentID}, agents)
			f.removeHuman(t)
			agents, err = f.repo.ListByPrincipalAndServiceID(ctx, f.human.Principal, f.serviceID)
			require.NoError(t, err)
			assert.Empty(t, agents)
		},
	}
	interfaces := []reflect.Type{
		reflect.TypeFor[ports.UserGrantRepository](),
		reflect.TypeFor[ports.UserGrantQueryRepository](),
	}
	var inventory, registered, executed []string
	for _, port := range interfaces {
		require.LessOrEqual(t, port.NumMethod(), 7)
		for i := 0; i < port.NumMethod(); i++ {
			inventory = append(inventory, port.Name()+"."+port.Method(i).Name)
		}
	}
	for key := range cases {
		registered = append(registered, key)
	}
	slices.Sort(registered)
	require.ElementsMatch(t, inventory, registered, "missing or stale same-text behavioral case")
	for _, key := range registered {
		if t.Run(key, func(t *testing.T) {
			f := newGrantKindFixture(t)
			cases[key](t, f)
			assert.Equal(t, f.agent, readGrantKindRow(t, f.adapter, f.agent.ID), "human operation changed agent row")
		}) {
			executed = append(executed, key)
		}
	}
	assert.ElementsMatch(t, inventory, executed, "every interface method must execute its isolation assertions")
}

func TestUserGrantRepositoryRejectsWrongKind(t *testing.T) {
	f := newGrantKindFixture(t)
	for _, kind := range []id.PrincipalKind{"", "unknown", id.PrincipalKindAgent} {
		for name, write := range map[string]func(context.Context, *storage.UserGrant) error{
			"Create": f.repo.Create, "Update": f.repo.Update,
		} {
			t.Run(name+"/"+string(kind), func(t *testing.T) {
				grant := f.human.Copy()
				grant.PrincipalKind = kind
				before := grant.Copy()
				var storageErr *storage.StorageError
				require.ErrorAs(t, write(context.Background(), grant), &storageErr)
				assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
				assert.Equal(t, before, grant, "must reject, not normalize, wrong kind")
				assert.Equal(t, f.human, readGrantKindRow(t, f.adapter, f.human.ID))
				assert.Equal(t, f.agent, readGrantKindRow(t, f.adapter, f.agent.ID))
			})
		}
	}
}

func TestGrantPrincipalKindAllKindReferences(t *testing.T) {
	for _, port := range []reflect.Type{
		reflect.TypeFor[ports.ServiceSessionReferenceCounter](),
		reflect.TypeFor[ports.PermissionSetGrantReferenceCounter](),
		reflect.TypeFor[ports.CapabilityGrantReferenceCounter](),
	} {
		require.Equal(t, 1, port.NumMethod(), port.Name())
	}
	f := newGrantKindFixture(t)
	ctx := context.Background()
	var sets ports.PermissionSetGrantReferenceCounter = f.repo
	var capabilities ports.CapabilityGrantReferenceCounter = f.repo
	entry := f.agent.GrantedPermissionSets[0]
	for _, want := range []int{2, 1, 0} {
		count, err := sets.CountGrantsReferencingPermissionSet(ctx, entry.PermissionSetID)
		require.NoError(t, err)
		assert.Equal(t, want, count)
		count, err = capabilities.CountActiveGrantsReferencingCapability(ctx, entry.GrantedCapabilityIDs[0])
		require.NoError(t, err)
		assert.Equal(t, want, count)
		if want == 2 {
			f.removeHuman(t)
		} else if want == 1 {
			future := time.Now().Add(time.Hour)
			for _, expiry := range []*time.Time{nil, &future} {
				_, err := f.adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE id = $2`, expiry, f.agent.ID)
				require.NoError(t, err)
				count, err := sets.CountGrantsReferencingPermissionSet(ctx, entry.PermissionSetID)
				require.NoError(t, err)
				assert.Equal(t, 1, count)
				count, err = capabilities.CountActiveGrantsReferencingCapability(ctx, entry.GrantedCapabilityIDs[0])
				require.NoError(t, err)
				assert.Equal(t, 1, count)
				capabilityRepo := NewCapabilityRepository(f.adapter)
				definitions, err := capabilityRepo.GetByIDs(ctx, entry.GrantedCapabilityIDs)
				require.NoError(t, err)
				require.Len(t, definitions, 1)
				group, err := capabilityRepo.Get(ctx, definitions[0].GroupID)
				require.NoError(t, err)
				update := group.Copy()
				update.Capabilities = nil
				requireStorageKind(t, storage.ErrorKindConflict, capabilityRepo.Update(ctx, update))
				deleted, err := capabilityRepo.Delete(ctx, group.ID)
				requireStorageKind(t, storage.ErrorKindConflict, err)
				assert.False(t, deleted, "agent-only active grant protects capability deletion")
				stored, err := capabilityRepo.Get(ctx, group.ID)
				require.NoError(t, err)
				assert.Equal(t, group, stored, "refused mutations are atomic")
				_, err = NewPermissionSetRepository(f.adapter).Delete(ctx, entry.PermissionSetID)
				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind, "agent-only grant protects permission set")
				err = NewPostgresThirdpartyOAuth2ProviderRepository(f.adapter).Delete(ctx, f.serviceID)
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind, "agent-only grant protects provider deletion")
				var referenced bool
				require.NoError(t, f.adapter.db.QueryRowContext(ctx, activeProviderGrantReferenceQuery, f.serviceID).Scan(&referenced))
				assert.True(t, referenced, "agent-only grant protects provider identity")
			}
			_, err = f.adapter.db.ExecContext(ctx, `UPDATE user_grants SET valid_until = $1 WHERE id = $2`, time.Now().Add(-time.Hour), f.agent.ID)
			require.NoError(t, err)
		}
	}
	var referenced bool
	require.NoError(t, f.adapter.db.QueryRowContext(ctx, activeProviderGrantReferenceQuery, f.serviceID).Scan(&referenced))
	assert.False(t, referenced, "expired agent grant does not protect provider identity")
	deleted, err := NewPermissionSetRepository(f.adapter).Delete(ctx, entry.PermissionSetID)
	require.NoError(t, err)
	assert.True(t, deleted, "expired agent grant does not prevent permission-set deletion")
	capabilityRepo := NewCapabilityRepository(f.adapter)
	definitions, err := capabilityRepo.GetByIDs(ctx, entry.GrantedCapabilityIDs)
	require.NoError(t, err)
	require.Len(t, definitions, 1)
	group, err := capabilityRepo.Get(ctx, definitions[0].GroupID)
	require.NoError(t, err)
	update := group.Copy()
	update.Capabilities = nil
	require.NoError(t, capabilityRepo.Update(ctx, update), "expired agent grant does not prevent capability removal")
	deleted, err = capabilityRepo.Delete(ctx, group.ID)
	require.NoError(t, err)
	assert.True(t, deleted)
	require.NoError(t, NewPostgresThirdpartyOAuth2ProviderRepository(f.adapter).Delete(ctx, f.serviceID))
}
