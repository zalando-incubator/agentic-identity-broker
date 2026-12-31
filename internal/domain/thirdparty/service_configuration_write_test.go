package thirdparty_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const credentialRecordPrefix = "service.thirdparty.credential_"

// operatorModes names every credential that an operator can state.
var operatorModes = []string{"confidential", "filesystem", "public", "cimd", "cimd public", "google"}

// createInMode stores a service whose credential is in the given mode and clears the counters.
func createInMode(t *testing.T, fixture *credentialSourceFixture, mode string) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	fixture.service.WithCIMDPublicURL("https://broker.example").WithCIMDKeyReadiness(&credentialSourceCIMDReadiness{})
	var entity *model.ThirdpartyOAuth2ProviderEntity
	switch mode {
	case "confidential":
		entity = credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
	case "filesystem":
		entity = credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
	case "cimd public":
		entity = excludedCredentialSourceEntity(id.NewServiceID(), "cimd", "")
		entity.ClientRegistration, entity.ClientRegistrationProvided = model.ClientRegistrationCIMD, true
		entity.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodNone
	default:
		entity = excludedCredentialSourceEntity(id.NewServiceID(), mode, "")
	}
	canonicalID := "service-" + entity.ID.String()[:8]
	entity.CanonicalID = &canonicalID
	entity.ProtectedResources = []string{"https://api.example/" + canonicalID}
	require.NoError(t, fixture.service.Create(context.Background(), entity))
	fixture.crypto.encryptCalls, fixture.crypto.decryptCalls, fixture.keys.calls = 0, 0, 0
	fixture.logs.Reset()
	return persistedCredentialSource(t, fixture, entity.ID)
}

// putDiscoveryBacked stores a service whose client discovery registered.
func putDiscoveryBacked(t *testing.T, fixture *credentialSourceFixture) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	stored := createInMode(t, fixture, "confidential")
	resource := "https://mcp.example/mcp"
	stored.Discovery.ResourceURL, stored.Discovery.ClientMethod = &resource, model.ClientBootstrapDCR
	stored.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodClientSecretBasic
	stored.AuthorizationParams = map[string]string{"resource": resource}
	fixture.repo.rows[stored.ID] = stored.Copy()
	return stored
}

func assertCredentialKept(t *testing.T, before, after *model.ThirdpartyOAuth2ProviderEntity) {
	t.Helper()
	assert.Equal(t, before.CredentialMetadata(), after.CredentialMetadata())
	assert.Equal(t, before.Secret, after.Secret)
	assert.Equal(t, before.CredentialChangedAt, after.CredentialChangedAt)
	assert.Equal(t, before.CredentialSourceTransitioned, after.CredentialSourceTransitioned)
	assert.Equal(t, before.ClientIdentityEpoch, after.ClientIdentityEpoch)
}

func TestConfigurationWriteKeepsTheCredentialOfEveryOperatorMode(t *testing.T) {
	for _, mode := range operatorModes {
		for _, versioned := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/versioned=%t", mode, versioned), func(t *testing.T) {
				ctx := context.Background()
				fixture := newCredentialSourceFixture(t)
				before := createInMode(t, fixture, mode)
				var expectedVersion *int64
				if versioned {
					expectedVersion = &before.Version
				}

				unchanged := configurationOf(before)
				require.NoError(t, fixture.service.UpdateConfiguration(ctx, unchanged, model.ServiceCredentialEcho{}, expectedVersion))
				assert.Equal(t, before.Version+1, unchanged.Version, "a service write is not compared with the stored state")

				changed := configurationOf(before)
				changed.DisplayName = "Renamed"
				changed.Scopes = []model.OAuthScope{{ScopeValue: "write", Description: "Write access"}}
				changed.ProtectedResources = []string{"https://api.example/replacement"}
				require.NoError(t, fixture.service.UpdateConfiguration(ctx, changed, model.ServiceCredentialEcho{}, nil))

				after := persistedCredentialSource(t, fixture, before.ID)
				assert.Equal(t, after, changed, "the entity takes the new state")
				assertCredentialKept(t, before, after)
				assert.Equal(t, "Renamed", after.DisplayName)
				assert.Equal(t, changed.Scopes, after.Scopes)
				assert.Equal(t, []string{"https://api.example/replacement"}, after.ProtectedResources)
				assert.Equal(t, before.Endpoints, after.Endpoints)
				assert.Equal(t, before.IssuerURI, after.IssuerURI)
				assert.Equal(t, before.Version+2, after.Version)

				assert.Equal(t, 2, fixture.repo.configurations)
				assert.Zero(t, fixture.repo.updates, "an operator-managed service never takes the full-row write")
				assert.Zero(t, fixture.repo.credentials)
				assert.Zero(t, fixture.crypto.encryptCalls)
				assert.Zero(t, fixture.crypto.decryptCalls)
				assert.NotContains(t, fixture.logs.String(), "secret_decrypted")
				assert.NotContains(t, fixture.logs.String(), credentialRecordPrefix)
				event := map[string]string{"cimd": "service.thirdparty.cimd_confidential_service_updated", "cimd public": "service.thirdparty.cimd_public_service_updated"}[mode]
				if event == "" {
					event = "service.thirdparty.provider_updated"
				}
				assert.Len(t, fixture.events(t, event), 2)
			})
		}
	}
}

func TestConfigurationWriteAuditsCIMDRejections(t *testing.T) {
	for _, client := range []struct {
		mode          string
		updatedEvent  string
		rejectedEvent string
	}{
		{"cimd", "service.thirdparty.cimd_confidential_service_updated", "service.thirdparty.cimd_confidential_service_update_rejected"},
		{"cimd public", "service.thirdparty.cimd_public_service_updated", "service.thirdparty.cimd_public_service_update_rejected"},
	} {
		for _, tc := range []struct {
			name     string
			wantKind storage.ErrorKind
			prepare  func(before, update *model.ThirdpartyOAuth2ProviderEntity) *int64
		}{
			{
				name:     "stale version",
				wantKind: storage.ErrorKindConflict,
				prepare: func(before, update *model.ThirdpartyOAuth2ProviderEntity) *int64 {
					update.ProtectedResources = []string{"https://api.example/replaced"}
					stale := before.Version - 1
					return &stale
				},
			},
			{
				name:     "validation error",
				wantKind: storage.ErrorKindValidation,
				prepare: func(_, update *model.ThirdpartyOAuth2ProviderEntity) *int64 {
					update.DisplayName = ""
					return nil
				},
			},
		} {
			t.Run(client.mode+"/"+tc.name, func(t *testing.T) {
				fixture := newCredentialSourceFixture(t)
				before := createInMode(t, fixture, client.mode)
				update := configurationOf(before)
				expectedVersion := tc.prepare(before, update)

				err := fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, expectedVersion)

				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, tc.wantKind, storageErr.Kind)
				assert.Zero(t, fixture.repo.configurations)
				assert.Zero(t, fixture.repo.updates)
				assert.Equal(t, before, persistedCredentialSource(t, fixture, before.ID))
				assert.Len(t, fixture.events(t, client.rejectedEvent), 1)
				assert.Empty(t, fixture.events(t, client.updatedEvent))
			})
		}
	}
}

func TestConfigurationWriteKeepsOmittedMembers(t *testing.T) {
	ctx := context.Background()
	fixture := newCredentialSourceFixture(t)
	before := createInMode(t, fixture, "confidential")
	before.Flavor = model.OAuth2FlavorGitHub
	before.Endpoints.TokenEndpoint = "https://oauth2.googleapis.com/token"
	before.AuthorizationParams = map[string]string{"prompt": "consent"}
	fixture.repo.rows[before.ID] = before.Copy()
	update := configurationOf(before)
	update.CanonicalID, update.Flavor, update.IssuerURI, update.AuthorizationParams = nil, "", "", nil

	require.NoError(t, fixture.service.UpdateConfiguration(ctx, update, model.ServiceCredentialEcho{}, nil))

	after := persistedCredentialSource(t, fixture, before.ID)
	assert.Equal(t, model.OAuth2FlavorGitHub, after.Flavor, "the flavor is not inferred from the token endpoint")
	assert.Equal(t, before.IssuerURI, after.IssuerURI)
	assert.Equal(t, before.CanonicalID, after.CanonicalID)
	assert.Equal(t, before.AuthorizationParams, after.AuthorizationParams)
	assert.Equal(t, before.ProtectedResources, after.ProtectedResources)
}

func TestConfigurationWriteOfServicesWithoutAnOperatorSecretMayChangeTheDestination(t *testing.T) {
	for _, mode := range []string{"public", "cimd", "cimd public"} {
		t.Run(mode, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			before := createInMode(t, fixture, mode)
			update := configurationOf(before)
			update.IssuerURI = "https://other.example"
			update.Endpoints = model.OAuth2Endpoints{AuthorizeEndpoint: "https://other.example/authorize", TokenEndpoint: "https://other.example/token"}

			require.NoError(t, fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, nil))

			after := persistedCredentialSource(t, fixture, before.ID)
			assert.Equal(t, "https://other.example", after.IssuerURI)
			assert.Equal(t, update.Endpoints, after.Endpoints)
			assertCredentialKept(t, before, after)
		})
	}
}

func TestConfigurationWriteRefusesWhatNeedsACredentialWrite(t *testing.T) {
	resource := "https://mcp.example/mcp"
	renamed := "renamed-service"
	public := model.TokenEndpointAuthMethodNone
	noMethod := model.TokenEndpointAuthMethod("")
	cimd := model.ClientRegistrationCIMD
	filesystem := model.CredentialSourceFilesystem
	otherClient := id.ClientID("other-client")
	for _, test := range []struct {
		name   string
		mode   string
		echo   model.ServiceCredentialEcho
		change func(*model.ThirdpartyOAuth2ProviderEntity)
		want   error
	}{
		{name: "echoed source differs", mode: "confidential", echo: model.ServiceCredentialEcho{CredentialSource: &filesystem}, want: thirdparty.ErrCredentialDiffers},
		{name: "echoed registration differs", mode: "confidential", echo: model.ServiceCredentialEcho{ClientRegistration: &cimd}, want: thirdparty.ErrCredentialDiffers},
		{name: "echoed method differs", mode: "confidential", echo: model.ServiceCredentialEcho{TokenEndpointAuthMethod: &public}, want: thirdparty.ErrCredentialDiffers},
		{name: "explicit null method on a public service", mode: "public", echo: model.ServiceCredentialEcho{TokenEndpointAuthMethod: &noMethod}, want: thirdparty.ErrCredentialDiffers},
		{name: "echoed client ID differs", mode: "confidential", echo: model.ServiceCredentialEcho{ClientID: &otherClient}, want: thirdparty.ErrCredentialDiffers},
		{name: "echoed client ID on a filesystem service", mode: "filesystem", echo: model.ServiceCredentialEcho{ClientID: &otherClient}, want: thirdparty.ErrCredentialDiffers},
		{name: "flavor to google", mode: "confidential", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Flavor = model.OAuth2FlavorGoogle }, want: thirdparty.ErrGoogleFlavorChange},
		{name: "flavor from google", mode: "google", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Flavor = model.OAuth2FlavorStandard }, want: thirdparty.ErrGoogleFlavorChange},
		{name: "discovery added while a secret is stored", mode: "confidential", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Discovery.ResourceURL = &resource }, want: thirdparty.ErrDiscoveryRequiresNoSecret},
		{name: "discovery removed", mode: "discovery", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Discovery.ResourceURL = nil }, want: thirdparty.ErrDiscoveryManagementChange},
		{name: "issuer of a stored secret", mode: "confidential", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.IssuerURI = "https://other.example" }, want: thirdparty.ErrTokenDestinationChange},
		{name: "issuer of a google key", mode: "google", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.IssuerURI = "https://other.example" }, want: thirdparty.ErrTokenDestinationChange},
		{name: "issuer of a mounted secret", mode: "filesystem", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.IssuerURI = "https://other.example" }, want: thirdparty.ErrTokenDestinationChange},
		{name: "binding key", mode: "filesystem", change: func(e *model.ThirdpartyOAuth2ProviderEntity) { e.CanonicalID = &renamed }, want: thirdparty.ErrFilesystemBindingKeyChange},
		{name: "token endpoint of a stored secret", mode: "confidential", change: func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint = "https://other.example/token"
		}, want: thirdparty.ErrTokenDestinationChange},
		{name: "token endpoint of a mounted secret", mode: "filesystem", change: func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint = "https://other.example/token"
		}, want: thirdparty.ErrTokenDestinationChange},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			var before *model.ThirdpartyOAuth2ProviderEntity
			if test.mode == "discovery" {
				before = putDiscoveryBacked(t, fixture)
			} else {
				before = createInMode(t, fixture, test.mode)
			}
			update := configurationOf(before)
			if test.change != nil {
				test.change(update)
			}

			err := fixture.service.UpdateConfiguration(t.Context(), update, test.echo, nil)

			require.ErrorIs(t, err, test.want)
			assertCredentialSourceConflict(t, err)
			require.NotErrorIs(t, err, storage.ErrProviderVersionStale)
			assert.Zero(t, fixture.repo.configurations+fixture.repo.updates+fixture.repo.credentials)
			assertCredentialSourceUnchanged(t, fixture, before)
			assert.NotContains(t, fixture.logs.String(), credentialRecordPrefix)
		})
	}
}

func TestConfigurationWriteKeepsTheEndpointsOfAGoogleKey(t *testing.T) {
	other := model.OAuth2Endpoints{AuthorizeEndpoint: "https://other.example/authorize", TokenEndpoint: "https://other.example/token"}
	for _, discovery := range []bool{false, true} {
		t.Run(fmt.Sprintf("discovery %t", discovery), func(t *testing.T) {
			fixture := newCredentialSourceFixtureWith(t, true)
			before := createInMode(t, fixture, "google")
			update := configurationOf(before)
			update.Endpoints = other
			metadataURL := metadataServer(t, "/metadata", "https://discovered.example").URL + "/metadata"
			update.Discovery = model.DiscoveryConfig{EnableDiscovery: discovery, MetadataURL: &metadataURL}

			require.NoError(t, fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, nil))

			after := persistedCredentialSource(t, fixture, before.ID)
			assert.Equal(t, before.Endpoints, after.Endpoints)
			assertCredentialKept(t, before, after)
		})
	}
}

func TestConfigurationWriteAcceptsTheEchoOfARead(t *testing.T) {
	for _, mode := range operatorModes {
		t.Run(mode, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			before := createInMode(t, fixture, mode)
			read := before.CredentialMetadata()
			echo := model.ServiceCredentialEcho{CredentialSource: &read.CredentialSource, ClientRegistration: &read.ClientRegistration, TokenEndpointAuthMethod: &read.TokenEndpointAuthMethod}
			if !read.ClientID.IsZero() {
				echo.ClientID = &read.ClientID
			}

			require.NoError(t, fixture.service.UpdateConfiguration(t.Context(), configurationOf(before), echo, nil))
			assertCredentialKept(t, before, persistedCredentialSource(t, fixture, before.ID))
		})
	}
}

func TestConfigurationWriteChecksRunInOrder(t *testing.T) {
	resource := "https://mcp.example/mcp"
	otherClient := id.ClientID("other-client")
	stale := int64(99)
	differs := model.ServiceCredentialEcho{ClientID: &otherClient}
	invalid := func(e *model.ThirdpartyOAuth2ProviderEntity) { e.DisplayName = "" }
	issuer := func(e *model.ThirdpartyOAuth2ProviderEntity) { e.IssuerURI = "https://other.example" }
	discovery := func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Discovery.ResourceURL = &resource }
	google := func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Flavor = model.OAuth2FlavorGoogle }
	endpoint := func(e *model.ThirdpartyOAuth2ProviderEntity) {
		e.Endpoints.TokenEndpoint = "https://other.example/token"
	}
	for _, test := range []struct {
		name    string
		echo    model.ServiceCredentialEcho
		changes []func(*model.ThirdpartyOAuth2ProviderEntity)
		want    error
	}{
		{"echo before flavor", differs, []func(*model.ThirdpartyOAuth2ProviderEntity){google}, thirdparty.ErrCredentialDiffers},
		{"flavor before discovery", model.ServiceCredentialEcho{}, []func(*model.ThirdpartyOAuth2ProviderEntity){google, discovery}, thirdparty.ErrGoogleFlavorChange},
		{"discovery before issuer", model.ServiceCredentialEcho{}, []func(*model.ThirdpartyOAuth2ProviderEntity){discovery, issuer}, thirdparty.ErrDiscoveryRequiresNoSecret},
		{"issuer before validation", model.ServiceCredentialEcho{}, []func(*model.ThirdpartyOAuth2ProviderEntity){issuer, invalid}, thirdparty.ErrTokenDestinationChange},
		{"token endpoint before version", model.ServiceCredentialEcho{}, []func(*model.ThirdpartyOAuth2ProviderEntity){endpoint}, thirdparty.ErrTokenDestinationChange},
		{"version last", model.ServiceCredentialEcho{}, nil, storage.ErrProviderVersionStale},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			before := createInMode(t, fixture, "confidential")
			update := configurationOf(before)
			for _, change := range test.changes {
				change(update)
			}
			require.ErrorIs(t, fixture.service.UpdateConfiguration(t.Context(), update, test.echo, &stale), test.want)
			assertCredentialSourceUnchanged(t, fixture, before)
		})
	}

	t.Run("validation before token endpoint and version", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		before := createInMode(t, fixture, "confidential")
		update := configurationOf(before)
		invalid(update)
		endpoint(update)
		err := fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, &stale)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		assertCredentialSourceUnchanged(t, fixture, before)
	})

	t.Run("missing service first", func(t *testing.T) {
		fixture := newCredentialSourceFixture(t)
		update := configurationOf(credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored))
		err := fixture.service.UpdateConfiguration(t.Context(), update, differs, &stale)
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindNotFound, storageErr.Kind)
	})
}

// metadataServer answers issuer metadata with a token endpoint on the given host.
func metadataServer(t *testing.T, path, destination string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"token_endpoint":"%[1]s/token","authorization_endpoint":"%[1]s/authorize"}`, destination)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestConfigurationWriteRefusesADiscoveredTokenEndpointThatDiffers(t *testing.T) {
	for destination, accepted := range map[string]bool{"https://provider.example": true, "https://moved.example": false} {
		t.Run(destination, func(t *testing.T) {
			server := metadataServer(t, "/metadata", destination)
			fixture := newCredentialSourceFixtureWith(t, true)
			before := createInMode(t, fixture, "confidential")
			metadataURL := server.URL + "/metadata"
			update := configurationOf(before)
			update.Discovery = model.DiscoveryConfig{EnableDiscovery: true, MetadataURL: &metadataURL}

			err := fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, nil)

			if accepted {
				require.NoError(t, err)
				assertCredentialKept(t, before, persistedCredentialSource(t, fixture, before.ID))
				return
			}
			require.ErrorIs(t, err, thirdparty.ErrTokenDestinationChange)
			assertCredentialSourceUnchanged(t, fixture, before)
		})
	}
}

// Adding a discovery resource to a service without a stored operator secret reaches the present
// rule of 040-protected-resource-discovery-and-dcr, which refuses the change of client method.
func TestConfigurationWriteAddingDiscoveryWithoutASecretReachesTheDiscoveryRule(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := createInMode(t, fixture, "public")
	resource := "https://mcp.example/mcp"
	update := &model.ThirdpartyOAuth2ProviderEntity{ID: before.ID, DisplayName: before.DisplayName, Scopes: before.Scopes,
		Discovery: model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &resource}}

	err := fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, nil)

	var discoveryErr *thirdparty.DiscoveryError
	require.ErrorAs(t, err, &discoveryErr)
	assert.Equal(t, "client_method_changed", discoveryErr.Code)
	assertCredentialSourceUnchanged(t, fixture, before)
}

func TestConfigurationWriteRefusesADiscoveryResourceForAFilesystemService(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := createInMode(t, fixture, "filesystem")
	resource := "https://mcp.example/mcp"
	update := &model.ThirdpartyOAuth2ProviderEntity{ID: before.ID, DisplayName: before.DisplayName,
		Discovery: model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &resource}}

	err := fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, nil)

	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
	assertCredentialSourceUnchanged(t, fixture, before)
}

// SC-005: a rollout over many services produces no credential record.
func TestConfigurationWritesOfFiftyServicesWriteNoCredentialRecord(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := make([]*model.ThirdpartyOAuth2ProviderEntity, 50)
	for index := range before {
		before[index] = createInMode(t, fixture, operatorModes[index%len(operatorModes)])
	}
	fixture.logs.Reset()

	for _, stored := range before {
		update := configurationOf(stored)
		update.Scopes = []model.OAuthScope{{ScopeValue: "read:v2", Description: "Read access"}}
		require.NoError(t, fixture.service.UpdateConfiguration(t.Context(), update, model.ServiceCredentialEcho{}, nil))
	}

	for _, stored := range before {
		assertCredentialKept(t, stored, persistedCredentialSource(t, fixture, stored.ID))
	}
	assert.Len(t, fixture.events(t, "service.thirdparty.provider_updated", "service.thirdparty.cimd_confidential_service_updated", "service.thirdparty.cimd_public_service_updated"), len(before))
	assert.NotContains(t, fixture.logs.String(), credentialRecordPrefix)
}
