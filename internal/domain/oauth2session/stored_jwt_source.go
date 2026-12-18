package oauth2session

import (
	"context"
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// StoredJWTSource is the TokenSource of jwt_bearer accounts: it returns the stored JWT unchanged.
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

// Token returns the account's stored JWT.
func (s *StoredJWTSource) Token(context.Context, *model.ServiceAccount, []string) (*ServiceAccountToken, error) {
	return nil, errors.New("stored JWT source is not implemented")
}
