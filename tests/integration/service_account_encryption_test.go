package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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

func (r *serviceAccountEncryptionRepo) Update(_ context.Context, account *model.ServiceAccount, _ *int64) error {
	account.Version = r.account.Version + 1
	saved := *account
	r.account = &saved
	return nil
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

// SR-001: a credential write encrypts under the owning service, as creation does.
func TestReplacedServiceAccountCredentialIsBoundToItsService(t *testing.T) {
	ctx := context.Background()
	encryption, _, err := awsencryption.NewAWSEncryption("ASNFZ4mrze/+3LqYdlQyEAEjRWeJq83v/ty6mHZUMhA=", "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	providers, owner, other := serviceAccountEncryptionProviders(t)
	accounts := &serviceAccountEncryptionRepo{}
	service := thirdparty.NewServiceAccountService(accounts, encryption, providers, thirdparty.NoServiceAccountLinks{}, time.Now, slog.New(slog.DiscardHandler))
	created, err := service.Create(ctx, "ops-admin@example.com", owner, createRequest(signedServiceAccountJWT(t)))
	require.NoError(t, err)
	jwt := signedServiceAccountJWT(t)

	_, err = service.ReplaceCredential(ctx, "ops-admin@example.com", owner, created.Account.ID,
		model.ServiceAccountCredentialInput{Format: model.CredentialFormatSignedJWT, JWT: model.NewPlaintextSecret(jwt)}, created.Account.Version)
	require.NoError(t, err)

	ciphertext, err := accounts.account.Credential.GetCiphertext()
	require.NoError(t, err)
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
