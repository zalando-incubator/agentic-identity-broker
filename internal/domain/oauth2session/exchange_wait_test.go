package oauth2session

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Spec 029 FR-002, FR-003 and FR-016 (amendment 2026-12-09): an exchange that finds a refreshable
// access token inside the lookahead waits for the refresh, for at most RefreshExchangeWait.

const renewedTokenResponse = `{"access_token":"renewed-access","refresh_token":"renewed-refresh","expires_in":3600}`

func newExchangeWaitFixture(t *testing.T, wait time.Duration, workers int, sessions ...*storage.UserSession) (*OAuth2SessionService, *backgroundStore, *backgroundLog, *backgroundRefresher) {
	t.Helper()
	service, store, logs := newBackgroundFixture(t, sessions...)
	service.config.RefreshExchangeWait = wait
	pool := newBackgroundRefresher(service, workers)
	service.background = pool
	return service, store, logs, pool
}

func storedSessionFor(t *testing.T, store *backgroundStore, session *storage.UserSession) *storage.UserSession {
	t.Helper()
	stored, err := store.find(context.Background(), session.Principal, session.ServiceID)
	require.NoError(t, err)
	require.NotNil(t, stored)
	return stored
}

type exchangeWaitResult struct {
	session *storage.UserSession
	token   string
	err     error
}

func exchangeInBackground(service *OAuth2SessionService, ctx context.Context, session *storage.UserSession) <-chan exchangeWaitResult {
	done := make(chan exchangeWaitResult, 1)
	go func() {
		current, token, err := service.GetValidAccessToken(ctx, session.Principal, session.ServiceID)
		done <- exchangeWaitResult{current, token, err}
	}()
	return done
}

// finishedRefresh is an admitted refresh whose result is ready.
func finishedRefresh(flight refreshFlightResult) *pendingRefresh {
	pending := &pendingRefresh{done: make(chan struct{}), flight: flight}
	close(pending.done)
	return pending
}

// US1-S2: the exchange waits for the refresh and returns the renewed token.
func TestExchangeWait_ReturnsRenewedTokenWhenRefreshCommitsInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "in-time-user")
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			time.Sleep(500 * time.Millisecond)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		started := time.Now()
		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "renewed-access", token)
		assert.Equal(t, []byte("sealed:renewed-access"), current.EncryptedAccessToken)
		assert.Equal(t, 500*time.Millisecond, time.Since(started))
		require.NoError(t, pool.Close(context.Background()))
		assert.EqualValues(t, 1, requests.Load())
		assertBackgroundMetrics(t, reader, map[string]int64{
			"oauth2session.proactive_refresh.triggered":    1,
			"oauth2session.proactive_refresh.wait_expired": 0,
		})
	})
}

// US1-S3: a second exchange for the same session waits for the same refresh.
func TestExchangeWait_ConcurrentExchangesShareOneRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "shared-user")
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		gate := make(chan struct{})
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		first := exchangeInBackground(service, context.Background(), session)
		second := exchangeInBackground(service, context.Background(), session)
		synctest.Wait()
		assert.EqualValues(t, 1, requests.Load())
		close(gate)
		for _, done := range []<-chan exchangeWaitResult{first, second} {
			result := <-done
			require.NoError(t, result.err)
			assert.Equal(t, "renewed-access", result.token)
		}
		require.NoError(t, pool.Close(context.Background()))
		assert.EqualValues(t, 1, requests.Load())
	})
}

// US1-S4: the exchange returns the current token when the wait runs out, and the refresh still commits.
func TestExchangeWait_ReturnsCurrentTokenWhenWaitRunsOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "slow-provider-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		started := time.Now()
		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-"+session.Principal.String(), token)
		assert.Equal(t, session.EncryptedAccessToken, current.EncryptedAccessToken)
		assert.Equal(t, 3*time.Second, time.Since(started))
		close(gate)
		require.NoError(t, pool.Close(context.Background()))
		assert.Equal(t, []byte("sealed:renewed-access"), storedSessionFor(t, store, session).EncryptedAccessToken)
		assertBackgroundMetrics(t, reader, map[string]int64{
			"oauth2session.proactive_refresh.triggered":    1,
			"oauth2session.proactive_refresh.wait_expired": 1,
		})
	})
}

// FR-002: the default wait outlasts the back-off between the attempts of one refresh, so the exchange
// returns the renewed token when only the last attempt succeeds.
func TestExchangeWait_DefaultWaitCoversEveryRefreshAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		defaults := DefaultConfig()
		session := backgroundSession(id.NewServiceID(), "last-attempt-user")
		service, _, _, pool := newExchangeWaitFixture(t, defaults.RefreshExchangeWait, 1, session)
		service.config.MaxRetries, service.config.RetryBaseDelay = defaults.MaxRetries, defaults.RetryBaseDelay
		var requests atomic.Int64
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			time.Sleep(100 * time.Millisecond)
			if requests.Add(1) < int64(defaults.MaxRetries) {
				return operationTokenResponse(http.StatusServiceUnavailable, `{"error":"temporarily_unavailable"}`), nil
			}
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "renewed-access", token)
		require.NoError(t, pool.Close(context.Background()))
		assert.EqualValues(t, defaults.MaxRetries, requests.Load())
	})
}

// wait_expired names the service by its canonical ID when it has one, otherwise by its UUID (spec 053 FR-030).
func TestExchangeWait_WaitExpiredNamesTheService(t *testing.T) {
	serviceID, canonicalID := id.NewServiceID(), "calendar"
	for _, tc := range []struct {
		name        string
		canonicalID *string
		want        string
	}{
		{"canonical ID", &canonicalID, "calendar"},
		{"no canonical ID", nil, serviceID.String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := backgroundMetrics(t)
			_, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, backgroundSession(serviceID, "metric-user"))
			pool.countWaitExpired(context.Background(), &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, CanonicalID: tc.canonicalID})
			points := backgroundCounterPoints(t, reader)["oauth2session.proactive_refresh.wait_expired"]
			require.Len(t, points, 1)
			service, _ := points[0].Attributes.Value("service_id")
			assert.Equal(t, tc.want, service.AsString())
		})
	}
}

// FR-002: a refresh result that is ready when the wait runs out wins over the current token. A select
// picks either ready case at random, so one attempt could pass by chance.
func TestExchangeWait_ReadyResultWinsWhenTheWaitRunsOut(t *testing.T) {
	session := backgroundSession(id.NewServiceID(), "ready-user")
	service, _, _, pool := newExchangeWaitFixture(t, time.Nanosecond, 1, session)
	provider, err := service.providerService.GetWithoutSecret(context.Background(), session.ServiceID)
	require.NoError(t, err)
	renewed := *session
	renewed.EncryptedAccessToken = []byte("sealed:renewed-access")
	pending := finishedRefresh(refreshFlightResult{initiator: generationOf(session), session: &renewed, refreshed: true})
	for range 100 {
		_, token, err := service.awaitExchangeRefresh(context.Background(), session.Principal, provider, session, "old", pending, true)
		require.NoError(t, err)
		require.Equal(t, "renewed-access", token)
	}
	require.NoError(t, pool.Close(context.Background()))
}

// FR-002: when the session's token has expired and the finished refresh has no usable token for it, the
// exchange evaluates the session again, which renews it.
func TestExchangeWait_FinishedRefreshWithoutAUsableTokenRenewsTheSession(t *testing.T) {
	expired := time.Now().Add(-time.Second)
	session := backgroundSession(id.NewServiceID(), "expired-user")
	session.AccessTokenExpiresAt = &expired
	other := generationOf(session)
	other.callbackID = "another-callback"
	for _, tc := range []struct {
		name   string
		flight refreshFlightResult
	}{
		{"the refresh belongs to another generation", refreshFlightResult{initiator: other}},
		{"the returned token has expired too", refreshFlightResult{initiator: generationOf(session), session: session}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
			service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
				return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
			})
			provider, err := service.providerService.GetWithoutSecret(context.Background(), session.ServiceID)
			require.NoError(t, err)
			_, token, err := service.awaitExchangeRefresh(context.Background(), session.Principal, provider, session, "old", finishedRefresh(tc.flight), true)
			require.NoError(t, err)
			assert.Equal(t, "renewed-access", token)
			require.NoError(t, pool.Close(context.Background()))
		})
	}
}

// US1-S1: with every slot busy, the exchange returns the current token without waiting.
func TestExchangeWait_FullPoolReturnsCurrentTokenAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		serviceID := id.NewServiceID()
		busy := backgroundSession(serviceID, "busy-user")
		dropped := backgroundSession(serviceID, "dropped-user")
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, busy, dropped)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		waiting := exchangeInBackground(service, context.Background(), busy)
		synctest.Wait()
		started := time.Now()
		_, token, err := service.GetValidAccessToken(context.Background(), dropped.Principal, dropped.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-"+dropped.Principal.String(), token)
		assert.Zero(t, time.Since(started))
		close(gate)
		result := <-waiting
		require.NoError(t, result.err)
		assert.Equal(t, "renewed-access", result.token)
		require.NoError(t, pool.Close(context.Background()))
		assertBackgroundMetrics(t, reader, map[string]int64{
			"oauth2session.proactive_refresh.triggered":    1,
			"oauth2session.proactive_refresh.dropped":      1,
			"oauth2session.proactive_refresh.wait_expired": 0,
		})
	})
}

// US1-S5: a transient provider failure returns the current token and leaves the session unchanged.
func TestExchangeWait_TransientFailureReturnsCurrentToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "transient-user")
		service, store, logs, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			return operationTokenResponse(http.StatusServiceUnavailable, `{"error":"temporarily_unavailable"}`), nil
		})

		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-"+session.Principal.String(), token)
		require.NoError(t, pool.Close(context.Background()))
		stored := storedSessionFor(t, store, session)
		assert.Equal(t, session.EncryptedAccessToken, stored.EncryptedAccessToken)
		assert.Nil(t, stored.RefreshRejectedAt)
		failures := logs.events(t, "session.oauth2.refresh_failed")
		require.Len(t, failures, 1)
		assert.Equal(t, "background", failures[0]["triggered_by"])
		assertBackgroundMetrics(t, reader, map[string]int64{"oauth2session.proactive_refresh.failed": 1})
	})
}

// FR-002: a session store that can't lock the session fails transiently too. The provider issued no
// new token, so the current one stays valid.
func TestExchangeWait_UnavailableSessionStoreReturnsCurrentToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "unavailable-store-user")
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})
		service.refreshRepo = operationRefreshRepository(func(context.Context, id.Principal, id.ServiceID, func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
			return nil, errors.New("connection refused")
		})

		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-"+session.Principal.String(), token)
		require.NoError(t, pool.Close(context.Background()))
		assert.Zero(t, requests.Load())
	})
}

// FR-002: any other failure returns its error, as for an exchange that finds an expired token. The
// session may be gone, or the provider may already have issued new tokens and invalidated the
// current one.
func TestExchangeWait_NonTransientFailureReturnsTheError(t *testing.T) {
	issued := func(*http.Request) (*http.Response, error) {
		return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
	}
	for _, tc := range []struct {
		name      string
		detail    ErrorDetail
		transport func(*http.Request) (*http.Response, error)
		setup     func(*OAuth2SessionService, *backgroundStore)
	}{
		{
			name: "session deleted during the wait", detail: DetailSessionMissing, transport: issued,
			setup: func(service *OAuth2SessionService, store *backgroundStore) {
				service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
					store.delete(principal, serviceID)
					return store.withLocked(ctx, principal, serviceID, refresh)
				})
			},
		},
		{
			name: "new tokens not saved", detail: DetailPersistenceFailed, transport: issued,
			setup: func(service *OAuth2SessionService, store *backgroundStore) {
				service.refreshRepo = operationRefreshRepository(func(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
					if _, err := store.withLocked(ctx, principal, serviceID, func(ctx context.Context, current *storage.UserSession) (bool, error) {
						_, err := refresh(ctx, current)
						return false, err
					}); err != nil {
						return nil, err
					}
					return nil, errors.New("commit failed")
				})
			},
		},
		{
			name: "new tokens not encrypted", detail: DetailEncryptionFailed, transport: issued,
			setup: func(service *OAuth2SessionService, _ *backgroundStore) {
				service.encryption = operationEncryption{
					encrypt: func(context.Context, []byte, map[string]string) ([]byte, error) {
						return nil, errors.New("key unavailable")
					},
					decrypt: func(_ context.Context, data []byte, _ map[string]string) ([]byte, error) {
						return bytes.Clone(bytes.TrimPrefix(data, []byte("sealed:"))), nil
					},
				}
			},
		},
		{
			name: "success without an access token", detail: DetailProviderResponseInvalid,
			transport: func(*http.Request) (*http.Response, error) {
				return operationTokenResponse(http.StatusOK, `{"token_type":"Bearer","expires_in":3600}`), nil
			},
		},
		{
			name: "client rejected", detail: DetailProviderClientRejected,
			transport: func(*http.Request) (*http.Response, error) {
				return operationTokenResponse(http.StatusUnauthorized, `{"error":"invalid_client"}`), nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				session := backgroundSession(id.NewServiceID(), "non-transient-user")
				service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
				service.httpClient.Transport = operationTransport(tc.transport)
				if tc.setup != nil {
					tc.setup(service, store)
				}

				current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
				require.Error(t, err)
				assert.Equal(t, tc.detail, sessionFailureMetadata(err).Detail())
				assert.Nil(t, current)
				assert.Empty(t, token)
				require.NoError(t, pool.Close(context.Background()))
			})
		})
	}
}

// blockingFailureLog blocks the background refresh's failure log until release closes.
type blockingFailureLog struct {
	release chan struct{}
	blocked atomic.Bool
}

func (l *blockingFailureLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"msg":"oauth2 session refresh failed"`)) {
		l.blocked.Store(true)
		<-l.release
	}
	return len(p), nil
}

// FR-002: the exchange gets the refresh result as soon as the refresh has it. Logging the failure
// can't hold the re-authentication error back until the wait runs out.
func TestExchangeWait_SlowFailureLogDoesNotDelayTheRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "slow-log-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		logs := &blockingFailureLog{release: make(chan struct{})}
		service.logger = slog.New(slog.NewJSONHandler(logs, nil))
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
		})

		started := time.Now()
		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.ErrorIs(t, err, ErrRefreshRejected)
		assert.Empty(t, token)
		assert.Zero(t, time.Since(started))
		synctest.Wait()
		assert.True(t, logs.blocked.Load(), "the failure log is still blocked")
		close(logs.release)
		require.NoError(t, pool.Close(context.Background()))
		assert.NotNil(t, storedSessionFor(t, store, session).RefreshRejectedAt)
	})
}

// FR-002: the exchange falls back only to a valid token. When the token expires during the wait,
// the exchange keeps waiting for the refresh, as one that finds an expired token does.
func TestExchangeWait_TokenThatExpiresDuringTheWaitWaitsForTheRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "expiring-user")
		expiry := time.Now().Add(time.Second)
		session.AccessTokenExpiresAt = &expiry
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			time.Sleep(4 * time.Second)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		started := time.Now()
		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "renewed-access", token)
		assert.Equal(t, 4*time.Second, time.Since(started))
		require.NoError(t, pool.Close(context.Background()))
		assertBackgroundMetrics(t, reader, map[string]int64{"oauth2session.proactive_refresh.wait_expired": 0})
	})
}

// FR-002: when the token expired during the wait and the refresh then fails transiently, the exchange
// returns the refresh error rather than the expired token.
func TestExchangeWait_TokenThatExpiresBeforeAFailedRefreshReturnsTheError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "expired-failure-user")
		expiry := time.Now().Add(time.Second)
		session.AccessTokenExpiresAt = &expiry
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			time.Sleep(2 * time.Second)
			return operationTokenResponse(http.StatusServiceUnavailable, `{"error":"temporarily_unavailable"}`), nil
		})

		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrReauthenticationRequired)
		assert.Nil(t, current)
		assert.Empty(t, token)
		require.NoError(t, pool.Close(context.Background()))
	})
}

// US1-S6: a provider rejection returns the re-authentication error and is recorded (046-observed-refresh-token-rejection).
func TestExchangeWait_RejectionRequiresReauthentication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "rejected-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			return operationTokenResponse(http.StatusBadRequest, `{"error":"invalid_grant"}`), nil
		})

		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.ErrorIs(t, err, ErrRefreshRejected)
		assert.Nil(t, current)
		assert.Empty(t, token)
		require.NoError(t, pool.Close(context.Background()))
		stored := storedSessionFor(t, store, session)
		assert.NotNil(t, stored.RefreshRejectedAt)
		assert.Equal(t, session.EncryptedAccessToken, stored.EncryptedAccessToken)
		assert.Equal(t, session.EncryptedRefreshToken, stored.EncryptedRefreshToken)
	})
}

// US1-S6: a rejection that another replica records while this exchange waits also requires
// re-authentication, although the locked re-check skips the provider call.
func TestExchangeWait_RejectionRecordedElsewhereRequiresReauthentication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "rejected-elsewhere-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		var requests atomic.Int32
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			requests.Add(1)
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})
		find := service.sessionRepo.(operationSessionRepository).find
		service.sessionRepo = operationSessionRepository{find: func(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
			current, err := find(ctx, principal, serviceID)
			record := store.record(principal, serviceID)
			record.mu.Lock()
			rejectedAt := time.Now()
			record.session.RefreshRejectedAt = &rejectedAt
			record.mu.Unlock()
			return current, err
		}}

		current, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.ErrorIs(t, err, ErrRefreshRejected)
		assert.Nil(t, current)
		assert.Empty(t, token)
		require.NoError(t, pool.Close(context.Background()))
		assert.Zero(t, requests.Load())
	})
}

// FR-002: a wait of zero returns the current token at once and refreshes in the background.
func TestExchangeWait_ZeroWaitRefreshesInBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "background-user")
		service, store, _, pool := newExchangeWaitFixture(t, 0, 1, session)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		started := time.Now()
		_, token, err := service.GetValidAccessToken(context.Background(), session.Principal, session.ServiceID)
		require.NoError(t, err)
		assert.Equal(t, "old-"+session.Principal.String(), token)
		assert.Zero(t, time.Since(started))
		close(gate)
		require.NoError(t, pool.Close(context.Background()))
		assert.Equal(t, []byte("sealed:renewed-access"), storedSessionFor(t, store, session).EncryptedAccessToken)
		assertBackgroundMetrics(t, reader, map[string]int64{
			"oauth2session.proactive_refresh.triggered":    1,
			"oauth2session.proactive_refresh.wait_expired": 0,
		})
	})
}

// FR-002: only a token exchange waits. A service-scope check submits the refresh and returns at once.
func TestExchangeWait_ServiceScopeCheckDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := backgroundMetrics(t)
		session := backgroundSession(id.NewServiceID(), "scope-check-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		started := time.Now()
		snapshot := service.ServiceSessionSnapshot(context.Background(), session.Principal, session.ServiceID)
		assert.Equal(t, servicescope.UsabilityUsable, snapshot.Usability)
		assert.Zero(t, time.Since(started))
		close(gate)
		require.NoError(t, pool.Close(context.Background()))
		assert.Equal(t, []byte("sealed:renewed-access"), storedSessionFor(t, store, session).EncryptedAccessToken)
		assertBackgroundMetrics(t, reader, map[string]int64{
			"oauth2session.proactive_refresh.triggered":    1,
			"oauth2session.proactive_refresh.wait_expired": 0,
		})
	})
}

// FR-002: the configured wait reaches the service, and 0 turns the wait off.
func TestExchangeWait_ConfigFromPortsKeepsTheConfiguredWait(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured time.Duration
		want       time.Duration
	}{
		{"configured", 1500 * time.Millisecond, 1500 * time.Millisecond},
		{"zero turns the wait off", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := NewConfigFromPorts(ports.ThirdPartyOAuth2Config{}, ports.TokenRefreshConfig{ExchangeWait: tc.configured}, "https://broker.example.com/")
			assert.Equal(t, tc.want, config.RefreshExchangeWait)
		})
	}
}

// A caller that gives up stops waiting; the refresh still commits.
func TestExchangeWait_CallerCancellationStopsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "canceled-user")
		service, store, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := exchangeInBackground(service, ctx, session)
		synctest.Wait()
		cancel()
		result := <-done
		require.ErrorIs(t, result.err, context.Canceled)
		assert.Empty(t, result.token)
		close(gate)
		require.NoError(t, pool.Close(context.Background()))
		assert.Equal(t, []byte("sealed:renewed-access"), storedSessionFor(t, store, session).EncryptedAccessToken)
	})
}

// A caller that gives up also stops waiting when the token expired and the exchange wait has run out.
func TestExchangeWait_CallerCancellationAfterTheTokenExpiredStopsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := backgroundSession(id.NewServiceID(), "canceled-expired-user")
		expiry := time.Now().Add(time.Second)
		session.AccessTokenExpiresAt = &expiry
		service, _, _, pool := newExchangeWaitFixture(t, 3*time.Second, 1, session)
		gate := make(chan struct{})
		service.httpClient.Transport = operationTransport(func(*http.Request) (*http.Response, error) {
			<-gate
			return operationTokenResponse(http.StatusOK, renewedTokenResponse), nil
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		started := time.Now()
		_, token, err := service.GetValidAccessToken(ctx, session.Principal, session.ServiceID)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Empty(t, token)
		assert.Equal(t, 5*time.Second, time.Since(started))
		close(gate)
		require.NoError(t, pool.Close(context.Background()))
	})
}

// FR-016: expires_in ends at the start of the lookahead for a session that can refresh.
func TestExchangeExpiresIn_EndsBeforeTheLookaheadForRefreshableSessions(t *testing.T) {
	service := &OAuth2SessionService{config: Config{RefreshLookahead: 5 * time.Minute}}
	now := time.Date(2026, 12, 9, 10, 10, 0, 0, time.UTC)
	at := func(offset time.Duration) *time.Time {
		value := now.Add(offset)
		return &value
	}
	seconds := func(value int64) *int64 { return &value }
	rejectedAt := now.Add(-time.Hour)
	refresh := []byte("sealed:refresh")
	for _, tc := range []struct {
		name    string
		session storage.UserSession
		want    *int64
	}{
		{"no expiry", storage.UserSession{EncryptedRefreshToken: refresh}, nil},
		{"refreshable, outside the lookahead", storage.UserSession{AccessTokenExpiresAt: at(50 * time.Minute), EncryptedRefreshToken: refresh}, seconds(2700)},
		{"refreshable, rounds down", storage.UserSession{AccessTokenExpiresAt: at(50*time.Minute + 900*time.Millisecond), EncryptedRefreshToken: refresh}, seconds(2700)},
		{"refreshable, inside the lookahead", storage.UserSession{AccessTokenExpiresAt: at(4 * time.Minute), EncryptedRefreshToken: refresh}, seconds(0)},
		{"refreshable, expired", storage.UserSession{AccessTokenExpiresAt: at(-time.Minute), EncryptedRefreshToken: refresh}, seconds(0)},
		{"no refresh token", storage.UserSession{AccessTokenExpiresAt: at(50 * time.Minute)}, seconds(3000)},
		{"rejected refresh token", storage.UserSession{AccessTokenExpiresAt: at(50 * time.Minute), EncryptedRefreshToken: refresh, RefreshRejectedAt: &rejectedAt}, seconds(3000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, service.ExchangeExpiresIn(&tc.session, now))
		})
	}
}
