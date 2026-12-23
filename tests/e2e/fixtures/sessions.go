package fixtures

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// SessionSQLExecutor permits seeding through a test database or transaction.
type SessionSQLExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// SeedAgentKindSession inserts only an agent-kind session (a Service Account Session) with its
// source account, account version and requested scopes and no refresh token; production
// constraints remain enabled.
func SeedAgentKindSession(ctx context.Context, db SessionSQLExecutor, owner id.AgentID, session *storage.UserSession) error {
	if owner.IsZero() || session == nil || session.Principal.String() != owner.String() {
		return fmt.Errorf("agent session principal must equal its canonical Agent owner UUID")
	}
	agentSession := *session
	agentSession.PrincipalKind = id.PrincipalKindAgent
	if err := agentSession.Validate(); err != nil {
		return err
	}
	if session.EncryptionContext.ServiceID != session.ServiceID {
		return fmt.Errorf("agent session encryption context must name its service")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO user_sessions (
  id, principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token,
  token_type, access_token_expires_at, refresh_token_expires_at, scope, encryption_context,
  initiated_at, created_at, updated_at, callback_id, upstream_client_id,
  service_account_id, service_account_version, requested_scopes
 ) VALUES ($1, 'agent', $2, $3, $4, NULL, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		session.ID, owner.String(), session.ServiceID, session.EncryptedAccessToken,
		session.TokenType, session.AccessTokenExpiresAt, session.RefreshRejectedAt, pq.Array(session.Scope), session.EncryptionContext,
		session.InitiatedAt, session.CreatedAt, session.UpdatedAt, session.CallbackID, session.UpstreamClientID,
		session.ServiceAccountID, session.ServiceAccountVersion, pq.Array(session.RequestedScopes))
	return err
}

// GitHubSessionForPrincipal returns a fixture for an active GitHub OAuth2 session.
func GitHubSessionForPrincipal(principal string) *storage.UserSession {
	now := time.Now()
	accessTokenExpires := now.Add(1 * time.Hour)
	ghServiceID := id.MustParseServiceID("a0000000-0000-0000-0000-000000000001")

	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		PrincipalKind:         id.PrincipalKindHuman,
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
		PrincipalKind:         id.PrincipalKindHuman,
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
		PrincipalKind:         id.PrincipalKindHuman,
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
		PrincipalKind:         id.PrincipalKindHuman,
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
		PrincipalKind:         id.PrincipalKindHuman,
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
