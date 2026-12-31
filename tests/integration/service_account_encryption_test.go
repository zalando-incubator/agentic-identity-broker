package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	awsencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/aws"
	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type failingEncryption struct{}

func (failingEncryption) Encrypt(context.Context, []byte, map[string]string) ([]byte, error) {
	return nil, errors.New("encryption unavailable")
}

func (failingEncryption) Decrypt(context.Context, []byte, map[string]string) ([]byte, error) {
	return nil, errors.New("encryption unavailable")
}

type serviceAccountEncryptionRepo struct {
	ports.ServiceAccountRepository
	account *model.ServiceAccount
}

func (r *serviceAccountEncryptionRepo) Create(_ context.Context, account *model.ServiceAccount) error {
	account.Version = 1
	saved := *account
	r.account = &saved
	return nil
}

func (r *serviceAccountEncryptionRepo) Get(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
	if r.account == nil || r.account.ServiceID != serviceID || r.account.ID != accountID {
		return nil, ports.ErrNotFound
	}
	return r.account, nil
}

func serviceAccountEncryptionProviders(t *testing.T) (*inMemoryProviderRepo, id.ServiceID, id.ServiceID) {
	t.Helper()
	providers := newInMemoryProviderRepo()
	owner, other := id.NewServiceID(), id.NewServiceID()
	for _, serviceID := range []id.ServiceID{owner, other} {
		require.NoError(t, providers.Create(t.Context(), &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID}))
	}
	return providers, owner, other
}

func signedServiceAccountJWT(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signed, err := jws.Sign([]byte(`{"sub":"triage-bot","exp":`+strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)+`}`), jws.WithKey(jwa.ES256(), key))
	require.NoError(t, err)
	return string(signed)
}

func createRequest(jwt string) thirdparty.ServiceAccountCreate {
	return thirdparty.ServiceAccountCreate{
		CanonicalID: "platform-triage-bot", Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read"},
		Credential: &model.ServiceAccountCredentialInput{Format: model.CredentialFormatSignedJWT, JWT: model.NewPlaintextSecret(jwt)},
	}
}

// SR-001: a credential encrypted for one service does not decrypt under another service's context.
func TestServiceAccountCredentialIsBoundToItsService(t *testing.T) {
	ctx := context.Background()
	encryption, _, err := awsencryption.NewAWSEncryption("ASNFZ4mrze/+3LqYdlQyEAEjRWeJq83v/ty6mHZUMhA=", "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	providers, owner, other := serviceAccountEncryptionProviders(t)
	accounts := &serviceAccountEncryptionRepo{}
	service := thirdparty.NewServiceAccountService(accounts, encryption, providers, thirdparty.NoServiceAccountLinks{}, time.Now, slog.New(slog.DiscardHandler))
	jwt := signedServiceAccountJWT(t)

	view, err := service.Create(ctx, "ops-admin@example.com", owner, createRequest(jwt))
	require.NoError(t, err)

	stored, err := accounts.Get(ctx, owner, view.Account.ID)
	require.NoError(t, err)
	ciphertext, err := stored.Credential.GetCiphertext()
	require.NoError(t, err)
	assert.NotContains(t, string(ciphertext), jwt)

	plaintext, err := encryption.Decrypt(ctx, ciphertext, domainencryption.NewServiceBranchKeySubject(owner).EncryptionContext())
	require.NoError(t, err)
	assert.Contains(t, string(plaintext), jwt)

	_, err = encryption.Decrypt(ctx, ciphertext, domainencryption.NewServiceBranchKeySubject(other).EncryptionContext())
	require.Error(t, err, "another service's context must not decrypt the credential")
}

// SR-002: without encryption nothing is stored; there is no plaintext fallback.
func TestServiceAccountCreateWithFailingEncryptionStoresNothing(t *testing.T) {
	ctx := context.Background()
	providers, owner, _ := serviceAccountEncryptionProviders(t)
	accounts := &serviceAccountEncryptionRepo{}
	service := thirdparty.NewServiceAccountService(accounts, failingEncryption{}, providers, thirdparty.NoServiceAccountLinks{}, time.Now, slog.New(slog.DiscardHandler))

	_, err := service.Create(ctx, "ops-admin@example.com", owner, createRequest(signedServiceAccountJWT(t)))

	require.Error(t, err)
	assert.Nil(t, accounts.account)
}

// SR-002: every credential document of a requesting format is stored encrypted, decodes under its
// own service's context and does not decrypt under another one.
func TestServiceAccountRequestingCredentialsAreBoundToTheirService(t *testing.T) {
	ctx := context.Background()
	encryption, _, err := awsencryption.NewAWSEncryption("ASNFZ4mrze/+3LqYdlQyEAEjRWeJq83v/ty6mHZUMhA=", "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	keyFile, err := json.Marshal(map[string]string{"type": "service_account", "private_key_id": "k", "private_key": pemText, "client_id": "1",
		"client_email": "reporting@acme.example", "token_uri": "https://oauth2.googleapis.com/token"})
	require.NoError(t, err)
	secret := func(value string) *model.Secret { return new(model.NewPlaintextSecret(value)) }
	for _, tc := range []struct {
		kind   model.ServiceAccountKind
		input  model.ServiceAccountCredentialInput
		secret string
		stored func(*model.ServiceAccountCredentialDocument) model.Secret
	}{
		{model.ServiceAccountKindJWTBearer, model.ServiceAccountCredentialInput{Format: model.CredentialFormatPrivateKey, Issuer: new("i"), Subject: new("s"), Audience: new("a"),
			TokenEndpoint: new("https://idp.example.com/token"), Algorithm: new("RS256"), KeyID: new("k"), PrivateKeyPEM: secret(pemText)}, pemText,
			func(d *model.ServiceAccountCredentialDocument) model.Secret { return d.PrivateKey.PrivateKeyPEM }},
		{model.ServiceAccountKindJWTBearer, model.ServiceAccountCredentialInput{Format: model.CredentialFormatGoogleServiceAccountJSON, ServiceAccountJSON: secret(string(keyFile))}, string(keyFile),
			func(d *model.ServiceAccountCredentialDocument) model.Secret { return d.GoogleKeyFile.JSON }},
		{model.ServiceAccountKindClientCredentials, model.ServiceAccountCredentialInput{Format: model.CredentialFormatClientSecret, ClientID: new("c"), ClientSecret: secret("synthetic-secret")}, "synthetic-secret",
			func(d *model.ServiceAccountCredentialDocument) model.Secret { return d.ClientSecret.ClientSecret }},
		{model.ServiceAccountKindClientCredentials, model.ServiceAccountCredentialInput{Format: model.CredentialFormatPrivateKeyJWT, ClientID: new("c"), KeyID: new("k"), PrivateKeyPEM: secret(pemText)}, pemText,
			func(d *model.ServiceAccountCredentialDocument) model.Secret { return d.PrivateKeyJWT.PrivateKeyPEM }},
	} {
		t.Run(string(tc.input.Format), func(t *testing.T) {
			providers, owner, other := serviceAccountEncryptionProviders(t)
			accounts := &serviceAccountEncryptionRepo{}
			service := thirdparty.NewServiceAccountService(accounts, encryption, providers, thirdparty.NoServiceAccountLinks{}, time.Now, slog.New(slog.DiscardHandler))
			view, err := service.Create(ctx, "ops-admin@example.com", owner, thirdparty.ServiceAccountCreate{CanonicalID: "account", Kind: tc.kind, Scopes: []string{"read"}, Credential: &tc.input})
			require.NoError(t, err)
			ciphertext, err := view.Account.Credential.GetCiphertext()
			require.NoError(t, err)
			assert.NotContains(t, string(ciphertext), tc.secret)

			plaintext, err := encryption.Decrypt(ctx, ciphertext, domainencryption.NewServiceBranchKeySubject(owner).EncryptionContext())
			require.NoError(t, err)
			document, err := model.DecodeServiceAccountCredential(plaintext)
			require.NoError(t, err)
			stored, err := tc.stored(document).GetPlaintext()
			require.NoError(t, err)
			assert.Equal(t, tc.secret, stored)
			_, err = encryption.Decrypt(ctx, ciphertext, domainencryption.NewServiceBranchKeySubject(other).EncryptionContext())
			require.Error(t, err)
		})
	}
}
