package oauth2session_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Usability for specs/055-incremental-service-authorization FR-008 and FR-018.
func TestCheckServiceUsability(t *testing.T) {
	hour := time.Hour
	for _, tc := range []struct {
		name            string
		noSession       bool
		accessExpiresIn *time.Duration
		hasRefresh      bool
		refreshRejected bool
		providerStatus  int
		providerBody    string
		scopes          []string
		effective       []string
		want            servicescope.Usability
		wantCalls       int32
		wantMarker      bool
	}{
		{name: "valid access with sufficient scopes and absent refresh", accessExpiresIn: &hour, scopes: []string{"repo", "user:email"}, effective: []string{"repo", "user:email"}, want: servicescope.UsabilityUsable},
		{name: "valid access with a recorded refresh rejection", accessExpiresIn: &hour, hasRefresh: true, refreshRejected: true, scopes: []string{"repo"}, effective: []string{"repo"}, want: servicescope.UsabilityUnusableDefinitive},
		{name: "valid access missing an effective scope despite empty configured scopes", accessExpiresIn: &hour, scopes: []string{"repo"}, effective: []string{"repo", "user:email"}, want: servicescope.UsabilityUnusableDefinitive},
		{name: "expired access refreshed successfully", hasRefresh: true, providerStatus: 200, providerBody: `{"access_token":"fresh","token_type":"Bearer","expires_in":3600}`, scopes: []string{"repo"}, effective: []string{"repo"}, want: servicescope.UsabilityUsable, wantCalls: 1},
		{name: "refreshed access missing an effective scope", hasRefresh: true, providerStatus: 200, providerBody: `{"access_token":"fresh","token_type":"Bearer","expires_in":3600}`, scopes: []string{"repo"}, effective: []string{"repo", "user:email"}, want: servicescope.UsabilityUnusableDefinitive, wantCalls: 1},
		{name: "expired access without refresh", scopes: []string{"repo"}, want: servicescope.UsabilityUnusableDefinitive},
		{name: "expired access with a recorded refresh rejection", hasRefresh: true, refreshRejected: true, scopes: []string{"repo"}, want: servicescope.UsabilityUnusableDefinitive},
		{name: "provider invalid_grant persists the rejection marker", hasRefresh: true, providerStatus: 400, providerBody: `{"error":"invalid_grant"}`, scopes: []string{"repo"}, want: servicescope.UsabilityUnusableDefinitive, wantCalls: 1, wantMarker: true},
		{name: "provider 503 is transient", hasRefresh: true, providerStatus: 503, providerBody: `{"error":"temporarily_unavailable"}`, scopes: []string{"repo"}, want: servicescope.UsabilityUnverifiableTransient, wantCalls: -1},
		{name: "provider 429 is transient", hasRefresh: true, providerStatus: 429, providerBody: `{"error":"slow_down"}`, scopes: []string{"repo"}, want: servicescope.UsabilityUnverifiableTransient, wantCalls: -1},
		{name: "missing session", noSession: true, want: servicescope.UsabilityMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			service, _, sessions, _, _, services := setupServiceWithConfig(t, nil)
			principal := id.Principal("alice@example.com")
			serviceID := id.NewServiceID()
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.providerStatus)
				_, _ = fmt.Fprint(w, tc.providerBody)
			}))
			defer upstream.Close()
			provider := createTestService(serviceID)
			provider.Endpoints.TokenEndpoint = upstream.URL
			require.NoError(t, services.Create(ctx, provider))

			if !tc.noSession {
				enc := newTestEncryption(t)
				encContext := domainencryption.NewServiceBranchKeySubject(serviceID).EncryptionContext()
				access, err := enc.Encrypt(ctx, []byte("stored-access"), encContext)
				require.NoError(t, err)
				accessExpiry := time.Now().Add(-time.Hour)
				if tc.accessExpiresIn != nil {
					accessExpiry = time.Now().Add(*tc.accessExpiresIn)
				}
				session := &storage.UserSession{
					ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID,
					EncryptedAccessToken: access, TokenType: "Bearer", AccessTokenExpiresAt: &accessExpiry,
					Scope: tc.scopes, EncryptionContext: storage.EncryptionContext{ServiceID: serviceID},
					InitiatedAt: time.Now(), CreatedAt: time.Now(),
				}
				if tc.hasRefresh {
					session.EncryptedRefreshToken, err = enc.Encrypt(ctx, []byte("stored-refresh"), encContext)
					require.NoError(t, err)
					if tc.refreshRejected {
						rejectedAt := time.Now().Add(-time.Hour)
						session.RefreshRejectedAt = &rejectedAt
					}
				}
				require.NoError(t, sessions.Create(ctx, session))
			}

			assert.Equal(t, tc.want, service.CheckServiceUsability(ctx, principal, serviceID, tc.effective))
			if tc.wantCalls < 0 {
				assert.Positive(t, calls.Load(), "transient failures follow the existing retry policy")
			} else {
				assert.Equal(t, tc.wantCalls, calls.Load())
			}
			if tc.noSession {
				return
			}
			stored, err := sessions.FindByPrincipalAndService(ctx, principal, serviceID)
			require.NoError(t, err)
			require.NotNil(t, stored)
			if tc.wantMarker {
				require.NotNil(t, stored.RefreshRejectedAt)
				assert.False(t, stored.CanRefresh(), "a definitive rejection is persisted")
			}
			if tc.want == servicescope.UsabilityUnverifiableTransient {
				assert.True(t, stored.CanRefresh(), "a transient failure never persists unusability")
			}
		})
	}
}

func TestServiceSessionSnapshotUsesOneVerifiedRead(t *testing.T) {
	ctx := context.Background()
	service, _, sessions, _, _, services := setupServiceWithConfig(t, nil)
	principal := id.Principal("alice@example.com")
	serviceID := id.NewServiceID()
	require.NoError(t, services.Create(ctx, createTestService(serviceID)))
	enc := newTestEncryption(t)
	access, err := enc.Encrypt(ctx, []byte("stored-access"), domainencryption.NewServiceBranchKeySubject(serviceID).EncryptionContext())
	require.NoError(t, err)
	expiry := time.Now().Add(time.Hour)
	require.NoError(t, sessions.Create(ctx, &storage.UserSession{
		ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID, EncryptedAccessToken: access,
		TokenType: "Bearer", AccessTokenExpiresAt: &expiry, Scope: []string{"repo"},
		EncryptionContext: storage.EncryptionContext{ServiceID: serviceID}, InitiatedAt: time.Now(), CreatedAt: time.Now(),
	}))

	snapshot := service.ServiceSessionSnapshot(ctx, principal, serviceID)
	assert.Equal(t, servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo"}}, snapshot)
	assert.Equal(t, servicescope.UsabilityUnusableDefinitive, snapshot.For([]string{"repo", "user:email"}))

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	assert.Equal(t, servicescope.UsabilityUnverifiableTransient, service.ServiceSessionSnapshot(canceled, principal, serviceID).Usability)
}

// storeClientIdentitySession stores a session for serviceID whose access token is valid for
// accessExpiresIn and which holds a refresh token.
func storeClientIdentitySession(t *testing.T, sessions ports.UserSessionRepository, principal id.Principal, serviceID id.ServiceID, accessExpiresIn time.Duration, mutate func(*storage.UserSession)) {
	t.Helper()
	ctx := context.Background()
	enc := newTestEncryption(t)
	encContext := domainencryption.NewServiceBranchKeySubject(serviceID).EncryptionContext()
	access, err := enc.Encrypt(ctx, []byte("stored-access"), encContext)
	require.NoError(t, err)
	refresh, err := enc.Encrypt(ctx, []byte("stored-refresh"), encContext)
	require.NoError(t, err)
	expiry := time.Now().Add(accessExpiresIn)
	established := id.ClientID("test-client-id")
	session := &storage.UserSession{
		ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID, CallbackID: "callback-1",
		UpstreamClientID: &established, EncryptedAccessToken: access, EncryptedRefreshToken: refresh,
		TokenType: "Bearer", AccessTokenExpiresAt: &expiry, Scope: []string{"repo"},
		EncryptionContext: storage.EncryptionContext{ServiceID: serviceID}, InitiatedAt: time.Now(), CreatedAt: time.Now(),
	}
	if mutate != nil {
		mutate(session)
	}
	require.NoError(t, sessions.Create(ctx, session))
}

// Release check for specs/20261202-140239-client-id-session-invalidation FR-008, FR-009 and SR-004.
func TestGetValidAccessTokenForServiceRefusesClientIDInvalidatedSessions(t *testing.T) {
	rejectedAt := time.Now().Add(-time.Minute)
	invalidatedAt := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name     string
		accessIn time.Duration
		mutate   func(*storage.UserSession)
	}{
		{name: "superseded session with a valid access token", accessIn: time.Hour, mutate: func(s *storage.UserSession) { s.ClientIdentitySuperseded = true }},
		{name: "persisted invalidation with a valid access token", accessIn: time.Hour, mutate: func(s *storage.UserSession) { s.ClientIDInvalidatedAt = &invalidatedAt }},
		{name: "superseded session with an expired access token and a refresh token", accessIn: -time.Hour, mutate: func(s *storage.UserSession) { s.ClientIdentitySuperseded = true }},
		{name: "invalidation is checked before a refresh rejection", accessIn: -time.Hour, mutate: func(s *storage.UserSession) {
			s.ClientIdentitySuperseded, s.RefreshRejectedAt = true, &rejectedAt
		}},
		{name: "invalidation is checked before decryption", accessIn: time.Hour, mutate: func(s *storage.UserSession) {
			s.ClientIDInvalidatedAt, s.EncryptedAccessToken = &invalidatedAt, []byte("not-ciphertext")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			service, _, sessions, _, _, services := setupServiceWithConfig(t, nil)
			principal := id.Principal("alice@example.com")
			serviceID := id.NewServiceID()
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer upstream.Close()
			provider := createTestService(serviceID)
			provider.Endpoints.TokenEndpoint = upstream.URL
			require.NoError(t, services.Create(ctx, provider))
			storeClientIdentitySession(t, sessions, principal, serviceID, tc.accessIn, tc.mutate)
			resolved, err := services.GetWithoutSecret(ctx, serviceID)
			require.NoError(t, err)

			session, token, err := service.GetValidAccessTokenForService(ctx, principal, resolved)
			require.Error(t, err)
			assert.Nil(t, session)
			assert.Empty(t, token)
			require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
			require.ErrorIs(t, err, oauth2session.ErrReauthenticationRequired)
			require.ErrorIs(t, err, oauth2session.ErrRefreshNotAvailable)
			var failure *oauth2session.OperationError
			require.ErrorAs(t, err, &failure)
			assert.Equal(t, oauth2session.DetailClientIDInvalidated, failure.Metadata().Detail())
			assert.Zero(t, calls.Load(), "an invalidated session never reaches the provider")
			assert.Equal(t, servicescope.UsabilityUnusableDefinitive, service.ServiceSessionSnapshot(ctx, principal, serviceID).Usability)
			assert.Zero(t, calls.Load(), "an invalidated session never reaches the provider")
		})
	}
}

// GetValidAccessToken reads the session before the service and never decrypts the client secret
// (specs/20261202-140239-client-id-session-invalidation contracts/ports.md §4).
func TestGetValidAccessTokenReadsTheServiceWithoutItsSecret(t *testing.T) {
	ctx := context.Background()
	principal := id.Principal("alice@example.com")

	t.Run("a missing session stays missing when the service cannot be read", func(t *testing.T) {
		service, _, _, _, _, _ := setupServiceWithConfig(t, nil)
		_, _, err := service.GetValidAccessToken(ctx, principal, id.NewServiceID())
		var failure *oauth2session.OperationError
		require.ErrorAs(t, err, &failure)
		assert.Equal(t, oauth2session.DetailSessionMissing, failure.Metadata().Detail())
	})

	undecryptableService := func(t *testing.T) (*oauth2session.OAuth2SessionService, ports.UserSessionRepository, id.ServiceID) {
		t.Helper()
		service, providers, sessions, _, _, _ := setupServiceWithConfig(t, nil)
		serviceID := id.NewServiceID()
		provider := createTestService(serviceID)
		provider.Secret = model.NewEncryptedSecret([]byte("not-ciphertext"))
		require.NoError(t, providers.Create(ctx, provider))
		return service, sessions, serviceID
	}

	t.Run("a valid access token releases although the client secret cannot be decrypted", func(t *testing.T) {
		service, sessions, serviceID := undecryptableService(t)
		storeClientIdentitySession(t, sessions, principal, serviceID, time.Hour, nil)
		_, token, err := service.GetValidAccessToken(ctx, principal, serviceID)
		require.NoError(t, err)
		assert.Equal(t, "stored-access", token)
	})

	t.Run("an invalidated session stays invalidated although the client secret cannot be decrypted", func(t *testing.T) {
		service, sessions, serviceID := undecryptableService(t)
		storeClientIdentitySession(t, sessions, principal, serviceID, time.Hour, func(s *storage.UserSession) { s.ClientIdentitySuperseded = true })
		_, _, err := service.GetValidAccessToken(ctx, principal, serviceID)
		var failure *oauth2session.OperationError
		require.ErrorAs(t, err, &failure)
		assert.Equal(t, oauth2session.DetailClientIDInvalidated, failure.Metadata().Detail())
	})

	t.Run("an invalidated session stays invalidated when the service cannot be read", func(t *testing.T) {
		service, providers, sessions, _, _, services := setupServiceWithConfig(t, nil)
		serviceID := id.NewServiceID()
		require.NoError(t, services.Create(ctx, createTestService(serviceID)))
		invalidatedAt := time.Now().Add(-time.Minute)
		storeClientIdentitySession(t, sessions, principal, serviceID, time.Hour, func(s *storage.UserSession) { s.ClientIDInvalidatedAt = &invalidatedAt })
		providers.mu.Lock()
		delete(providers.providers, serviceID)
		providers.mu.Unlock()
		_, _, err := service.GetValidAccessToken(ctx, principal, serviceID)
		require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated)
		var failure *oauth2session.OperationError
		require.ErrorAs(t, err, &failure)
		assert.Equal(t, oauth2session.DetailClientIDInvalidated, failure.Metadata().Detail())
		assert.Equal(t, servicescope.UsabilityUnusableDefinitive, service.ServiceSessionSnapshot(ctx, principal, serviceID).Usability)
	})
}
