package oauth2session

import (
	"crypto"
	"crypto/rand"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// assertionLifetime is the fixed lifetime of a signed assertion.
const assertionLifetime = 5 * time.Minute

// assertionKey signs the assertions of one service account.
type assertionKey struct {
	signer    crypto.Signer
	algorithm string
	keyID     string
}

// newAssertionKey parses a decrypted private key. A key that no longer passes the rules of the
// write makes the credential undecodable.
func newAssertionKey(privateKeyPEM model.Secret, keyID string) (assertionKey, error) {
	pemText, err := privateKeyPEM.GetPlaintext()
	if err != nil {
		return assertionKey{}, errUndecodableCredential
	}
	signer, algorithm, err := model.ParseServiceAccountPrivateKey(pemText)
	if err != nil {
		return assertionKey{}, errUndecodableCredential
	}
	return assertionKey{signer: signer, algorithm: algorithm, keyID: keyID}, nil
}

// assertionClaims are the claims that differ per credential format. Empty members are omitted.
type assertionClaims struct {
	issuer   string
	subject  string
	audience string
	scope    string
	// audienceString states aud as one string instead of a one-element array.
	audienceString bool
}

var errAssertionNotSigned = errors.New("assertion could not be signed")

// sign returns one assertion for one token request. It is a credential: never store, log or reuse
// it. A failure is reported as an unavailable provider with dependency signing.
func (k assertionKey) sign(claims assertionClaims, now time.Time) (string, error) {
	assertion, err := k.build(claims, now)
	if err != nil {
		return "", NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailProviderUnavailable).WithDependency(DependencySigning), errAssertionNotSigned)
	}
	return assertion, nil
}

func (k assertionKey) build(claims assertionClaims, now time.Time) (string, error) {
	var algorithm jwa.SignatureAlgorithm
	switch k.algorithm {
	case model.AlgorithmRS256:
		algorithm = jwa.RS256()
	case model.AlgorithmES256:
		algorithm = jwa.ES256()
	default:
		return "", errAssertionNotSigned
	}
	assertionID, err := uuid.NewRandomFromReader(rand.Reader)
	if err != nil {
		return "", err
	}
	builder := jwt.NewBuilder().
		Issuer(claims.issuer).
		Audience([]string{claims.audience}).
		IssuedAt(now).
		Expiration(now.Add(assertionLifetime)).
		JwtID(assertionID.String())
	if claims.subject != "" {
		builder = builder.Subject(claims.subject)
	}
	if claims.scope != "" {
		builder = builder.Claim("scope", claims.scope)
	}
	token, err := builder.Build()
	if err != nil {
		return "", err
	}
	if claims.audienceString {
		token.Options().Enable(jwt.FlattenAudience)
	}
	headers := jws.NewHeaders()
	if err := headers.Set(jws.KeyIDKey, k.keyID); err != nil {
		return "", err
	}
	if err := headers.Set(jws.TypeKey, "JWT"); err != nil {
		return "", err
	}
	signed, err := jwt.Sign(token, jwt.WithKey(algorithm, k.signer, jws.WithProtectedHeaders(headers)))
	if err != nil {
		return "", err
	}
	return string(signed), nil
}
