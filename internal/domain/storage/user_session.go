package storage

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// SessionExpiryCursor locates the last (expiry, ID) pair returned by a sweep page.
// A zero ID starts the scan; the expiry may be the zero time.
type SessionExpiryCursor struct {
	AccessTokenExpiresAt time.Time
	ID                   id.SessionID
}

// SessionSweepSelection fixes which sessions one admin sweep evaluates.
//
// A session is selected when its access token expires at or before Threshold. A session whose
// stored access token lived shorter than Lookahead (from UpdatedAt, the time of its last token
// write, to its expiry) expires inside every run's window, so every run would refresh it again.
// Such a session is selected only when its last token write is at least its
// keep-alive interval before Now. That interval lies between half of KeepAlive and KeepAlive,
// fixed by the last byte of the session ID, so sessions refreshed in the same run come due in
// different runs.
type SessionSweepSelection struct {
	Now       time.Time
	Threshold time.Time
	Lookahead time.Duration
	KeepAlive time.Duration
}

// Includes reports whether the sweep evaluates session.
func (s SessionSweepSelection) Includes(session *UserSession) bool {
	if !session.AccessTokenExpiresBy(s.Threshold) {
		return false
	}
	if session.AccessTokenExpiresAt.Sub(session.UpdatedAt) >= s.Lookahead {
		return true
	}
	return !session.UpdatedAt.After(s.Now.Add(-s.KeepAliveFor(session.ID)))
}

// KeepAliveFor returns the keep-alive interval of one session: KeepAlive less KeepAlive*b/512,
// where b is the last byte of the session ID, in whole microseconds. The PostgreSQL adapter
// computes the same value.
func (s SessionSweepSelection) KeepAliveFor(sessionID id.SessionID) time.Duration {
	keepAlive := s.KeepAlive.Microseconds()
	return time.Duration(keepAlive-keepAlive*int64(sessionID[15])/512) * time.Microsecond
}

// AccessExpiryClass places a session's access-token expiry relative to a threshold.
type AccessExpiryClass string

const (
	// AccessExpiryUnknown means no access-token expiry is recorded.
	AccessExpiryUnknown AccessExpiryClass = "unknown"
	// AccessExpiryAfterThreshold means the expiry is strictly after the threshold.
	AccessExpiryAfterThreshold AccessExpiryClass = "after_threshold"
	// AccessExpiryDue means the expiry is after now and at or before the threshold (inclusive, same as AccessTokenExpiresBy).
	AccessExpiryDue AccessExpiryClass = "due"
	// AccessExpiryExpired means the expiry is at or before now (the session's access token is no longer usable).
	AccessExpiryExpired AccessExpiryClass = "expired"
)

// SessionExpiryGroup counts stored sessions of one service sharing an access-expiry class and
// refresh usability. Each (ServiceID, AccessExpiry, RefreshUsable) appears at most once per result.
type SessionExpiryGroup struct {
	ServiceID    id.ServiceID
	AccessExpiry AccessExpiryClass
	// RefreshUsable means a refresh token is present and the provider has not rejected it (same as CanRefresh).
	RefreshUsable bool
	// Count is the number of sessions in this group, > 0.
	Count int
}

// UserSession represents an authenticated OAuth2 session between a user and a third-party service.
// This is an aggregate root - it owns the encrypted tokens and manages session lifecycle.
// One session per (principal_kind, principal, service_id), enforced by database unique constraint.
type UserSession struct {
	ID               id.SessionID `json:"id" db:"id"`
	Principal        id.Principal `json:"principal" db:"principal"`
	ServiceID        id.ServiceID `json:"service_id" db:"service_id"`
	CallbackID       string       `json:"-" db:"callback_id"`
	UpstreamClientID *id.ClientID `json:"-" db:"upstream_client_id"`
	// ExpectedIssuerURI binds a discovered callback to the issuer that initiated it.
	// Repositories check this value before storage; they do not persist it.
	ExpectedIssuerURI string `json:"-" db:"-"`
	// ExpectedResource is the discovered audience sealed in the callback state.
	// Repositories check it before insert or upsert; they do not persist it.
	ExpectedResource string `json:"-" db:"-"`

	// EncryptedAccessToken contains the OAuth2 access token ENCRYPTED by OAuth2SessionService
	// using envelope encryption with service_id as Additional Authenticated Data (AAD).
	//
	// IMPORTANT: This field contains encrypted bytes that MUST be decrypted by OAuth2SessionService
	// using DecryptAccessToken(). Storage adapters treat this as opaque binary data and MUST NOT
	// attempt to decrypt or re-encrypt this field.
	//
	// Encryption/Decryption Lifecycle:
	// - Encryption: OAuth2SessionService.storeSession() encrypts plaintext token → UserSession
	// - Storage: Repository stores encrypted bytes as BYTEA (opaque)
	// - Retrieval: Repository returns encrypted bytes on Get()
	// - Decryption: OAuth2SessionService.DecryptAccessToken() decrypts bytes → plaintext
	EncryptedAccessToken []byte `json:"-" db:"encrypted_access_token"`

	// EncryptedRefreshToken contains the OAuth2 refresh token ENCRYPTED by OAuth2SessionService.
	// See EncryptedAccessToken for encryption lifecycle details.
	EncryptedRefreshToken []byte `json:"-" db:"encrypted_refresh_token"`

	TokenType            string     `json:"token_type" db:"token_type"`
	AccessTokenExpiresAt *time.Time `json:"access_token_expires_at,omitempty" db:"access_token_expires_at"`
	// RefreshRejectedAt records when the provider terminally rejected the stored refresh token
	// (HTTP 4xx invalid_grant). Nil means no rejection has been observed; it does not prove validity.
	// The broker cannot predict a refresh token's lifetime, so the legacy refresh_token_expires_at
	// column holds only this observation and is never exposed as an expiry.
	RefreshRejectedAt *time.Time        `json:"-" db:"refresh_token_expires_at"`
	Scope             []string          `json:"scope" db:"scope"`
	EncryptionContext EncryptionContext `json:"encryption_context" db:"encryption_context"`
	InitiatedAt       time.Time         `json:"initiated_at" db:"initiated_at"`
	CreatedAt         time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at" db:"updated_at"`

	PrincipalKind id.PrincipalKind `json:"-" db:"principal_kind"`

	// ServiceAccountID, ServiceAccountVersion and RequestedScopes are set on every agent-kind
	// session (a Service Account Session) and nil on every human session: the account and
	// account version the token came from, and the effective scopes it was obtained for.
	// RequestedScopes is non-nil, possibly empty, on an agent-kind session.
	ServiceAccountID      *id.ServiceAccountID `json:"-" db:"service_account_id"`
	ServiceAccountVersion *int64               `json:"-" db:"service_account_version"`
	RequestedScopes       []string             `json:"-" db:"requested_scopes"`
	// ClientIdentityEpoch is the service's Client Identity Epoch when the session was established.
	ClientIdentityEpoch int64 `json:"-" db:"client_identity_epoch"`
	// ClientIDInvalidatedAt records when the broker read a different client ID from the service's
	// credential file at use. Only a new callback generation clears it.
	ClientIDInvalidatedAt *time.Time `json:"-" db:"client_id_invalidated_at"`
	// ClientIdentitySuperseded is the derived rule ClientIdentitySuperseded as the repository read
	// it. It is never persisted.
	ClientIdentitySuperseded bool `json:"-" db:"-"`
	// LockedService is the service state that the post-lock read of WithLockedSession saw; nil on
	// every other read. It is never persisted.
	LockedService *LockedServiceState `json:"-" db:"-"`
}

// LockedServiceState is the part of a service that a file-detected client-ID comparison is
// bound to.
type LockedServiceState struct {
	Version          int64
	CredentialSource model.CredentialSource
	CanonicalID      *string
}

// ServiceClientIdentity is the part of a service that decides whether a session is superseded.
type ServiceClientIdentity struct {
	CredentialSource model.CredentialSource
	ClientID         id.ClientID
}

// ClientIdentitySuperseded reports whether a session's Established Client ID is no longer
// current for its service. changes holds the service's history rows with Epoch > sessionEpoch.
// The PostgreSQL adapter projects the same rule into SQL.
func ClientIdentitySuperseded(established *id.ClientID, sessionEpoch int64, service ServiceClientIdentity, changes []model.ClientIdentityChange) bool {
	if service.CredentialSource == model.CredentialSourceStored && established != nil && *established != service.ClientID {
		return true
	}
	for _, change := range changes {
		if change.Epoch > sessionEpoch && (established == nil || change.ClientID != *established) {
			return true
		}
	}
	return false
}

// EncryptionContext holds metadata for token encryption/decryption.
// This is stored in JSONB and included as AAD (Additional Authenticated Data).
// Simplified to service_id-only for performance optimization (ADR 008).
type EncryptionContext struct {
	ServiceID id.ServiceID `json:"service_id"` // OAuth service identifier
}

// Value implements driver.Valuer for EncryptionContext (JSONB serialization).
func (ec EncryptionContext) Value() (driver.Value, error) {
	return json.Marshal(ec)
}

// Scan implements sql.Scanner for EncryptionContext (JSONB deserialization).
func (ec *EncryptionContext) Scan(value any) error {
	if value == nil {
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("invalid type for EncryptionContext")
	}
	return json.Unmarshal(bytes, ec)
}

// Validate performs domain validation on UserSession.
func (s *UserSession) Validate() error {
	if s.ID.IsZero() {
		return errors.New("session ID cannot be empty")
	}
	if s.Principal.IsZero() {
		return errors.New("principal is required")
	}
	if len(s.Principal.String()) > 200 {
		return errors.New("principal exceeds 200 characters")
	}
	if s.ServiceID.IsZero() {
		return errors.New("service_id is required")
	}
	if err := s.PrincipalKind.Validate(); err != nil {
		return err
	}
	if s.PrincipalKind == id.PrincipalKindAgent {
		owner, err := id.ParseAgentID(s.Principal.String())
		if err != nil || owner.IsZero() || owner.String() != s.Principal.String() {
			return errors.New("principal must be a canonical agent UUID")
		}
	}
	if s.UpstreamClientID != nil && s.UpstreamClientID.IsZero() {
		return errors.New("upstream client ID cannot be empty")
	}
	if len(s.EncryptedAccessToken) == 0 {
		return errors.New("encrypted access token is required")
	}
	if s.TokenType == "" {
		return errors.New("token_type is required")
	}
	return s.validateServiceAccountSource()
}

// validateServiceAccountSource requires the source account, its version and the requested
// scopes on every agent-kind session and forbids them on every human session. An agent-kind
// session never carries a refresh token.
func (s *UserSession) validateServiceAccountSource() error {
	if s.PrincipalKind == id.PrincipalKindAgent {
		if s.ServiceAccountID == nil || s.ServiceAccountID.IsZero() || s.ServiceAccountVersion == nil ||
			*s.ServiceAccountVersion < 1 || s.RequestedScopes == nil {
			return errors.New("agent session requires its service-account source: account, version and requested scopes")
		}
		if len(s.EncryptedRefreshToken) > 0 {
			return errors.New("agent session cannot carry a refresh token")
		}
		return nil
	}
	if s.ServiceAccountID != nil || s.ServiceAccountVersion != nil || s.RequestedScopes != nil {
		return errors.New("human session cannot carry a service-account source")
	}
	return nil
}

// Reusable reports whether a Service Account Session may serve a request that checked the given
// account, account version and effective scopes: it came from that account at that version, was
// obtained for the same scopes as a set, and its token has not expired at now. A human session
// is never reusable this way.
func (s *UserSession) Reusable(accountID id.ServiceAccountID, accountVersion int64, effectiveScopes []string, now time.Time) bool {
	if s.PrincipalKind != id.PrincipalKindAgent || s.ServiceAccountID == nil || s.ServiceAccountVersion == nil {
		return false
	}
	if *s.ServiceAccountID != accountID || *s.ServiceAccountVersion != accountVersion {
		return false
	}
	if !sameScopeSet(s.RequestedScopes, effectiveScopes) {
		return false
	}
	return s.AccessTokenExpiresAt == nil || now.Before(*s.AccessTokenExpiresAt)
}

func sameScopeSet(a, b []string) bool {
	set := make(map[string]struct{}, len(a))
	for _, scope := range a {
		set[scope] = struct{}{}
	}
	other := make(map[string]struct{}, len(b))
	for _, scope := range b {
		if _, ok := set[scope]; !ok {
			return false
		}
		other[scope] = struct{}{}
	}
	return len(set) == len(other)
}

// RefreshRejected reports an observed terminal provider rejection of the stored refresh token.
func (s *UserSession) RefreshRejected() bool {
	return s.RefreshRejectedAt != nil
}

// ClientIDInvalidated reports that the session's Established Client ID is no longer current,
// derived from the service's client-identity history or recorded at use.
func (s *UserSession) ClientIDInvalidated() bool {
	return s.ClientIdentitySuperseded || s.ClientIDInvalidatedAt != nil
}

// RequiresReauthentication reports that the broker cannot obtain another access token for this
// session: the client ID was invalidated, the provider rejected the refresh token, or the access
// token expired and no refresh token is stored. A still-valid access token does not override a
// recorded rejection or an invalidation.
func (s *UserSession) RequiresReauthentication() bool {
	return RequiresReauthentication(s.AccessTokenExpiresAt, s.RefreshRejected(), s.ClientIDInvalidated(), len(s.EncryptedRefreshToken) > 0)
}

// RequiresReauthentication also evaluates metadata projections without loading encrypted token blobs.
func RequiresReauthentication(accessExpiry *time.Time, refreshRejected, clientIDInvalidated, hasRefreshToken bool) bool {
	if refreshRejected || clientIDInvalidated {
		return true
	}
	accessExpired := accessExpiry != nil && !accessExpiry.After(time.Now())
	return accessExpired && !hasRefreshToken
}

// HasValidAccessToken returns true if access token has not expired.
func (s *UserSession) HasValidAccessToken() bool {
	if s.AccessTokenExpiresAt == nil {
		return true // No expiration set
	}
	return time.Now().Before(*s.AccessTokenExpiresAt)
}

// AccessTokenExpiresBy reports whether the access token expires at or before t.
// A session without an access-token expiry is never due for refresh.
func (s *UserSession) AccessTokenExpiresBy(t time.Time) bool {
	return s.AccessTokenExpiresAt != nil && !s.AccessTokenExpiresAt.After(t)
}

// CanRefresh reports a stored refresh token that the provider has not rejected, on a session
// whose client ID is still current.
func (s *UserSession) CanRefresh() bool {
	return len(s.EncryptedRefreshToken) > 0 && !s.RefreshRejected() && !s.ClientIDInvalidated()
}

// UserSessionSummary is a read model for displaying session information.
// Includes computed fields like dependent agent count.
type UserSessionSummary struct {
	ID                       id.SessionID `json:"id"`
	ServiceID                id.ServiceID `json:"service_id"`
	ServiceDisplayName       string       `json:"service_display_name"`
	ServiceIconSVG           *string      `json:"service_icon_svg,omitempty"`
	TokenType                string       `json:"token_type"`
	Scope                    []string     `json:"scope"`
	InitiatedAt              time.Time    `json:"initiated_at"`
	RequiresReauthentication bool         `json:"requires_reauthentication"`
	// IsExpired is a deprecated alias of RequiresReauthentication kept for existing API consumers.
	IsExpired           bool `json:"is_expired"`
	AccessTokenExpired  bool `json:"access_token_expired"`
	HasRefreshToken     bool `json:"has_refresh_token"`
	DependentAgentCount int  `json:"dependent_agent_count"`
	IsEncrypted         bool `json:"is_encrypted"` // Always true
}

// SetRequiresReauthentication sets the flag together with its deprecated alias.
func (s *UserSessionSummary) SetRequiresReauthentication(required bool) {
	s.RequiresReauthentication = required
	s.IsExpired = required
}

// UserSessionDetails is the session-detail read model: the summary plus ownership and lifecycle
// metadata. It exposes neither token material nor the rejection timestamp.
type UserSessionDetails struct {
	*UserSessionSummary
	Principal            id.Principal      `json:"principal"`
	AccessTokenExpiresAt *time.Time        `json:"access_token_expires_at,omitempty"`
	EncryptionContext    EncryptionContext `json:"encryption_context"`
	CreatedAt            time.Time         `json:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at"`
}

// NewUserSessionSummary creates a summary from a UserSession.
func NewUserSessionSummary(session *UserSession, serviceDisplayName string, agentCount int) *UserSessionSummary {
	summary := &UserSessionSummary{
		ID:                  session.ID,
		ServiceID:           session.ServiceID,
		ServiceDisplayName:  serviceDisplayName,
		TokenType:           session.TokenType,
		Scope:               session.Scope,
		InitiatedAt:         session.InitiatedAt,
		AccessTokenExpired:  !session.HasValidAccessToken(),
		HasRefreshToken:     len(session.EncryptedRefreshToken) > 0,
		DependentAgentCount: agentCount,
		IsEncrypted:         true,
	}
	summary.SetRequiresReauthentication(session.RequiresReauthentication())
	return summary
}

// NewUserSessionDetails creates the detail read model from a UserSession.
func NewUserSessionDetails(session *UserSession, serviceDisplayName string, agentCount int) *UserSessionDetails {
	return &UserSessionDetails{
		UserSessionSummary:   NewUserSessionSummary(session, serviceDisplayName, agentCount),
		Principal:            session.Principal,
		AccessTokenExpiresAt: session.AccessTokenExpiresAt,
		EncryptionContext:    session.EncryptionContext,
		CreatedAt:            session.CreatedAt,
		UpdatedAt:            session.UpdatedAt,
	}
}
