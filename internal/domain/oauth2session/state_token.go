package oauth2session

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// OAuth2StateTokenClaims contains the claims embedded in a JWE state token.
// These claims bind the OAuth2 callback to the initiating request.
type OAuth2StateTokenClaims struct {
	// Principal is the authenticated user who initiated the OAuth2 flow.
	// Must match the principal at callback time (CSRF protection).
	Principal id.Principal `json:"principal"`

	// PKCEVerifier is the PKCE code verifier for token exchange.
	// Base64url-encoded, 32-128 bytes per RFC 7636.
	PKCEVerifier string `json:"pkce_verifier"`

	// ServiceID is the third-party service being authorized.
	// Must match the serviceId path parameter at callback.
	ServiceID id.ServiceID `json:"service_id"`

	// IssuerURI binds a discovery-backed flow to the selected authorization server.
	// Manual and direct-metadata flows leave it empty.
	IssuerURI string `json:"issuer_uri,omitempty"`

	// Resource binds discovered state to the effective token audience.
	Resource string `json:"resource,omitempty"`

	// UpstreamClientID binds eligible callbacks to their initiating client identity.
	// Nil denotes a legacy context, not permission to infer the current identity.
	UpstreamClientID *id.ClientID `json:"upstream_client_id,omitempty"`

	// UpstreamClientIDHash binds the callbacks of the other service kinds to the unpadded
	// base64url SHA-256 digest of their initiating client ID. Its fixed size keeps long public
	// client IDs within the state size limit.
	UpstreamClientIDHash string `json:"upstream_client_id_hash,omitempty"`

	// RedirectURI is where to redirect after flow completes.
	// Must be same-origin with the authorize request.
	RedirectURI string `json:"redirect_uri"`

	// ConsentStateID is the optional current-tab selection reference.
	ConsentStateID string `json:"consent_state_id,omitempty"`

	// SessionID and SessionCallbackID identify the connection observed at authorization.
	SessionID         id.SessionID `json:"session_id,omitempty"`
	SessionCallbackID string       `json:"session_callback_id,omitempty"`

	// IssuedAt is when the token was created.
	IssuedAt time.Time `json:"iat"`

	// ExpiresAt is when the token expires (TTL: 10 min default).
	ExpiresAt time.Time `json:"exp"`
}

// Validate checks that all required claims are present.
func (c *OAuth2StateTokenClaims) Validate() error {
	if c.Principal.IsZero() {
		return errors.New("principal is required")
	}
	if c.PKCEVerifier == "" {
		return errors.New("pkce_verifier is required")
	}
	if c.ServiceID.IsZero() {
		return errors.New("service_id is required")
	}
	if (c.IssuerURI == "") != (c.Resource == "") {
		return errors.New("issuer_uri and resource must be provided together")
	}
	if c.UpstreamClientID != nil && c.UpstreamClientID.IsZero() {
		return model.NewCredentialSourceError(model.CredentialSourceReasonIdentityMissing)
	}
	if c.UpstreamClientID != nil && c.UpstreamClientIDHash != "" {
		return errors.New("upstream_client_id and upstream_client_id_hash are mutually exclusive")
	}
	if c.RedirectURI == "" {
		return errors.New("redirect_uri is required")
	}
	if c.ConsentStateID != "" {
		if _, err := uuid.Parse(c.ConsentStateID); err != nil {
			return errors.New("consent_state_id must be a UUID")
		}
	}
	if c.IssuedAt.IsZero() {
		return errors.New("iat is required")
	}
	if c.ExpiresAt.IsZero() {
		return errors.New("exp is required")
	}
	return nil
}

// IsExpired returns true if the token has expired.
func (c *OAuth2StateTokenClaims) IsExpired() bool {
	return time.Now().After(c.ExpiresAt)
}
