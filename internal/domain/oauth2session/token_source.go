package oauth2session

import (
	"context"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// TokenSource obtains a token for a service account of one kind. Sources are registered by
// model.ServiceAccountKind; later kinds (#474–#476) implement the same interface.
type TokenSource interface {
	// Token obtains an access token for the account and the effective scopes.
	Token(ctx context.Context, account *model.ServiceAccount, scopes []string) (*ServiceAccountToken, error)
}

// ServiceAccountToken is the result of a TokenSource.
type ServiceAccountToken struct {
	// AccessToken holds the plaintext token.
	AccessToken model.Secret
	TokenType   string
	// ExpiresAt is nil when the token states no expiry.
	ExpiresAt *time.Time
	// Scopes are the scopes the token carries, as the source reports them.
	Scopes []string
}
