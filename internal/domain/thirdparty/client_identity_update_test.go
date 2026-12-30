package thirdparty_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateRecordsAClientIdentityChangeOnlyForAnEffectiveClientIDChange(t *testing.T) {
	for _, test := range []struct {
		name    string
		initial model.CredentialSource
		update  func(*model.ThirdpartyOAuth2ProviderEntity)
		source  model.CredentialSource
		changed id.ClientID
	}{
		{name: "stored client ID A to B", initial: model.CredentialSourceStored, source: model.CredentialSourceStored, update: func(entity *model.ThirdpartyOAuth2ProviderEntity) {
			entity.ClientID = "client-B"
		}, changed: "client-B"},
		{name: "filesystem to stored with client ID B", initial: model.CredentialSourceFilesystem, source: model.CredentialSourceStored, update: func(entity *model.ThirdpartyOAuth2ProviderEntity) {
			entity.ClientID = "client-B"
		}, changed: "client-B"},
		{name: "repeated client ID with a rotated secret", initial: model.CredentialSourceStored, source: model.CredentialSourceStored, update: func(entity *model.ThirdpartyOAuth2ProviderEntity) {
			entity.Secret = model.NewPlaintextSecret("rotated-secret")
		}},
		{name: "display name only", initial: model.CredentialSourceStored, source: model.CredentialSourceStored, update: func(entity *model.ThirdpartyOAuth2ProviderEntity) {
			entity.DisplayName = "Renamed"
		}},
		{name: "stored to filesystem", initial: model.CredentialSourceStored, source: model.CredentialSourceFilesystem, update: func(*model.ThirdpartyOAuth2ProviderEntity) {}},
		{name: "filesystem metadata", initial: model.CredentialSourceFilesystem, source: model.CredentialSourceFilesystem, update: func(entity *model.ThirdpartyOAuth2ProviderEntity) {
			entity.DisplayName = "Renamed"
		}},
	} {
		for _, versioned := range []bool{false, true} {
			name := test.name + map[bool]string{false: "/without If-Match", true: "/with If-Match"}[versioned]
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				fixture := newCredentialSourceFixture(t)
				entity := credentialSourceEntity(id.NewServiceID(), test.initial)
				require.NoError(t, fixture.service.Create(ctx, entity))
				before := persistedCredentialSource(t, fixture, entity.ID)
				update := credentialSourceEntity(entity.ID, test.source)
				test.update(update)
				var expectedVersion *int64
				if versioned {
					expectedVersion = &before.Version
				}
				started := time.Now().UTC()

				require.NoError(t, fixture.service.Update(ctx, update, expectedVersion))

				after := persistedCredentialSource(t, fixture, entity.ID)
				assert.Equal(t, before.Version+1, after.Version)
				if test.changed == "" {
					assert.Empty(t, fixture.repo.changes, "an update that keeps the effective client ID records no client-identity change")
					assert.Equal(t, before.ClientIdentityEpoch, after.ClientIdentityEpoch)
					return
				}
				require.Len(t, fixture.repo.changes, 1)
				change := fixture.repo.changes[0]
				assert.Equal(t, entity.ID, change.serviceID)
				assert.Equal(t, change.expectedVersion, before.Version)
				assert.Equal(t, test.changed, change.current)
				assert.Equal(t, time.UTC, change.changedAt.Location())
				assert.False(t, change.changedAt.Before(started.Truncate(time.Microsecond)))
				assert.Equal(t, before.ClientIdentityEpoch+1, after.ClientIdentityEpoch)
			})
		}
	}
}

func TestUpdateWithAStaleVersionWritesNothing(t *testing.T) {
	for _, clientID := range []id.ClientID{"inline-client", "client-B"} {
		t.Run(string(clientID), func(t *testing.T) {
			ctx := context.Background()
			fixture := newCredentialSourceFixture(t)
			entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
			require.NoError(t, fixture.service.Create(ctx, entity))
			before := persistedCredentialSource(t, fixture, entity.ID)
			stale := before.Version - 1
			update := credentialSourceEntity(entity.ID, model.CredentialSourceStored)
			update.ClientID = clientID

			err := fixture.service.Update(ctx, update, &stale)

			assertCredentialSourceConflict(t, err)
			assert.Zero(t, fixture.repo.updates, "a stale version is rejected before any repository write")
			assert.Empty(t, fixture.repo.changes)
			assertCredentialSourceUnchanged(t, fixture, before)
		})
	}
}

func TestUpdateRejectedByValidationRecordsNoClientIdentityChange(t *testing.T) {
	ctx := context.Background()
	fixture := newCredentialSourceFixture(t)
	entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
	require.NoError(t, fixture.service.Create(ctx, entity))
	before := persistedCredentialSource(t, fixture, entity.ID)
	update := credentialSourceEntity(entity.ID, model.CredentialSourceStored)
	update.ClientID = "client-B"
	update.DisplayName = ""

	require.Error(t, fixture.service.Update(ctx, update, &before.Version))

	assert.Zero(t, fixture.repo.updates)
	assert.Empty(t, fixture.repo.changes)
	assertCredentialSourceUnchanged(t, fixture, before)
}

func TestUpdateRecordsAClientIdentityChangeForStaticAndCIMDSwitches(t *testing.T) {
	const publicURL = "https://broker.example"
	serviceID := id.NewServiceID()
	derivedClientID, err := model.CIMDClientID(publicURL, serviceID)
	require.NoError(t, err)

	makePublic := func(registration model.ClientRegistration, clientID id.ClientID) *model.ThirdpartyOAuth2ProviderEntity {
		entity := credentialSourceEntity(serviceID, model.CredentialSourceStored)
		entity.ClientRegistration = registration
		entity.ClientRegistrationProvided = true
		entity.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodNone
		entity.ClientID = clientID
		entity.ClientIDProvided = clientID != ""
		entity.Secret = model.NewAbsentSecret()
		entity.ClientSecretProvided = false
		return entity
	}

	for _, tc := range []struct {
		name    string
		initial func() *model.ThirdpartyOAuth2ProviderEntity
		update  func() *model.ThirdpartyOAuth2ProviderEntity
		changed id.ClientID
	}{
		{
			name: "static to cimd with different derived client ID",
			initial: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationStatic, "static-client-A")
			},
			update: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationCIMD, "")
			},
			changed: derivedClientID,
		},
		{
			name: "static to cimd where static client ID already equals derived CIMD URL",
			initial: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationStatic, derivedClientID)
			},
			update: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationCIMD, "")
			},
		},
		{
			name: "cimd to static with different client ID",
			initial: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationCIMD, "")
			},
			update: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationStatic, "static-client-B")
			},
			changed: "static-client-B",
		},
		{
			name: "cimd to static keeping derived CIMD client ID",
			initial: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationCIMD, "")
			},
			update: func() *model.ThirdpartyOAuth2ProviderEntity {
				return makePublic(model.ClientRegistrationStatic, derivedClientID)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			fixture := newCredentialSourceFixture(t)
			fixture.service.WithCIMDPublicURL(publicURL).WithCIMDKeyReadiness(&credentialSourceCIMDReadiness{})
			require.NoError(t, fixture.service.Create(ctx, tc.initial()))
			before := persistedCredentialSource(t, fixture, serviceID)

			require.NoError(t, fixture.service.Update(ctx, tc.update(), &before.Version))

			after := persistedCredentialSource(t, fixture, serviceID)
			assert.Equal(t, before.Version+1, after.Version)
			if tc.changed == "" {
				assert.Empty(t, fixture.repo.changes)
				assert.Equal(t, before.ClientIdentityEpoch, after.ClientIdentityEpoch)
				return
			}
			require.Len(t, fixture.repo.changes, 1)
			recordedVersion := fixture.repo.changes[0].expectedVersion
			assert.Equal(t, tc.changed, fixture.repo.changes[0].current)
			assert.Equal(t, before.Version, recordedVersion)
			assert.Equal(t, before.ClientIdentityEpoch+1, after.ClientIdentityEpoch)
		})
	}
}

type discoveryTestClient struct {
	probes map[string]struct {
		status     int
		challenges []string
	}
	gets   map[string][]byte
	postFn func(context.Context, string, []byte) ([]byte, error)
}

func (c *discoveryTestClient) Probe(_ context.Context, rawURL string) (int, []string, error) {
	reply, ok := c.probes[rawURL]
	if !ok {
		return 0, nil, fmt.Errorf("unexpected probe: %s", rawURL)
	}
	return reply.status, reply.challenges, nil
}

func (c *discoveryTestClient) GetJSON(_ context.Context, rawURL string) ([]byte, error) {
	body, ok := c.gets[rawURL]
	if !ok {
		return nil, fmt.Errorf("unexpected get: %s", rawURL)
	}
	return body, nil
}

func (c *discoveryTestClient) PostJSON(ctx context.Context, rawURL string, body []byte) ([]byte, error) {
	if c.postFn == nil {
		return nil, fmt.Errorf("unexpected post: %s", rawURL)
	}
	return c.postFn(ctx, rawURL, body)
}

var _ ports.OAuthDiscoveryClient = (*discoveryTestClient)(nil)

type zeroSessionCounter struct{}

func (zeroSessionCounter) CountByService(context.Context, id.ServiceID) (int, error) {
	return 0, nil
}

func TestUpdateDiscoveredServiceUsesPersistedDiscoveryAsVersionAndClientIDBasis(t *testing.T) {
	const (
		resourceURL  = "https://mcp.example.test/mcp"
		metadataURL  = "https://mcp.example.test/.well-known/oauth-protected-resource/mcp"
		issuerA      = "https://auth-a.example.test"
		issuerAMeta  = "https://auth-a.example.test/.well-known/oauth-authorization-server"
		issuerB      = "https://auth-b.example.test"
		issuerBMeta  = "https://auth-b.example.test/.well-known/oauth-authorization-server"
		registerURLA = "https://auth-a.example.test/register"
		registerURLB = "https://auth-b.example.test/register"
	)

	dcrMetadata := func(issuer, registerURL string) []byte {
		return []byte(fmt.Sprintf(
			`{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"registration_endpoint":%q,"token_endpoint_auth_methods_supported":["none"],"code_challenge_methods_supported":["S256"]}`,
			issuer, issuer+"/authorize", issuer+"/token", registerURL,
		))
	}
	prmDoc := func(issuers ...string) []byte {
		raw, err := json.Marshal(struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
		}{resourceURL, issuers})
		require.NoError(t, err)
		return raw
	}
	newDiscoveredFixture := func(t *testing.T) (*credentialSourceFixture, *model.ThirdpartyOAuth2ProviderEntity, *discoveryTestClient) {
		t.Helper()
		ctx := context.Background()
		fixture := newCredentialSourceFixture(t)
		serviceID := id.NewServiceID()
		callbackURL := "https://broker.example.test/api/third-party/" + serviceID.String() + "/oauth2/callback"
		dcrReply := func(clientID string) []byte {
			raw, err := json.Marshal(map[string]any{
				"client_id":                  clientID,
				"token_endpoint_auth_method": "none",
				"redirect_uris":              []string{callbackURL},
				"grant_types":                []string{"authorization_code", "refresh_token"},
			})
			require.NoError(t, err)
			return raw
		}
		client := &discoveryTestClient{
			probes: map[string]struct {
				status     int
				challenges []string
			}{
				resourceURL: {status: 401, challenges: []string{`Bearer resource_metadata="` + metadataURL + `"`}},
			},
			gets: map[string][]byte{
				metadataURL: prmDoc(issuerA, issuerB),
				issuerAMeta: dcrMetadata(issuerA, registerURLA),
				issuerBMeta: dcrMetadata(issuerB, registerURLB),
			},
			postFn: func(_ context.Context, rawURL string, _ []byte) ([]byte, error) {
				switch rawURL {
				case registerURLA:
					return dcrReply("dcr-client-A"), nil
				case registerURLB:
					return dcrReply("dcr-client-B"), nil
				default:
					return nil, fmt.Errorf("unexpected registration URL: %s", rawURL)
				}
			},
		}
		fixture.service.
			WithCIMDPublicURL("https://broker.example.test").
			WithDCRClientName("Agentic Identity Broker").
			WithOAuthDiscoveryClient(client).
			WithUserSessions(zeroSessionCounter{})
		res := resourceURL
		initial := &model.ThirdpartyOAuth2ProviderEntity{
			ID:          serviceID,
			DisplayName: "Discovered DCR",
			IssuerURI:   issuerA,
			Secret:      model.NewAbsentSecret(),
			Discovery:   model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &res},
		}
		require.NoError(t, fixture.service.Create(ctx, initial))
		return fixture, persistedCredentialSource(t, fixture, initial.ID), client
	}

	t.Run("issuer change re-registers DCR client and records client-identity change against persistedDiscovery", func(t *testing.T) {
		ctx := context.Background()
		fixture, before, _ := newDiscoveredFixture(t)
		assert.Equal(t, id.ClientID("dcr-client-A"), before.ClientID)
		res := resourceURL
		update := &model.ThirdpartyOAuth2ProviderEntity{
			ID:          before.ID,
			DisplayName: "Discovered DCR",
			IssuerURI:   issuerB,
			Secret:      model.NewAbsentSecret(),
			Discovery:   model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &res},
		}

		require.NoError(t, fixture.service.Update(ctx, update, &before.Version))

		after := persistedCredentialSource(t, fixture, before.ID)
		assert.Equal(t, id.ClientID("dcr-client-B"), after.ClientID)
		assert.Equal(t, before.Version+1, after.Version)
		require.Len(t, fixture.repo.changes, 1)
		recordedVersion := fixture.repo.changes[0].expectedVersion
		assert.Equal(t, id.ClientID("dcr-client-B"), fixture.repo.changes[0].current)
		assert.Equal(t, before.Version, recordedVersion)
		assert.Equal(t, before.ClientIdentityEpoch+1, after.ClientIdentityEpoch)
	})

	t.Run("same issuer keeps persistedDiscovery client ID and records no change", func(t *testing.T) {
		ctx := context.Background()
		fixture, before, _ := newDiscoveredFixture(t)
		res := resourceURL
		update := &model.ThirdpartyOAuth2ProviderEntity{
			ID:          before.ID,
			DisplayName: "Discovered DCR Renamed",
			IssuerURI:   issuerA,
			Secret:      model.NewAbsentSecret(),
			Discovery:   model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &res},
		}

		require.NoError(t, fixture.service.Update(ctx, update, &before.Version))

		after := persistedCredentialSource(t, fixture, before.ID)
		assert.Equal(t, id.ClientID("dcr-client-A"), after.ClientID)
		assert.Empty(t, fixture.repo.changes)
		assert.Equal(t, before.ClientIdentityEpoch, after.ClientIdentityEpoch)
	})

	t.Run("stale expectedVersion against persistedDiscovery basis rejects before repository write", func(t *testing.T) {
		ctx := context.Background()
		fixture, before, _ := newDiscoveredFixture(t)
		res := resourceURL
		stale := before.Version - 1
		update := &model.ThirdpartyOAuth2ProviderEntity{
			ID:          before.ID,
			DisplayName: "Discovered DCR",
			IssuerURI:   issuerB,
			Secret:      model.NewAbsentSecret(),
			Discovery:   model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &res},
		}

		err := fixture.service.Update(ctx, update, &stale)

		assertCredentialSourceConflict(t, err)
		assert.Zero(t, fixture.repo.updates, "stale version against persistedDiscovery must fail before any repository write")
		assert.Empty(t, fixture.repo.changes)
		assertCredentialSourceUnchanged(t, fixture, before)
	})
}
