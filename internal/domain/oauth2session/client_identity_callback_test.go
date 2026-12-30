package oauth2session_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/cimdclient"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func (h *credentialSessionHarness) configureCIMD(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	keys := &testSigningKeyRepository{}
	keyService := cimdclient.NewKeyService(keys, keys, newTestEncryption(t), newNoopBranchKeyManager(), slog.New(slog.DiscardHandler))
	_, err := keyService.GenerateKey(ctx, "ES256")
	require.NoError(t, err)
	h.providers.WithCIMDPublicURL("https://broker.example.com").WithCIMDKeyReadiness(keyService)
	h.service.WithCIMDAssertionSigner(cimdclient.NewAssertionSigner(keyService))
}

func (h *credentialSessionHarness) registerCIMDPublic(t *testing.T) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	h.providers.WithCIMDPublicURL("https://broker.example.com")
	provider := createCIMDPublicTestProvider(id.NewServiceID(), h.endpoint.server.URL)
	require.NoError(t, h.providers.Create(context.Background(), provider))
	return provider
}

func (h *credentialSessionHarness) registerCIMDConfidential(t *testing.T) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	h.configureCIMD(t)
	provider := createCIMDTestProvider(id.NewServiceID(), h.endpoint.server.URL)
	require.NoError(t, h.providers.Create(context.Background(), provider))
	return provider
}

func googleCredentialDocument(t *testing.T, tokenEndpoint, clientID string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     "synthetic-project",
		"private_key_id": "synthetic-key",
		"private_key":    "synthetic-structural-key",
		"client_email":   "account@synthetic-project.iam.gserviceaccount.com",
		"token_uri":      tokenEndpoint,
		"client_id":      clientID,
	})
	require.NoError(t, err)
	return string(raw)
}

func (h *credentialSessionHarness) registerGoogle(t *testing.T, clientID string) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	provider := createTestService(id.NewServiceID())
	provider.Flavor = model.OAuth2FlavorGoogle
	provider.ClientID = ""
	provider.Secret = model.NewPlaintextSecret(googleCredentialDocument(t, h.endpoint.server.URL, clientID))
	provider.IssuerURI = ""
	provider.Endpoints = model.OAuth2Endpoints{}
	require.NoError(t, h.providers.Create(context.Background(), provider))
	return provider
}

func (h *credentialSessionHarness) registerPublic(t *testing.T, clientID string) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	provider := createTestService(id.NewServiceID())
	provider.ClientID = id.ClientID(clientID)
	provider.Secret = model.NewAbsentSecret()
	provider.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodNone
	provider.Endpoints.TokenEndpoint = h.endpoint.server.URL
	require.NoError(t, h.providers.Create(context.Background(), provider))
	return provider
}

func (h *credentialSessionHarness) changeClientID(t *testing.T, serviceID id.ServiceID, clientID string) {
	t.Helper()
	provider, err := h.providers.Get(context.Background(), serviceID)
	require.NoError(t, err)
	provider.ClientID = id.ClientID(clientID)
	version := provider.Version
	require.NoError(t, h.providers.Update(context.Background(), provider, &version))
}

func clientIDDigest(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestClientIdentitySealing_FullIDForSharedSecretAndDigestForOtherKinds(t *testing.T) {
	h := newCredentialSessionHarness(t, nil)
	principal := id.Principal("sealing@example.com")
	t.Run("shared secret", func(t *testing.T) {
		provider := h.register(t, model.CredentialSourceStored, "sealing-shared", "shared-client", "shared-secret")
		claims, err := h.service.ValidateStateToken(t.Context(), h.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
		require.NoError(t, err)
		require.NotNil(t, claims.UpstreamClientID)
		assert.Equal(t, id.ClientID("shared-client"), *claims.UpstreamClientID)
		assert.Empty(t, claims.UpstreamClientIDHash, "kinds that sealed the full client ID before keep only that claim")
	})
	t.Run("public client", func(t *testing.T) {
		provider := h.registerPublic(t, "public-client")
		claims, err := h.service.ValidateStateToken(t.Context(), h.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
		require.NoError(t, err)
		assert.Nil(t, claims.UpstreamClientID)
		assert.Equal(t, clientIDDigest("public-client"), claims.UpstreamClientIDHash)
	})
	t.Run("filesystem shared secret", func(t *testing.T) {
		binding := credentialPair(t, "file-shared-client", "file-shared-secret")
		fsHarness := newCredentialSessionHarness(t, map[string]ports.CredentialFileBinding{"sealing-fs": binding})
		provider := fsHarness.register(t, model.CredentialSourceFilesystem, "sealing-fs", "", "")
		claims, err := fsHarness.service.ValidateStateToken(t.Context(), fsHarness.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
		require.NoError(t, err)
		require.NotNil(t, claims.UpstreamClientID)
		assert.Equal(t, id.ClientID("file-shared-client"), *claims.UpstreamClientID)
		assert.Empty(t, claims.UpstreamClientIDHash, "filesystem shared-secret services seal only the full client ID")
	})
	t.Run("CIMD public", func(t *testing.T) {
		provider := h.registerCIMDPublic(t)
		claims, err := h.service.ValidateStateToken(t.Context(), h.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
		require.NoError(t, err)
		assert.Nil(t, claims.UpstreamClientID)
		assert.Equal(t, clientIDDigest(provider.ClientID.String()), claims.UpstreamClientIDHash)
	})
	t.Run("CIMD confidential", func(t *testing.T) {
		provider := h.registerCIMDConfidential(t)
		claims, err := h.service.ValidateStateToken(t.Context(), h.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
		require.NoError(t, err)
		assert.Nil(t, claims.UpstreamClientID)
		assert.Equal(t, clientIDDigest(provider.ClientID.String()), claims.UpstreamClientIDHash)
	})
	t.Run("Google flavor", func(t *testing.T) {
		provider := h.registerGoogle(t, "google-client-A")
		claims, err := h.service.ValidateStateToken(t.Context(), h.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
		require.NoError(t, err)
		assert.Nil(t, claims.UpstreamClientID)
		assert.Equal(t, clientIDDigest("google-client-A"), claims.UpstreamClientIDHash)
	})
	t.Run("long public client ID stays below the state size limit", func(t *testing.T) {
		long := strings.Repeat("c", 4096)
		provider := h.registerPublic(t, long)
		flow := h.initiate(t, principal, provider.ID)
		claims, err := h.service.ValidateStateToken(t.Context(), flow.StateToken, principal, provider.ID)
		require.NoError(t, err)
		assert.Equal(t, clientIDDigest(long), claims.UpstreamClientIDHash)
		assert.Less(t, len(flow.StateToken), 6000)
	})
}

func TestClientIdentityCallback_RecordsTheExchangeClientIDAndServiceEpoch(t *testing.T) {
	h := newCredentialSessionHarness(t, nil)
	provider := h.registerPublic(t, "public-client-A")
	h.changeClientID(t, provider.ID, "public-client-B")
	principal := id.Principal("callback@example.com")

	session := h.callback(t, principal, provider.ID, h.initiate(t, principal, provider.ID).StateToken)

	require.NotNil(t, session.UpstreamClientID)
	assert.Equal(t, id.ClientID("public-client-B"), *session.UpstreamClientID)
	assert.Equal(t, int64(1), session.ClientIdentityEpoch)
	requests := h.endpoint.captured(t)
	require.Len(t, requests, 1)
	assert.Equal(t, "public-client-B", requests[0].clientID)
	stored, err := h.sessions.FindByPrincipalAndService(context.Background(), principal, provider.ID)
	require.NoError(t, err)
	assert.False(t, stored.ClientIDInvalidated(), "a session established after the change is current")
}

func TestClientIdentityCallback_VerifiesDigestForEveryDigestSealedKind(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*testing.T, *credentialSessionHarness) (*model.ThirdpartyOAuth2ProviderEntity, id.ClientID)
		changeID func(*testing.T, *credentialSessionHarness, id.ServiceID)
	}{
		{
			name: "static public",
			setup: func(t *testing.T, h *credentialSessionHarness) (*model.ThirdpartyOAuth2ProviderEntity, id.ClientID) {
				return h.registerPublic(t, "public-client-A"), "public-client-A"
			},
			changeID: func(t *testing.T, h *credentialSessionHarness, serviceID id.ServiceID) {
				h.changeClientID(t, serviceID, "public-client-B")
			},
		},
		{
			name: "CIMD public",
			setup: func(t *testing.T, h *credentialSessionHarness) (*model.ThirdpartyOAuth2ProviderEntity, id.ClientID) {
				p := h.registerCIMDPublic(t)
				return p, p.ClientID
			},
			changeID: func(t *testing.T, h *credentialSessionHarness, serviceID id.ServiceID) {
				provider, err := h.providers.Get(context.Background(), serviceID)
				require.NoError(t, err)
				provider.ClientRegistration = model.ClientRegistrationStatic
				provider.ClientRegistrationProvided = true
				provider.ClientID = "static-public-B"
				version := provider.Version
				require.NoError(t, h.providers.Update(context.Background(), provider, &version))
			},
		},
		{
			name: "CIMD confidential",
			setup: func(t *testing.T, h *credentialSessionHarness) (*model.ThirdpartyOAuth2ProviderEntity, id.ClientID) {
				p := h.registerCIMDConfidential(t)
				return p, p.ClientID
			},
			changeID: func(t *testing.T, h *credentialSessionHarness, serviceID id.ServiceID) {
				provider, err := h.providers.Get(context.Background(), serviceID)
				require.NoError(t, err)
				provider.ClientRegistration = model.ClientRegistrationStatic
				provider.ClientRegistrationProvided = true
				provider.TokenEndpointAuthMethod = ""
				provider.ClientID = "static-confidential-B"
				provider.Secret = model.NewPlaintextSecret("static-secret-B")
				version := provider.Version
				require.NoError(t, h.providers.Update(context.Background(), provider, &version))
			},
		},
		{
			name: "Google flavor",
			setup: func(t *testing.T, h *credentialSessionHarness) (*model.ThirdpartyOAuth2ProviderEntity, id.ClientID) {
				return h.registerGoogle(t, "google-client-A"), "google-client-A"
			},
			changeID: func(t *testing.T, h *credentialSessionHarness, serviceID id.ServiceID) {
				provider, err := h.providers.Get(context.Background(), serviceID)
				require.NoError(t, err)
				provider.ClientID = ""
				provider.Secret = model.NewPlaintextSecret(googleCredentialDocument(t, h.endpoint.server.URL, "google-client-B"))
				provider.IssuerURI = ""
				provider.Endpoints = model.OAuth2Endpoints{}
				version := provider.Version
				require.NoError(t, h.providers.Update(context.Background(), provider, &version))
			},
		},
	} {
		t.Run(tc.name+"/accepts matching digest", func(t *testing.T) {
			h := newCredentialSessionHarness(t, nil)
			provider, expectedID := tc.setup(t, h)
			principal := id.Principal("digest-ok@example.com")
			state := h.initiate(t, principal, provider.ID).StateToken

			session := h.callback(t, principal, provider.ID, state)

			require.NotNil(t, session.UpstreamClientID)
			assert.Equal(t, expectedID, *session.UpstreamClientID)
			require.Len(t, h.endpoint.captured(t), 1)
		})
		t.Run(tc.name+"/rejects mismatched digest", func(t *testing.T) {
			h := newCredentialSessionHarness(t, nil)
			provider, _ := tc.setup(t, h)
			principal := id.Principal("digest-mismatch@example.com")
			state := h.initiate(t, principal, provider.ID).StateToken
			tc.changeID(t, h, provider.ID)

			_, err := h.service.HandleCallback(context.Background(), principal, &oauth2session.HandleCallbackRequest{ServiceID: provider.ID, Code: "code", State: state})

			assertCredentialSourceReason(t, err, model.CredentialSourceReasonIdentityMismatch)
			assert.Empty(t, h.endpoint.captured(t))
		})
	}
}

func TestClientIdentityCallback_RejectsAForeignDigestWhileCIMDStaysRegistered(t *testing.T) {
	for _, tc := range []struct {
		name     string
		register func(*credentialSessionHarness, *testing.T) *model.ThirdpartyOAuth2ProviderEntity
	}{
		{name: "public", register: (*credentialSessionHarness).registerCIMDPublic},
		{name: "confidential", register: (*credentialSessionHarness).registerCIMDConfidential},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCredentialSessionHarness(t, nil)
			provider := tc.register(h, t)
			principal := id.Principal("cimd-digest-mismatch@example.com")
			claims, err := h.service.ValidateStateToken(t.Context(), h.initiate(t, principal, provider.ID).StateToken, principal, provider.ID)
			require.NoError(t, err)
			claims.UpstreamClientIDHash = clientIDDigest("https://broker.example.com/another-client")
			state, err := h.service.CreateStateToken(claims)
			require.NoError(t, err)

			_, err = h.service.HandleCallback(t.Context(), principal, &oauth2session.HandleCallbackRequest{ServiceID: provider.ID, Code: "code", State: state})

			assertCredentialSourceReason(t, err, model.CredentialSourceReasonIdentityMismatch)
			assert.Empty(t, h.endpoint.captured(t))
			current, err := h.providers.Get(t.Context(), provider.ID)
			require.NoError(t, err)
			assert.Equal(t, model.ClientRegistrationCIMD, current.ClientRegistration)
			assert.Equal(t, provider.ClientID, current.ClientID)
		})
	}
}

func TestClientIdentityCallback_StateWithoutSealedIdentityCreatesALegacySession(t *testing.T) {
	h := newCredentialSessionHarness(t, nil)
	provider := h.registerPublic(t, "public-client-A")
	principal := id.Principal("legacy-public@example.com")

	session := h.callback(t, principal, provider.ID, credentialState(t, h.service, principal, provider.ID, nil))

	assert.Nil(t, session.UpstreamClientID, "a state minted without a sealed identity is not evidence of one")
	h.changeClientID(t, provider.ID, "public-client-B")
	stored, err := h.sessions.FindByPrincipalAndService(context.Background(), principal, provider.ID)
	require.NoError(t, err)
	assert.True(t, stored.ClientIDInvalidated(), "the next client-ID change invalidates the legacy session")
}

func TestClientIdentityRefresh_ComparesFullClientIDsForEveryKind(t *testing.T) {
	h := newCredentialSessionHarness(t, nil)
	provider := h.registerPublic(t, "public-client-B")
	selected, err := h.providers.GetForTokenAcquisition(context.Background(), provider.ID)
	require.NoError(t, err)
	established := id.ClientID("public-client-A")

	_, err = h.service.RefreshAccessToken(context.Background(), selected, "refresh", &established)

	assertCredentialSourceReason(t, err, model.CredentialSourceReasonIdentityMismatch)
	assert.Empty(t, h.endpoint.captured(t))
}
