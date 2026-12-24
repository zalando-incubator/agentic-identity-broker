package oauth2session_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
)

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
	write := model.ServiceCredentialWrite{CredentialSource: provider.CredentialSource, ClientID: new(id.ClientID(clientID)), Secret: provider.Secret, SecretStated: provider.Secret.IsPlaintext()}
	if !provider.TokenEndpointAuthMethod.IsAbsent() {
		write.TokenEndpointAuthMethod = &provider.TokenEndpointAuthMethod
	}
	replaceCredential(t, h.providers, serviceID, write)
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

func TestClientIdentityCallback_RejectsADigestOfAnotherClientID(t *testing.T) {
	h := newCredentialSessionHarness(t, nil)
	provider := h.registerPublic(t, "public-client-A")
	principal := id.Principal("digest@example.com")
	state := h.initiate(t, principal, provider.ID).StateToken
	h.changeClientID(t, provider.ID, "public-client-B")

	_, err := h.service.HandleCallback(context.Background(), principal, &oauth2session.HandleCallbackRequest{ServiceID: provider.ID, Code: "code", State: state})

	assertCredentialSourceReason(t, err, model.CredentialSourceReasonIdentityMismatch)
	assert.Empty(t, h.endpoint.captured(t))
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
