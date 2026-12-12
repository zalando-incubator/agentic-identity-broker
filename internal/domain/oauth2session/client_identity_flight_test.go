package oauth2session_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// heldRefreshRepository holds the first locked refresh until release closes, before the
// session lock or after its commit.
type heldRefreshRepository struct {
	ports.UserSessionRefreshRepository
	afterCommit bool
	once        sync.Once
	held        chan struct{}
	release     chan struct{}
}

func (r *heldRefreshRepository) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
	first := false
	r.once.Do(func() { first = true })
	if first && !r.afterCommit {
		close(r.held)
		<-r.release
	}
	session, err := r.UserSessionRefreshRepository.WithLockedSession(ctx, principal, serviceID, refresh)
	if first && r.afterCommit {
		close(r.held)
		<-r.release
	}
	return session, err
}

type flightFixture struct {
	service   *oauth2session.OAuth2SessionService
	providers *thirdparty.ThirdpartyOAuth2ProviderService
	sessions  ports.UserSessionRepository
	held      *heldRefreshRepository
	reads     chan struct{}
	principal id.Principal
	serviceID id.ServiceID
	refreshes chan string
}

type releaseResult struct {
	token string
	err   error
}

func newFlightFixture(t *testing.T, afterCommit bool) *flightFixture {
	t.Helper()
	ctx := context.Background()
	_, _, sessions, grants, agents, providers := setupServiceWithConfig(t, nil)
	principal := id.Principal("flight@example.com")
	serviceID := id.NewServiceID()
	var issued atomic.Int32
	refreshes := make(chan string, 8)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		assert.NoError(t, request.ParseForm())
		refreshes <- request.Form.Get("refresh_token")
		n := issued.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"access_token":"access-%d","refresh_token":"refresh-%d","token_type":"Bearer","expires_in":3600}`, n, n))
	}))
	t.Cleanup(upstream.Close)
	provider := createTestService(serviceID)
	provider.Endpoints.TokenEndpoint = upstream.URL
	require.NoError(t, providers.Create(ctx, provider))
	held := &heldRefreshRepository{UserSessionRefreshRepository: sessions.(ports.UserSessionRefreshRepository), afterCommit: afterCommit, held: make(chan struct{}), release: make(chan struct{})}
	reads := make(chan struct{}, 8)
	service := oauth2session.NewOAuth2SessionService(providers, observedSessionReads{UserSessionRepository: sessions, reads: reads}, held, grants, agents, newTestEncryption(t),
		&http.Client{}, nil, oauth2session.DefaultConfig(), slog.New(slog.DiscardHandler))
	return &flightFixture{service: service, providers: providers, sessions: sessions, held: held, reads: reads, principal: principal, serviceID: serviceID, refreshes: refreshes}
}

func (f *flightFixture) store(t *testing.T, sessionID id.SessionID, callbackID, access, refresh string, accessExpiresIn time.Duration, invalidatedAt *time.Time) {
	t.Helper()
	ctx := context.Background()
	encryption := newTestEncryption(t)
	encryptionContext := domainencryption.NewServiceBranchKeySubject(f.serviceID).EncryptionContext()
	encryptedAccess, err := encryption.Encrypt(ctx, []byte(access), encryptionContext)
	require.NoError(t, err)
	encryptedRefresh, err := encryption.Encrypt(ctx, []byte(refresh), encryptionContext)
	require.NoError(t, err)
	expiry := time.Now().Add(accessExpiresIn)
	established := id.ClientID("test-client-id")
	require.NoError(t, f.sessions.Create(ctx, &storage.UserSession{
		ID: sessionID, Principal: f.principal, ServiceID: f.serviceID, CallbackID: callbackID,
		UpstreamClientID: &established, EncryptedAccessToken: encryptedAccess, EncryptedRefreshToken: encryptedRefresh,
		TokenType: "Bearer", AccessTokenExpiresAt: &expiry, Scope: []string{"repo"}, ClientIDInvalidatedAt: invalidatedAt,
		EncryptionContext: storage.EncryptionContext{ServiceID: f.serviceID}, InitiatedAt: time.Now(), CreatedAt: time.Now(),
	}))
}

// release starts a token release with the named method and returns its result channel once the
// release has read its session.
func (f *flightFixture) release(t *testing.T, method string) <-chan releaseResult {
	t.Helper()
	result := make(chan releaseResult, 1)
	go func() {
		var token string
		var err error
		if method == "GetValidAccessToken" {
			_, token, err = f.service.GetValidAccessToken(context.Background(), f.principal, f.serviceID)
		} else {
			var service *model.ThirdpartyOAuth2ProviderEntity
			service, err = f.providers.GetWithoutSecret(context.Background(), f.serviceID)
			if err == nil {
				_, token, err = f.service.GetValidAccessTokenForService(context.Background(), f.principal, service)
			}
		}
		result <- releaseResult{token: token, err: err}
	}()
	select {
	case <-f.reads:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the release did not read its session")
	}
	return result
}

// nextRefresh returns the refresh token of the next provider request.
func (f *flightFixture) nextRefresh(t *testing.T) string {
	t.Helper()
	select {
	case refresh := <-f.refreshes:
		return refresh
	case <-time.After(5 * time.Second):
		assert.Fail(t, "no provider refresh request arrived")
		return ""
	}
}

// joinFlight gives a release that read its session time to join the shared refresh flight that
// the held repository keeps open. A release that misses the flight starts its own, which the
// assertions accept as well.
func joinFlight() { time.Sleep(100 * time.Millisecond) }

func awaitHeld(t *testing.T, held *heldRefreshRepository) {
	t.Helper()
	select {
	case <-held.held:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the refresh flight did not start")
	}
}

func awaitRelease(t *testing.T, result <-chan releaseResult) releaseResult {
	t.Helper()
	select {
	case outcome := <-result:
		return outcome
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the release did not finish")
		return releaseResult{}
	}
}

var releaseMethods = []string{"GetValidAccessToken", "GetValidAccessTokenForService"}

func TestFlightRecipientDiscardsTheResultOfAnotherCallbackGeneration(t *testing.T) {
	for _, method := range releaseMethods {
		t.Run(method, func(t *testing.T) {
			f := newFlightFixture(t, true)
			sessionID := id.NewSessionID()
			f.store(t, sessionID, "callback-A", "expired-A", "refresh-A", -time.Minute, nil)
			first := f.release(t, method)
			awaitHeld(t, f.held)
			assert.Equal(t, "refresh-A", f.nextRefresh(t))
			f.store(t, sessionID, "callback-B", "expired-B", "refresh-B", -time.Minute, nil)

			second := f.release(t, method)
			joinFlight()
			close(f.held.release)

			firstOutcome := awaitRelease(t, first)
			require.NoError(t, firstOutcome.err)
			assert.Equal(t, "access-1", firstOutcome.token)
			secondOutcome := awaitRelease(t, second)
			require.NoError(t, secondOutcome.err)
			assert.Equal(t, "access-2", secondOutcome.token, "the reconnected session must not receive the token refreshed for the replaced one")
			assert.Equal(t, "refresh-B", f.nextRefresh(t))
		})
	}
}

func TestFlightRecipientRejectsAnInvalidatedResultReturnedWithoutError(t *testing.T) {
	for _, method := range releaseMethods {
		t.Run(method, func(t *testing.T) {
			f := newFlightFixture(t, false)
			sessionID := id.NewSessionID()
			f.store(t, sessionID, "callback-A", "valid-A", "refresh-A", time.Minute, nil)
			background := f.release(t, method)
			outcome := awaitRelease(t, background)
			require.NoError(t, outcome.err)
			assert.Equal(t, "valid-A", outcome.token)
			awaitHeld(t, f.held)
			f.store(t, sessionID, "callback-A", "expired-A", "refresh-A", -time.Minute, nil)

			recipient := f.release(t, method)
			joinFlight()
			invalidatedAt := time.Now()
			f.store(t, sessionID, "callback-A", "expired-A", "refresh-A", -time.Minute, &invalidatedAt)
			close(f.held.release)

			outcome = awaitRelease(t, recipient)
			assert.Empty(t, outcome.token)
			require.ErrorIs(t, outcome.err, oauth2session.ErrClientIDInvalidated)
			assert.Empty(t, f.refreshes, "an invalidated session is never refreshed")
		})
	}
}
