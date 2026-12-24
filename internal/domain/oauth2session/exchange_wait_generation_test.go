package oauth2session

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The exchange wait (spec 029 FR-002) on the token release that token exchange uses, and for
// sessions that change while the exchange waits.

// beforeFirstLock runs change once, before the first refresh takes the session lock.
func beforeFirstLock(service *OAuth2SessionService, store *backgroundStore, change func(principal id.Principal, serviceID id.ServiceID)) {
	var once sync.Once
	service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
		once.Do(func() { change(principal, serviceID) })
		return store.withLocked(ctx, principal, serviceID, refresh)
	})
}

func replaceStoredSession(store *backgroundStore, principal id.Principal, serviceID id.ServiceID, change func(*storage.UserSession)) {
	record := store.record(principal, serviceID)
	record.mu.Lock()
	defer record.mu.Unlock()
	replaced := *record.session
	change(&replaced)
	record.session = &replaced
}

// FR-002: token exchange releases the token for the service it already resolved. That release
// waits for the refresh as GetValidAccessToken does.
func TestExchangeWait_ReleaseForResolvedServiceWaitsForTheRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "resolved-service-user")
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			time.Sleep(500 * time.Millisecond)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})
		provider, err := service.providerService.GetWithoutSecret(context.Background(), session.ServiceID)
		require.NoError(t, err)

		started := time.Now()
		_, token, err := service.GetValidAccessTokenForService(context.Background(), session.Principal, provider)
		require.NoError(t, err)
		assert.Equal(t, "renewed-access", token)
		assert.Equal(t, 500*time.Millisecond, time.Since(started))
		require.NoError(t, pool.Close(context.Background()))
	})
}

// A user who reconnects before the refresh takes the session lock has a new session generation.
// The refresh writes nothing, and the exchange returns the token it read, as it does without the wait.
func TestExchangeWait_SessionReplacedBeforeTheRefreshReturnsTheTokenItRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "reconnected-user")
		session.CallbackID = "callback-a"
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})
		beforeFirstLock(service, store, func(principal id.Principal, serviceID id.ServiceID) {
			replaceStoredSession(store, principal, serviceID, func(s *storage.UserSession) {
				s.CallbackID = "callback-b"
				s.EncryptedAccessToken = []byte("sealed:reconnected-access")
			})
		})

		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-reconnected-user", token)
		assert.Equal(t, "callback-a", current.CallbackID)
		require.NoError(t, pool.Close(context.Background()))
		assert.Zero(t, requests.Load(), "a refresh for the replaced session must not call the provider")
		stored := storedSessionFor(t, store, session)
		assert.Equal(t, "callback-b", stored.CallbackID)
		assert.Equal(t, []byte("sealed:reconnected-access"), stored.EncryptedAccessToken)
	})
}

// An exchange that reads the new session joins the refresh that the old session's exchange
// started. That refresh says nothing about the new session, so each exchange returns its own token.
func TestExchangeWait_RefreshOfAnotherGenerationReturnsTheTokenItRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "two-generations-user")
		session.CallbackID = "callback-a"
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})
		gate := make(chan struct{})
		beforeFirstLock(service, store, func(id.Principal, id.ServiceID) { <-gate })

		older := exchangeInBackground(service, context.Background(), session)
		synctest.Wait()
		replaceStoredSession(store, session.Principal, session.ServiceID, func(s *storage.UserSession) {
			s.CallbackID = "callback-b"
			s.EncryptedAccessToken = []byte("sealed:reconnected-access")
		})
		newer := exchangeInBackground(service, context.Background(), session)
		synctest.Wait()
		close(gate)

		olderResult, newerResult := <-older, <-newer
		require.NoError(t, olderResult.err)
		assert.Equal(t, "old-two-generations-user", olderResult.token)
		require.NoError(t, newerResult.err)
		assert.Equal(t, "reconnected-access", newerResult.token)
		assert.Equal(t, "callback-b", newerResult.session.CallbackID)
		require.NoError(t, pool.Close(context.Background()))
		assert.Zero(t, requests.Load(), "a refresh for the replaced session must not call the provider")
	})
}

// A Client-ID Invalidation that the refresh finds under its lock refuses the exchange: the waited
// refresh returns the invalidated session without an error.
func TestExchangeWait_ClientIDInvalidationFoundByTheRefreshRefusesTheExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "invalidated-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})
		beforeFirstLock(service, store, func(principal id.Principal, serviceID id.ServiceID) {
			replaceStoredSession(store, principal, serviceID, func(s *storage.UserSession) {
				now := time.Now()
				s.ClientIDInvalidatedAt = &now
			})
		})

		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.ErrorIs(t, err, ErrClientIDInvalidated)
		assert.Empty(t, token)
		require.NoError(t, pool.Close(context.Background()))
		assert.Zero(t, requests.Load())
	})
}

// The failure of a refresh that another session generation started does not fail an exchange that
// read the new session.
func TestExchangeWait_FailureOfAnotherGenerationDoesNotFailTheExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "older-rejected-user")
		session.CallbackID = "callback-a"
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
		})

		older := exchangeInBackground(service, context.Background(), session)
		synctest.Wait()
		replaceStoredSession(store, session.Principal, session.ServiceID, func(s *storage.UserSession) {
			s.CallbackID = "callback-b"
			s.EncryptedAccessToken = []byte("sealed:reconnected-access")
		})
		newer := exchangeInBackground(service, context.Background(), session)
		synctest.Wait()
		close(gate)

		olderResult, newerResult := <-older, <-newer
		require.ErrorIs(t, olderResult.err, ErrRefreshRejected)
		require.NoError(t, newerResult.err)
		assert.Equal(t, "reconnected-access", newerResult.token)
		require.NoError(t, pool.Close(context.Background()))
	})
}
