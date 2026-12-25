package oauth2session

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)

const storedJWTFixture = "eyJhbGciOiJFUzI1NiJ9.eyJzdWIiOiJ0cmlhZ2UtYm90Iiwic2NvcGUiOiJyZWFkIn0.c2lnbmF0dXJl"

func storedJWTAccount(t *testing.T, encryptor ports.EncryptionPort, document string, contextService id.ServiceID) *model.ServiceAccount {
	t.Helper()
	serviceID := id.NewServiceID()
	if contextService.IsZero() {
		contextService = serviceID
	}
	ciphertext, err := encryptor.Encrypt(context.Background(), []byte(document), domainencryption.NewServiceBranchKeySubject(contextService).EncryptionContext())
	require.NoError(t, err)
	expiry := time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC)
	return &model.ServiceAccount{
		ID: id.NewServiceAccountID(), ServiceID: serviceID, Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read", "write"},
		Credential: model.NewEncryptedSecret(ciphertext), CredentialExpiresAt: &expiry, Version: 3,
		Summary: model.CredentialSummary{Format: model.CredentialFormatSignedJWT},
	}
}

func signedJWTDocument(jwt string) string {
	return `{"format":"signed_jwt","use":"access_token","jwt":"` + jwt + `"}`
}

func TestStoredJWTSource_ReturnsTheStoredJWTUnchanged(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	source, err := NewJWTBearerSource(encryptor, http.DefaultClient, false, time.Now)
	require.NoError(t, err)
	account := storedJWTAccount(t, encryptor, signedJWTDocument(storedJWTFixture), id.ServiceID{})

	token, err := source.Token(context.Background(), account, []string{"read"})
	require.NoError(t, err)
	plaintext, err := token.AccessToken.GetPlaintext()
	require.NoError(t, err)
	assert.Equal(t, storedJWTFixture, plaintext, "the stored JWT is handed out byte for byte")
	assert.Equal(t, "Bearer", token.TokenType)
	assert.Equal(t, account.CredentialExpiresAt, token.ExpiresAt)
	assert.Equal(t, []string{"read", "write"}, token.Scopes, "a stored JWT carries the ceiling, not the requested scopes")
	assert.NotContains(t, token.AccessToken.String(), storedJWTFixture, "the token never prints")
}

func TestStoredJWTSource_StatesNoExpiryWhenTheJWTStatesNone(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	source, err := NewJWTBearerSource(encryptor, http.DefaultClient, false, time.Now)
	require.NoError(t, err)
	account := storedJWTAccount(t, encryptor, signedJWTDocument(storedJWTFixture), id.ServiceID{})
	account.CredentialExpiresAt = nil
	token, err := source.Token(context.Background(), account, nil)
	require.NoError(t, err)
	assert.Nil(t, token.ExpiresAt)
}

func TestStoredJWTSource_FailsClosed(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	source, err := NewJWTBearerSource(encryptor, http.DefaultClient, false, time.Now)
	require.NoError(t, err)
	for _, tc := range []struct {
		name    string
		account func(t *testing.T) *model.ServiceAccount
	}{
		{"credential encrypted under another service's context", func(t *testing.T) *model.ServiceAccount {
			return storedJWTAccount(t, encryptor, signedJWTDocument(storedJWTFixture), id.NewServiceID())
		}},
		{"unsupported format", func(t *testing.T) *model.ServiceAccount {
			return storedJWTAccount(t, encryptor, `{"format":"client_secret","use":"access_token","jwt":"x"}`, id.ServiceID{})
		}},
		{"assertion use", func(t *testing.T) *model.ServiceAccount {
			return storedJWTAccount(t, encryptor, `{"format":"signed_jwt","use":"assertion","jwt":"`+storedJWTFixture+`"}`, id.ServiceID{})
		}},
		{"empty JWT", func(t *testing.T) *model.ServiceAccount {
			return storedJWTAccount(t, encryptor, signedJWTDocument(""), id.ServiceID{})
		}},
		{"malformed document", func(t *testing.T) *model.ServiceAccount {
			return storedJWTAccount(t, encryptor, `not json `+storedJWTFixture, id.ServiceID{})
		}},
		{"plaintext credential", func(t *testing.T) *model.ServiceAccount {
			account := storedJWTAccount(t, encryptor, signedJWTDocument(storedJWTFixture), id.ServiceID{})
			account.Credential = model.NewPlaintextSecret(signedJWTDocument(storedJWTFixture))
			return account
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, err := source.Token(context.Background(), tc.account(t), []string{"read"})
			require.ErrorIs(t, err, ErrServiceAccountDecryption)
			assert.Nil(t, token)
			assert.NotContains(t, err.Error(), storedJWTFixture, "no error quotes the credential")
		})
	}
}

func TestStoredJWTSource_RefusesAnotherKind(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	source, err := NewJWTBearerSource(encryptor, http.DefaultClient, false, time.Now)
	require.NoError(t, err)
	account := storedJWTAccount(t, encryptor, signedJWTDocument(storedJWTFixture), id.ServiceID{})
	account.Kind = "client_credentials"
	token, err := source.Token(context.Background(), account, []string{"read"})
	require.ErrorIs(t, err, ErrServiceAccountKindUnsupported)
	assert.Nil(t, token)
}
