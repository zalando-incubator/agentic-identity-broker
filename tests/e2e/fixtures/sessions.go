package fixtures

import (
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// GitHubSessionForPrincipal returns a fixture for an active GitHub OAuth2 session.
func GitHubSessionForPrincipal(principal string) *storage.UserSession {
	now := time.Now()
	accessTokenExpires := now.Add(1 * time.Hour)
	ghServiceID := id.MustParseServiceID("a0000000-0000-0000-0000-000000000001")

	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             ghServiceID,
		EncryptedAccessToken:  EncryptedToken(ghServiceID.String(), "github-token-xyz"),
		EncryptedRefreshToken: EncryptedToken(ghServiceID.String(), "github-refresh-xyz"),
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  &accessTokenExpires,
		Scope:                 []string{"repo", "user"},
		EncryptionContext: storage.EncryptionContext{
			ServiceID: ghServiceID,
		},
		InitiatedAt: now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// DueGitHubSessionForPrincipal returns an active GitHub session whose one-hour access token was
// stored an hour before expiry, so a sweep treats it as longer-lived than a short lookahead.
func DueGitHubSessionForPrincipal(principal string, expiry time.Time) *storage.UserSession {
	session := GitHubSessionForPrincipal(principal)
	session.AccessTokenExpiresAt = &expiry
	written := expiry.Add(-time.Hour)
	session.InitiatedAt, session.CreatedAt, session.UpdatedAt = written, written, written
	return session
}

// ExpiredGitHubSessionForPrincipal returns a GitHub session whose one-hour access token expired an hour ago.
func ExpiredGitHubSessionForPrincipal(principal string) *storage.UserSession {
	now := time.Now()
	accessTokenExpired := now.Add(-1 * time.Hour)
	ghServiceID := id.MustParseServiceID("a0000000-0000-0000-0000-000000000001")

	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             ghServiceID,
		EncryptedAccessToken:  EncryptedToken(ghServiceID.String(), "expired-github-token"),
		EncryptedRefreshToken: EncryptedToken(ghServiceID.String(), "github-refresh-xyz"),
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  &accessTokenExpired,
		Scope:                 []string{"repo", "user"},
		EncryptionContext: storage.EncryptionContext{
			ServiceID: ghServiceID,
		},
		InitiatedAt: now.Add(-2 * time.Hour),
		CreatedAt:   now.Add(-2 * time.Hour),
		UpdatedAt:   now.Add(-2 * time.Hour),
	}
}

// FullyExpiredSessionForPrincipal returns a session whose access token is expired and whose
// refresh token the provider has rejected, so it requires reauthentication.
func FullyExpiredSessionForPrincipal(principal string, serviceID id.ServiceID) *storage.UserSession {
	now := time.Now()
	accessTokenExpired := now.Add(-2 * time.Hour)
	refreshTokenRejected := now.Add(-1 * time.Hour)

	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceID,
		EncryptedAccessToken:  EncryptedToken(serviceID.String(), "fully-expired-access-token"),
		EncryptedRefreshToken: EncryptedToken(serviceID.String(), "fully-expired-refresh-token"),
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  &accessTokenExpired,
		RefreshRejectedAt:     &refreshTokenRejected,
		Scope:                 []string{"read", "write"},
		EncryptionContext: storage.EncryptionContext{
			ServiceID: serviceID,
		},
		InitiatedAt: now.Add(-7 * 24 * time.Hour),
		CreatedAt:   now.Add(-7 * 24 * time.Hour),
		UpdatedAt:   now.Add(-1 * time.Hour),
	}
}

// SessionForService returns a generic active session for the given principal and service.
func SessionForService(principal string, serviceID id.ServiceID) *storage.UserSession {
	now := time.Now()
	accessTokenExpires := now.Add(1 * time.Hour)

	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceID,
		EncryptedAccessToken:  EncryptedToken(serviceID.String(), "token-"+serviceID.String()),
		EncryptedRefreshToken: EncryptedToken(serviceID.String(), "refresh-"+serviceID.String()),
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  &accessTokenExpires,
		Scope:                 []string{"read", "write"},
		EncryptionContext: storage.EncryptionContext{
			ServiceID: serviceID,
		},
		InitiatedAt: now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// SessionForServiceWithScopes returns an active session for the given principal, service, and
// explicit scope list. Use this when the session must satisfy specific scope requirements.
func SessionForServiceWithScopes(principal string, serviceID id.ServiceID, scopes []string) *storage.UserSession {
	s := SessionForService(principal, serviceID)
	s.Scope = scopes
	return s
}

// SessionWithoutRefreshToken returns an active session that does NOT have a refresh token.
func SessionWithoutRefreshToken(principal string, serviceID id.ServiceID) *storage.UserSession {
	now := time.Now()
	accessTokenExpires := now.Add(1 * time.Hour)

	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		Principal:             id.Principal(principal),
		ServiceID:             serviceID,
		EncryptedAccessToken:  EncryptedToken(serviceID.String(), "access-token-only"),
		EncryptedRefreshToken: nil,
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  &accessTokenExpires,
		Scope:                 []string{"read"},
		EncryptionContext: storage.EncryptionContext{
			ServiceID: serviceID,
		},
		InitiatedAt: now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// ExpiredAccessWithRefresh returns a session whose access token expired while its stored
// refresh token is still considered refreshable, so usability depends on the provider refresh.
func ExpiredAccessWithRefresh(principal string, serviceID id.ServiceID, scopes []string) *storage.UserSession {
	session := SessionForServiceWithScopes(principal, serviceID, scopes)
	expired := time.Now().Add(-time.Minute)
	session.AccessTokenExpiresAt = &expired
	return session
}

// RejectedRefreshSession returns a session carrying the persisted provider-rejection marker:
// expired access and an observed refresh rejection.
func RejectedRefreshSession(principal string, serviceID id.ServiceID, scopes []string) *storage.UserSession {
	session := ExpiredAccessWithRefresh(principal, serviceID, scopes)
	rejectedAt := time.Now().Add(-time.Second)
	session.RefreshRejectedAt = &rejectedAt
	return session
}
