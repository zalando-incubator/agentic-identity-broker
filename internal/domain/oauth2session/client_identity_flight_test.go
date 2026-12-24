package oauth2session_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

// refreshGate holds the first locked refresh at one point until release closes.
type refreshGate struct {
	held    chan struct{}
	release chan struct{}
}

func newRefreshGate() *refreshGate {
	return &refreshGate{held: make(chan struct{}), release: make(chan struct{})}
}

func (g *refreshGate) hold() {
	if g == nil {
		return
	}
	close(g.held)
	<-g.release
}

// heldRefreshRepository holds the first locked refresh before the session lock, after its commit,
// or at both points.
type heldRefreshRepository struct {
	ports.UserSessionRefreshRepository
	once        sync.Once
	beforeLock  *refreshGate
	afterCommit *refreshGate
}

func (r *heldRefreshRepository) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
	first := false
	r.once.Do(func() { first = true })
	if first {
		r.beforeLock.hold()
	}
	session, err := r.UserSessionRefreshRepository.WithLockedSession(ctx, principal, serviceID, refresh)
	if first {
		r.afterCommit.hold()
	}
	return session, err
}

type flightFixture struct {
	service   *oauth2session.OAuth2SessionService
	providers *thirdparty.ThirdpartyOAuth2ProviderService
	sessions  ports.UserSessionRepository
	held      *heldRefreshRepository
	reads     chan struct{}
	joins     chan struct{}
	principal id.Principal
	serviceID id.ServiceID
	refreshes chan string
}

type releaseResult struct {
	token string
	err   error
}

func newFlightFixture(t *testing.T, beforeLock, afterCommit *refreshGate) *flightFixture {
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
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(request.Form.Get("refresh_token"), "rejected-") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		n := issued.Add(1)
		_, _ = io.WriteString(w, fmt.Sprintf(`{"access_token":"access-%d","refresh_token":"refresh-%d","token_type":"Bearer","expires_in":3600}`, n, n))
	}))
	t.Cleanup(upstream.Close)
	provider := createTestService(serviceID)
	provider.Endpoints.TokenEndpoint = upstream.URL
	require.NoError(t, providers.Create(ctx, provider))
	held := &heldRefreshRepository{UserSessionRefreshRepository: sessions, beforeLock: beforeLock, afterCommit: afterCommit}
	reads := make(chan struct{}, 8)
	service := oauth2session.NewOAuth2SessionService(providers, observedSessionReads{UserSessionRepository: sessions, reads: reads}, sessions, held, grants, agents, newTestEncryption(t),
		&http.Client{}, nil, oauth2session.DefaultConfig(), slog.New(slog.DiscardHandler))
	joins := make(chan struct{}, 8)
	oauth2session.ObserveRefreshFlightJoins(service, joins)
	return &flightFixture{service: service, providers: providers, sessions: sessions, held: held, reads: reads, joins: joins, principal: principal, serviceID: serviceID, refreshes: refreshes}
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
		ID: sessionID, PrincipalKind: id.PrincipalKindHuman, Principal: f.principal, ServiceID: f.serviceID, CallbackID: callbackID,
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

// awaitJoin waits until a release has registered with the refresh flight. While a gate holds the
// flight open, that release receives the held flight's result.
func (f *flightFixture) awaitJoin(t *testing.T) {
	t.Helper()
	select {
	case <-f.joins:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the release did not join the refresh flight")
	}
}

func awaitHeld(t *testing.T, gate *refreshGate) {
	t.Helper()
	select {
	case <-gate.held:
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
			afterCommit := newRefreshGate()
			f := newFlightFixture(t, nil, afterCommit)
			sessionID := id.NewSessionID()
			f.store(t, sessionID, "callback-A", "expired-A", "refresh-A", -time.Minute, nil)
			first := f.release(t, method)
			f.awaitJoin(t)
			awaitHeld(t, afterCommit)
			assert.Equal(t, "refresh-A", f.nextRefresh(t))
			f.store(t, sessionID, "callback-B", "expired-B", "refresh-B", -time.Minute, nil)

			second := f.release(t, method)
			f.awaitJoin(t)
			close(afterCommit.release)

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
			beforeLock := newRefreshGate()
			f := newFlightFixture(t, beforeLock, nil)
			sessionID := id.NewSessionID()
			f.store(t, sessionID, "callback-A", "valid-A", "refresh-A", time.Minute, nil)
			background := f.release(t, method)
			outcome := awaitRelease(t, background)
			require.NoError(t, outcome.err)
			assert.Equal(t, "valid-A", outcome.token)
			awaitHeld(t, beforeLock)
			f.store(t, sessionID, "callback-A", "expired-A", "refresh-A", -time.Minute, nil)

			recipient := f.release(t, method)
			f.awaitJoin(t)
			invalidatedAt := time.Now()
			f.store(t, sessionID, "callback-A", "expired-A", "refresh-A", -time.Minute, &invalidatedAt)
			close(beforeLock.release)

			outcome = awaitRelease(t, recipient)
			assert.Empty(t, outcome.token)
			require.ErrorIs(t, outcome.err, oauth2session.ErrClientIDInvalidated)
			assert.Empty(t, f.refreshes, "an invalidated session is never refreshed")
		})
	}
}

func TestFlightRecipientReevaluatesAReconnectInsteadOfAnInvalidatedResult(t *testing.T) {
	for _, method := range releaseMethods {
		t.Run(method, func(t *testing.T) {
			beforeLock, afterCommit := newRefreshGate(), newRefreshGate()
			f := newFlightFixture(t, beforeLock, afterCommit)
			sessionID := id.NewSessionID()
			f.store(t, sessionID, "callback-A", "valid-A", "refresh-A", time.Minute, nil)
			background := f.release(t, method)
			outcome := awaitRelease(t, background)
			require.NoError(t, outcome.err)
			assert.Equal(t, "valid-A", outcome.token)
			awaitHeld(t, beforeLock)
			invalidatedAt := time.Now()
			f.store(t, sessionID, "callback-A", "valid-A", "refresh-A", time.Minute, &invalidatedAt)
			close(beforeLock.release)
			awaitHeld(t, afterCommit)
			f.store(t, sessionID, "callback-B", "expired-B", "refresh-B", -time.Minute, nil)

			recipient := f.release(t, method)
			f.awaitJoin(t)
			close(afterCommit.release)

			outcome = awaitRelease(t, recipient)
			require.NoError(t, outcome.err, "the invalidation of the replaced generation says nothing about the reconnected session")
			assert.Equal(t, "access-1", outcome.token)
			assert.Equal(t, "refresh-B", f.nextRefresh(t))
		})
	}
}

func TestFlightRecipientOfAnotherGenerationDoesNotReceiveItsError(t *testing.T) {
	for _, method := range releaseMethods {
		t.Run(method, func(t *testing.T) {
			afterCommit := newRefreshGate()
			f := newFlightFixture(t, nil, afterCommit)
			sessionID := id.NewSessionID()
			f.store(t, sessionID, "callback-A", "expired-A", "rejected-A", -time.Minute, nil)
			first := f.release(t, method)
			f.awaitJoin(t)
			awaitHeld(t, afterCommit)
			assert.Equal(t, "rejected-A", f.nextRefresh(t))
			f.store(t, sessionID, "callback-B", "expired-B", "refresh-B", -time.Minute, nil)

			second := f.release(t, method)
			f.awaitJoin(t)
			close(afterCommit.release)

			firstOutcome := awaitRelease(t, first)
			require.ErrorIs(t, firstOutcome.err, oauth2session.ErrRefreshRejected, "the replaced generation keeps its own error")
			secondOutcome := awaitRelease(t, second)
			require.NoError(t, secondOutcome.err, "the error of another generation says nothing about the reconnected session")
			assert.Equal(t, "access-1", secondOutcome.token)
			assert.Equal(t, "refresh-B", f.nextRefresh(t))
		})
	}
}
