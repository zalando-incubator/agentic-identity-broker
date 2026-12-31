package oauth2session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const jwtBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer" // #nosec G101 -- RFC 7523 grant type URI, not a credential.

// JWTBearerSource is the TokenSource of jwt_bearer accounts. A stored JWT is returned as it is.
// With a stored key the source signs one assertion per request and presents it at the token
// endpoint of the credential (RFC 7523 section 2.1).
type JWTBearerSource struct {
	encryptor     ports.EncryptionPort
	client        *http.Client
	allowInsecure bool
	now           func() time.Time
}

var _ TokenSource = (*JWTBearerSource)(nil)

var errCredentialTokenEndpointUnusable = errors.New("credential has no usable token endpoint")

// NewJWTBearerSource creates the source of jwt_bearer accounts. client must not follow redirects.
// allowInsecureTokenEndpoints accepts an HTTP token endpoint on a host other than loopback.
func NewJWTBearerSource(encryptor ports.EncryptionPort, client *http.Client, allowInsecureTokenEndpoints bool, now func() time.Time) (*JWTBearerSource, error) {
	if encryptor == nil || client == nil || now == nil {
		return nil, errors.New("oauth2session.NewJWTBearerSource: every dependency is required")
	}
	return &JWTBearerSource{encryptor: encryptor, client: client, allowInsecure: allowInsecureTokenEndpoints, now: now}, nil
}

// Token obtains a token with the account's credential. Errors never quote the credential.
func (s *JWTBearerSource) Token(ctx context.Context, account *model.ServiceAccount, scopes []string) (*ServiceAccountToken, error) {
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
	case model.CredentialFormatPrivateKey:
		return s.privateKeyToken(ctx, document.PrivateKey, scopes)
	case model.CredentialFormatGoogleServiceAccountJSON:
		return s.googleToken(ctx, document.GoogleKeyFile, scopes)
	default:
		return nil, errUndecodableCredential
	}
}

func (s *JWTBearerSource) privateKeyToken(ctx context.Context, credential *model.StoredPrivateKey, scopes []string) (*ServiceAccountToken, error) {
	key, err := newAssertionKey(credential.PrivateKeyPEM, credential.KeyID)
	if err != nil {
		return nil, err
	}
	return s.present(ctx, credential.TokenEndpoint, scopes, true, func() (string, error) {
		return key.sign(assertionClaims{issuer: credential.Issuer, subject: credential.Subject, audience: credential.Audience, audienceString: true}, s.now())
	})
}

// googleToken states the scopes in the assertion and no subject: the token is for the service
// account itself, never for a user.
func (s *JWTBearerSource) googleToken(ctx context.Context, credential *model.StoredGoogleKeyFile, scopes []string) (*ServiceAccountToken, error) {
	text, err := credential.JSON.GetPlaintext()
	if err != nil {
		return nil, errUndecodableCredential
	}
	file, err := model.ParseGoogleServiceAccountKey(text)
	if err != nil {
		return nil, errUndecodableCredential
	}
	key, err := newAssertionKey(model.NewPlaintextSecret(string(file.PrivateKey)), file.PrivateKeyID)
	if err != nil {
		return nil, err
	}
	if key.algorithm != model.AlgorithmRS256 {
		return nil, errUndecodableCredential
	}
	return s.present(ctx, file.TokenURI, scopes, false, func() (string, error) {
		return key.sign(assertionClaims{issuer: file.ClientEmail, audience: file.TokenURI, scope: strings.Join(sortedUnique(scopes), " "), audienceString: true}, s.now())
	})
}

// present sends the assertion that the function returns. The request does not depend on how the
// assertion is produced. The endpoint passes the URL rule again before every request, because the
// setting that admitted a plain HTTP endpoint on the write may be off now.
func (s *JWTBearerSource) present(ctx context.Context, endpoint string, scopes []string, scopeParameter bool, assertion func() (string, error)) (*ServiceAccountToken, error) {
	if !model.IsAcceptableTokenEndpoint(endpoint, s.allowInsecure) {
		return nil, NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailConfiguration), errCredentialTokenEndpointUnusable)
	}
	value, err := assertion()
	if err != nil {
		return nil, err
	}
	return serviceAccountTokenRequest{
		client: s.client, endpoint: endpoint, form: url.Values{"grant_type": {jwtBearerGrantType}, "assertion": {value}},
		scopes: scopes, scopeParameter: scopeParameter, now: s.now,
	}.send(ctx)
}

// errUndecodableCredential refuses a decrypted document that is not a usable credential of its account.
var errUndecodableCredential = fmt.Errorf("%w: unsupported credential document", ErrServiceAccountDecryption)

// decryptServiceAccountCredential decrypts and decodes the account's credential document under the
// owning service's context, and clears the decrypted bytes. The summary's format selected the
// narrowing and the reuse rule, so a document of another format, or of the other kind, is refused.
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
	if err != nil || document.Format != account.Summary.Format || !account.Kind.AcceptsFormat(document.Format) {
		return nil, errUndecodableCredential
	}
	return document, nil
}
