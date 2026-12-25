package oauth2session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// JWTBearerSource is the TokenSource of jwt_bearer accounts. It decrypts the credential document
// under the owning service's context and obtains the token as the document's format states.
type JWTBearerSource struct {
	encryptor ports.EncryptionPort
	client    *http.Client
	now       func() time.Time
}

var _ TokenSource = (*JWTBearerSource)(nil)

// NewJWTBearerSource creates the source of jwt_bearer accounts. client must not follow redirects.
func NewJWTBearerSource(encryptor ports.EncryptionPort, client *http.Client, now func() time.Time) (*JWTBearerSource, error) {
	if encryptor == nil || client == nil || now == nil {
		return nil, errors.New("oauth2session.NewJWTBearerSource: every dependency is required")
	}
	return &JWTBearerSource{encryptor: encryptor, client: client, now: now}, nil
}

// Token obtains a token with the account's credential. Errors never quote the credential.
func (s *JWTBearerSource) Token(ctx context.Context, account *model.ServiceAccount, _ []string) (*ServiceAccountToken, error) {
	if account.Kind != model.ServiceAccountKindJWTBearer {
		return nil, ErrServiceAccountKindUnsupported
	}
	document, err := decryptServiceAccountCredential(ctx, s.encryptor, account)
	if err != nil {
		return nil, err
	}
	switch document.Format {
	case model.CredentialFormatSignedJWT:
		return storedJWTToken(account, document.SignedJWT)
	default:
		return nil, errUndecodableCredential
	}
}

// errUndecodableCredential refuses a decrypted document that is not a usable credential of its account.
var errUndecodableCredential = fmt.Errorf("%w: unsupported credential document", ErrServiceAccountDecryption)

// decryptServiceAccountCredential decrypts and decodes the account's credential document. The
// decrypted bytes are cleared before it returns.
func decryptServiceAccountCredential(ctx context.Context, encryptor ports.EncryptionPort, account *model.ServiceAccount) (*model.ServiceAccountCredentialDocument, error) {
	ciphertext, err := account.Credential.GetCiphertext()
	if err != nil {
		return nil, fmt.Errorf("%w: credential is not encrypted", ErrServiceAccountDecryption)
	}
	plaintext, err := encryptor.Decrypt(ctx, ciphertext, domainencryption.NewServiceBranchKeySubject(account.ServiceID).EncryptionContext())
	if err != nil {
		return nil, fmt.Errorf("%w: decryption failed", ErrServiceAccountDecryption)
	}
	document, err := model.DecodeServiceAccountCredential(plaintext)
	clear(plaintext)
	if err != nil {
		return nil, errUndecodableCredential
	}
	return document, nil
}
