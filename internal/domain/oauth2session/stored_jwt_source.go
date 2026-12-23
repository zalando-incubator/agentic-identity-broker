package oauth2session

import (
	"context"
	"errors"
	"fmt"
	"slices"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// StoredJWTSource is the TokenSource of jwt_bearer accounts. It decrypts the stored credential
// under the owning service's context and returns the stored JWT unchanged, with the expiry the
// JWT stated when it was stored and the ceiling as the scopes carried. It verifies, signs, calls
// and narrows nothing.
type StoredJWTSource struct {
	encryptor ports.EncryptionPort
}

var _ TokenSource = (*StoredJWTSource)(nil)

// NewStoredJWTSource creates the stored-JWT source.
func NewStoredJWTSource(encryptor ports.EncryptionPort) (*StoredJWTSource, error) {
	if encryptor == nil {
		return nil, errors.New("oauth2session.NewStoredJWTSource: encryptor must not be nil")
	}
	return &StoredJWTSource{encryptor: encryptor}, nil
}

// Token returns the account's stored JWT. Errors never quote the credential.
func (s *StoredJWTSource) Token(ctx context.Context, account *model.ServiceAccount, _ []string) (*ServiceAccountToken, error) {
	if account.Kind != model.ServiceAccountKindJWTBearer {
		return nil, ErrServiceAccountKindUnsupported
	}
	ciphertext, err := account.Credential.GetCiphertext()
	if err != nil {
		return nil, fmt.Errorf("%w: credential is not encrypted", ErrServiceAccountDecryption)
	}
	document, err := s.encryptor.Decrypt(ctx, ciphertext, domainencryption.NewServiceBranchKeySubject(account.ServiceID).EncryptionContext())
	if err != nil {
		return nil, fmt.Errorf("%w: decryption failed", ErrServiceAccountDecryption)
	}
	credential, err := model.DecodeSignedJWTCredential(document)
	clear(document)
	if err != nil || credential.Use != model.CredentialUseAccessToken {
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
