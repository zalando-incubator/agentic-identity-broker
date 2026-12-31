package oauth2session

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

// testAssertionKey is a generated key with its PEM form and algorithm.
type testAssertionKey struct {
	pem       string
	algorithm jwa.SignatureAlgorithm
	public    crypto.PublicKey
}

func newTestAssertionKey(t *testing.T, algorithm string) testAssertionKey {
	t.Helper()
	var private crypto.Signer
	var err error
	key := testAssertionKey{algorithm: jwa.ES256()}
	if algorithm == model.AlgorithmRS256 {
		key.algorithm = jwa.RS256()
		private, err = rsa.GenerateKey(rand.Reader, 2048)
	} else {
		private, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(private)
	require.NoError(t, err)
	key.pem = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	key.public = private.Public()
	return key
}

// verify checks the signature with the public key and returns the header and the claims.
func (k testAssertionKey) verify(t *testing.T, assertion string) (map[string]any, map[string]any) {
	t.Helper()
	payload, err := jws.Verify([]byte(assertion), jws.WithKey(k.algorithm, k.public))
	require.NoError(t, err)
	encoded, err := base64.RawURLEncoding.DecodeString(strings.Split(assertion, ".")[0])
	require.NoError(t, err)
	var header, claims map[string]any
	require.NoError(t, json.Unmarshal(encoded, &header))
	require.NoError(t, json.Unmarshal(payload, &claims))
	return header, claims
}

func TestAssertionKey_Sign(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 5, 0, time.UTC)
	for _, algorithm := range []string{model.AlgorithmRS256, model.AlgorithmES256} {
		t.Run(algorithm, func(t *testing.T) {
			generated := newTestAssertionKey(t, algorithm)
			key, err := newAssertionKey(model.NewPlaintextSecret(generated.pem), "2026-11")
			require.NoError(t, err)

			assertion, err := key.sign(assertionClaims{issuer: "iss", subject: "sub", audience: "https://idp.example.com/token", audienceString: true}, now)
			require.NoError(t, err)
			header, claims := generated.verify(t, assertion)
			assert.Equal(t, map[string]any{"alg": algorithm, "typ": "JWT", "kid": "2026-11"}, header)
			jti, ok := claims["jti"].(string)
			require.True(t, ok)
			_, err = uuid.Parse(jti)
			require.NoError(t, err)
			delete(claims, "jti")
			assert.Equal(t, map[string]any{"iss": "iss", "sub": "sub", "aud": "https://idp.example.com/token",
				"iat": float64(now.Unix()), "exp": float64(now.Unix() + 300)}, claims, "no nbf, no scope, aud as one string")

			second, err := key.sign(assertionClaims{issuer: "iss", audience: "aud", scope: "read write"}, now)
			require.NoError(t, err)
			_, claims = generated.verify(t, second)
			assert.NotEqual(t, jti, claims["jti"], "every assertion has its own jti")
			assert.Equal(t, []any{"aud"}, claims["aud"], "aud as a one-element array")
			assert.Equal(t, "read write", claims["scope"])
			assert.NotContains(t, claims, "sub")
		})
	}
}

type failingSigner struct{ crypto.Signer }

func (failingSigner) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) {
	return nil, errors.New("SENTINEL hardware failure")
}

func TestAssertionKey_SigningFailureNamesTheSigningDependency(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	for name, key := range map[string]assertionKey{
		"signer fails":      {signer: failingSigner{private}, algorithm: model.AlgorithmRS256, keyID: "k"},
		"unknown algorithm": {signer: private, algorithm: "none", keyID: "k"},
	} {
		t.Run(name, func(t *testing.T) {
			assertion, err := key.sign(assertionClaims{issuer: "iss", audience: "aud"}, time.Now())
			assert.Empty(t, assertion)
			var operationErr *OperationError
			require.ErrorAs(t, err, &operationErr)
			assert.Equal(t, OperationServiceAccountToken, operationErr.Metadata().Operation())
			assert.Equal(t, DetailProviderUnavailable, operationErr.Metadata().Detail())
			assert.Equal(t, DependencySigning, operationErr.Metadata().Dependency())
			assert.NotContains(t, errors.Unwrap(operationErr).Error(), "SENTINEL")
		})
	}
}

func TestNewAssertionKey_RefusesAnUnusableStoredKey(t *testing.T) {
	for _, secret := range []model.Secret{model.NewPlaintextSecret("no key"), model.NewPlaintextSecret(""), model.NewAbsentSecret()} {
		_, err := newAssertionKey(secret, "k")
		require.ErrorIs(t, err, ErrServiceAccountDecryption)
	}
}
