package thirdparty_test

import (
	"context"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const credentialSourceGoogleDocument = `{"type":"service_account","client_id":"google-client","client_email":"synthetic@example.iam.gserviceaccount.com","private_key":"synthetic-test-key-not-used-for-signing","token_uri":"https://oauth2.googleapis.com/token"}`

type credentialSourceCIMDReadiness struct {
	calls int
}

func (r *credentialSourceCIMDReadiness) RequireUsablePublishedKey(context.Context) error {
	r.calls++
	return nil
}

func excludedCredentialSourceEntity(serviceID id.ServiceID, mode string, source model.CredentialSource) *model.ThirdpartyOAuth2ProviderEntity {
	entity := credentialSourceEntity(serviceID, model.CredentialSourceStored)
	entity.CredentialSource = source
	entity.CredentialSourceProvided = source != ""
	switch mode {
	case "public":
		entity.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodNone
		entity.Secret = model.NewAbsentSecret()
	case "cimd":
		entity.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodPrivateKeyJWT
		entity.ClientID = ""
		entity.ClientIDProvided = false
		entity.Secret = model.NewAbsentSecret()
	case "google":
		entity.Flavor = model.OAuth2FlavorGoogle
		entity.ClientID = ""
		entity.ClientIDProvided = false
		entity.Secret = model.NewPlaintextSecret(credentialSourceGoogleDocument)
		entity.IssuerURI = ""
		entity.Endpoints = model.OAuth2Endpoints{}
	}
	return entity
}

func TestCredentialSourceExcludedStoredModesKeepTheirCredentialOnAConfigurationWrite(t *testing.T) {
	for _, mode := range []string{"public", "cimd", "google"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			fixture := newCredentialSourceFixture(t)
			readiness := &credentialSourceCIMDReadiness{}
			fixture.service.WithCIMDPublicURL("https://broker.example").WithCIMDKeyReadiness(readiness)
			entity := excludedCredentialSourceEntity(id.NewServiceID(), mode, "")
			require.NoError(t, fixture.service.Create(ctx, entity))
			before := persistedCredentialSource(t, fixture, entity.ID)
			assert.Equal(t, model.CredentialSourceStored, before.CredentialSource)
			assert.False(t, before.CredentialSourceTransitioned)

			update := configurationOf(before)
			update.DisplayName = "Excluded metadata replacement"
			require.NoError(t, fixture.service.UpdateConfiguration(ctx, update, model.ServiceCredentialEcho{}, nil))
			after := persistedCredentialSource(t, fixture, entity.ID)
			assert.Equal(t, model.CredentialSourceStored, after.CredentialSource)
			assert.False(t, after.CredentialSourceTransitioned)
			assert.Equal(t, before.Version+1, after.Version)
			assert.Equal(t, before.ClientID, after.ClientID)
			assert.Equal(t, before.ProtectedResources, after.ProtectedResources)
			switch mode {
			case "public", "cimd":
				assert.True(t, after.Secret.IsAbsent())
				assert.Zero(t, fixture.crypto.encryptCalls)
				assert.Zero(t, fixture.crypto.decryptCalls)
				if mode == "cimd" {
					expectedClientID, err := model.CIMDClientID("https://broker.example", entity.ID)
					require.NoError(t, err)
					assert.Equal(t, expectedClientID, after.ClientID)
				}
			case "google":
				assert.Equal(t, id.ClientID("google-client"), after.ClientID)
				assert.True(t, after.Secret.IsEncrypted())
				read, err := fixture.service.Get(ctx, entity.ID)
				require.NoError(t, err)
				plaintext, err := read.Secret.GetPlaintext()
				require.NoError(t, err)
				assert.Equal(t, credentialSourceGoogleDocument, plaintext)
			}
		})
	}
}

// A filesystem selector must reject otherwise valid excluded-mode
// requests, rather than accidentally relying on an unrelated invalid field.
func TestCredentialSourceExcludedFilesystemCreateIsRejected(t *testing.T) {
	for _, mode := range []string{"public", "cimd", "google"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			fixture := newCredentialSourceFixture(t)
			readiness := &credentialSourceCIMDReadiness{}
			fixture.service.WithCIMDPublicURL("https://broker.example").WithCIMDKeyReadiness(readiness)
			invalid := excludedCredentialSourceEntity(id.NewServiceID(), mode, model.CredentialSourceFilesystem)

			require.Error(t, fixture.service.Create(ctx, invalid))
			assert.Zero(t, fixture.repo.creates)
			assert.Zero(t, fixture.crypto.encryptCalls)
			assert.Zero(t, fixture.keys.calls)
			assert.Zero(t, readiness.calls, "unsupported source must fail before CIMD publication readiness")
		})
	}
}
