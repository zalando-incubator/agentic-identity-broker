//go:build integration

package storage_test

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile"
	awsencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/aws"
	encryptionnoop "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"
	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// fileReplica is one broker replica: its own session service over the shared database and its own
// mount of the client-ID file.
func (s *clientIdentityStore) fileReplica(t *testing.T, encryption ports.EncryptionPort, canonicalID, clientID string) *oauth2session.OAuth2SessionService {
	t.Helper()
	directory := t.TempDir()
	binding := ports.CredentialFileBinding{ClientIDFile: filepath.Join(directory, "client-id"), ClientSecretFile: filepath.Join(directory, "client-secret")}
	require.NoError(t, os.WriteFile(binding.ClientIDFile, []byte(clientID), 0o600))
	require.NoError(t, os.WriteFile(binding.ClientSecretFile, []byte("secret-"+clientID), 0o600))
	providers := thirdparty.NewThirdpartyOAuth2ProviderService(s.providers, encryption, &encryptionnoop.BranchKeyManager{}, nil, false, slog.New(slog.DiscardHandler))
	config := oauth2session.DefaultConfig()
	config.CallbackBaseURL = "https://broker.example.com"
	config.CredentialFiles = map[string]ports.CredentialFileBinding{canonicalID: binding}
	return oauth2session.NewOAuth2SessionService(providers, s.sessions, s.sessions, s.sessions, nil, nil, encryption,
		&http.Client{Timeout: 5 * time.Second}, nil, config, slog.New(slog.DiscardHandler)).WithCredentialFileReader(credentialfile.New())
}

// connectedSession stores a usable session established under clientID, as a callback would.
func (s *clientIdentityStore) connectedSession(t *testing.T, encryption ports.EncryptionPort, principal id.Principal, serviceID id.ServiceID, clientID string) {
	t.Helper()
	access, err := encryption.Encrypt(s.ctx, []byte("access-"+string(principal)), domainencryption.NewServiceBranchKeySubject(serviceID).EncryptionContext())
	require.NoError(t, err)
	now := time.Now()
	expiry := now.Add(time.Hour)
	established := id.ClientID(clientID)
	require.NoError(t, s.sessions.Create(s.ctx, &storage.UserSession{
		ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, ServiceID: serviceID, UpstreamClientID: &established,
		EncryptedAccessToken: access, TokenType: "Bearer", Scope: []string{}, AccessTokenExpiresAt: &expiry,
		EncryptionContext: storage.EncryptionContext{ServiceID: serviceID}, CallbackID: "callback-" + string(principal),
		CreatedAt: now, InitiatedAt: now, UpdatedAt: now,
	}))
}

func (s *clientIdentityStore) invalidatedAt(t *testing.T, principal id.Principal, serviceID id.ServiceID) *time.Time {
	t.Helper()
	session, err := s.sessions.FindByPrincipalAndService(s.ctx, principal, serviceID)
	require.NoError(t, err)
	require.NotNil(t, session)
	return session.ClientIDInvalidatedAt
}

func TestTwoReplicasWithDivergentClientIDFilesDecideEachSessionByTheirOwnMount(t *testing.T) {
	store := newClientIdentityStore(t)
	encryption, _, err := awsencryption.NewAWSEncryption(testKEKForIntegration, "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	serviceID := store.seedService(t, "")
	canonicalID := "fs-" + serviceID.String()[:8]
	replicaA := store.fileReplica(t, encryption, canonicalID, "client-A")
	replicaB := store.fileReplica(t, encryption, canonicalID, "client-B")
	sessionOnA, otherSessionOnA, sessionOnB := id.Principal("a-user"), id.Principal("other-a-user"), id.Principal("b-user")
	store.connectedSession(t, encryption, sessionOnA, serviceID, "client-A")
	store.connectedSession(t, encryption, otherSessionOnA, serviceID, "client-A")
	store.connectedSession(t, encryption, sessionOnB, serviceID, "client-B")

	_, _, err = replicaB.GetValidAccessToken(store.ctx, sessionOnA, serviceID)
	require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated, "the B replica invalidates an A session")
	assert.NotNil(t, store.invalidatedAt(t, sessionOnA, serviceID))
	_, token, err := replicaB.GetValidAccessToken(store.ctx, sessionOnB, serviceID)
	require.NoError(t, err)
	assert.Equal(t, "access-b-user", token, "the B replica releases a B session")

	_, token, err = replicaA.GetValidAccessToken(store.ctx, otherSessionOnA, serviceID)
	require.NoError(t, err)
	assert.Equal(t, "access-other-a-user", token, "the A replica releases an unmarked A session")
	_, _, err = replicaA.GetValidAccessToken(store.ctx, sessionOnB, serviceID)
	require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated, "the A replica invalidates a B session")
	assert.NotNil(t, store.invalidatedAt(t, sessionOnB, serviceID))

	for _, replica := range []*oauth2session.OAuth2SessionService{replicaA, replicaB} {
		for _, principal := range []id.Principal{sessionOnA, sessionOnB} {
			_, token, err := replica.GetValidAccessToken(store.ctx, principal, serviceID)
			require.ErrorIs(t, err, oauth2session.ErrClientIDInvalidated, "no replica releases an invalidated session until a reconnect")
			assert.Empty(t, token)
		}
	}
}
