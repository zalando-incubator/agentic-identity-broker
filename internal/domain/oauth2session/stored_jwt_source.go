package oauth2session

import (
	"fmt"
	"slices"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// storedJWTToken returns a stored signed_jwt credential unchanged, with the expiry the JWT stated
// when it was stored and the ceiling as the scopes carried. It verifies, signs, calls and narrows
// nothing.
func storedJWTToken(account *model.ServiceAccount, credential *model.StoredSignedJWT) (*ServiceAccountToken, error) {
	if credential.Use != model.CredentialUseAccessToken {
		return nil, fmt.Errorf("%w: unsupported credential document", ErrServiceAccountDecryption)
	}
	var expiresAt = account.CredentialExpiresAt
	if expiresAt != nil {
		expiry := *expiresAt
		expiresAt = &expiry
	}
	return &ServiceAccountToken{
		AccessToken: credential.JWT,
		TokenType:   "Bearer",
		ExpiresAt:   expiresAt,
		Scopes:      slices.Clone(account.Scopes),
	}, nil
}
