package model

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const testHostedClientID = "https://broker.example.test/.well-known/oauth-client/770e8400-e29b-41d4-a716-446655440002"

// storedCredentialEntities returns one stored service for each credential mode.
func storedCredentialEntities() map[string]*ThirdpartyOAuth2ProviderEntity {
	resourceURL := "https://mcp.example.test/mcp"
	changedAt := time.Date(2026, 12, 13, 11, 5, 0, 0, time.UTC)
	entity := func(registration ClientRegistration, method TokenEndpointAuthMethod, clientID string, secret Secret) *ThirdpartyOAuth2ProviderEntity {
		return &ThirdpartyOAuth2ProviderEntity{
			CredentialSource: CredentialSourceStored, ClientRegistration: registration, TokenEndpointAuthMethod: method,
			ClientID: id.ClientID(clientID), Secret: secret, Flavor: OAuth2FlavorStandard, CredentialChangedAt: &changedAt,
		}
	}
	sealed := NewEncryptedSecret([]byte("ciphertext"))
	entities := map[string]*ThirdpartyOAuth2ProviderEntity{
		"static confidential": entity(ClientRegistrationStatic, "", "atlas-broker", sealed),
		"static public":       entity(ClientRegistrationStatic, TokenEndpointAuthMethodNone, "atlas-public", NewAbsentSecret()),
		"cimd confidential":   entity(ClientRegistrationCIMD, TokenEndpointAuthMethodPrivateKeyJWT, testHostedClientID, NewAbsentSecret()),
		"cimd public":         entity(ClientRegistrationCIMD, TokenEndpointAuthMethodNone, testHostedClientID, NewAbsentSecret()),
		"google":              entity(ClientRegistrationStatic, "", "100000000000000000001", sealed),
		"filesystem":          entity(ClientRegistrationStatic, "", "", NewAbsentSecret()),
		"discovery dcr":       entity(ClientRegistrationStatic, TokenEndpointAuthMethodClientSecretBasic, "dcr-client", sealed),
	}
	entities["google"].Flavor = OAuth2FlavorGoogle
	entities["filesystem"].CredentialSource = CredentialSourceFilesystem
	entities["discovery dcr"].Discovery = DiscoveryConfig{ResourceURL: &resourceURL, ClientMethod: ClientBootstrapDCR}
	return entities
}

func TestServiceCredentialMetadata_Derivation(t *testing.T) {
	t.Parallel()
	changedAt := time.Date(2026, 12, 13, 11, 5, 0, 0, time.UTC)
	want := map[string]ServiceCredentialMetadata{
		"static confidential": {CredentialSource: "stored", ClientRegistration: "static", ClientID: "atlas-broker", SecretStored: true, ManagedBy: CredentialManagedByOperator},
		"static public":       {CredentialSource: "stored", ClientRegistration: "static", TokenEndpointAuthMethod: "none", ClientID: "atlas-public", ManagedBy: CredentialManagedByOperator},
		"cimd confidential":   {CredentialSource: "stored", ClientRegistration: "cimd", TokenEndpointAuthMethod: "private_key_jwt", ClientID: testHostedClientID, ManagedBy: CredentialManagedByOperator},
		"cimd public":         {CredentialSource: "stored", ClientRegistration: "cimd", TokenEndpointAuthMethod: "none", ClientID: testHostedClientID, ManagedBy: CredentialManagedByOperator},
		"google":              {CredentialSource: "stored", ClientRegistration: "static", ClientID: "100000000000000000001", SecretStored: true, ManagedBy: CredentialManagedByOperator},
		"filesystem":          {CredentialSource: "filesystem", ClientRegistration: "static", ManagedBy: CredentialManagedByOperator},
		"discovery dcr":       {CredentialSource: "stored", ClientRegistration: "static", TokenEndpointAuthMethod: "client_secret_basic", ClientID: "dcr-client", SecretStored: true, ManagedBy: CredentialManagedByDiscovery},
	}
	entities := storedCredentialEntities()
	require.Len(t, entities, len(want))
	for name, entity := range entities {
		expected := want[name]
		expected.ChangedAt = &changedAt
		assert.Equal(t, expected, entity.CredentialMetadata(), name)

		entity.CredentialChangedAt = nil
		assert.Nil(t, entity.CredentialMetadata().ChangedAt, name)
	}

	assert.Equal(t, CredentialSourceStored, (&ThirdpartyOAuth2ProviderEntity{Secret: NewAbsentSecret()}).CredentialMetadata().CredentialSource)
}

func TestServiceCredentialMetadata_ChangedAtIsACopy(t *testing.T) {
	t.Parallel()
	entity := storedCredentialEntities()["static confidential"]
	want := *entity.CredentialChangedAt

	*entity.CredentialMetadata().ChangedAt = time.Time{}

	assert.Equal(t, want, *entity.CredentialChangedAt)
	copied := entity.Copy()
	*copied.CredentialChangedAt = time.Time{}
	assert.Equal(t, want, *entity.CredentialChangedAt)
}

func TestServiceCredentialMetadata_Predicates(t *testing.T) {
	t.Parallel()
	want := map[string]struct{ storedSecret, operatorSecret, discovery bool }{
		"static confidential": {true, true, false},
		"static public":       {false, false, false},
		"cimd confidential":   {false, false, false},
		"cimd public":         {false, false, false},
		"google":              {true, true, false},
		"filesystem":          {false, true, false},
		"discovery dcr":       {false, false, true},
	}
	for name, entity := range storedCredentialEntities() {
		metadata := entity.CredentialMetadata()
		assert.Equal(t, want[name].storedSecret, metadata.HoldsStoredOperatorSecret(), "%s: stored operator secret", name)
		assert.Equal(t, want[name].operatorSecret, metadata.HoldsOperatorSecret(), "%s: operator secret", name)
		assert.Equal(t, want[name].discovery, metadata.IsDiscoveryBacked(), "%s: discovery-backed", name)
	}
}

func TestServiceCredentialMetadata_Differs(t *testing.T) {
	t.Parallel()
	source := func(value CredentialSource) *CredentialSource { return &value }
	registration := func(value ClientRegistration) *ClientRegistration { return &value }
	method := func(value TokenEndpointAuthMethod) *TokenEndpointAuthMethod { return &value }
	clientID := func(value id.ClientID) *id.ClientID { return &value }

	for _, tc := range []struct {
		name   string
		mode   string
		echo   ServiceCredentialEcho
		differ bool
	}{
		{"nothing stated", "static confidential", ServiceCredentialEcho{}, false},
		{"complete echo", "static confidential", ServiceCredentialEcho{source("stored"), registration("static"), method(""), clientID("atlas-broker")}, false},
		{"null method equals absent method", "static confidential", ServiceCredentialEcho{TokenEndpointAuthMethod: method("")}, false},
		{"null method against a stored method", "static public", ServiceCredentialEcho{TokenEndpointAuthMethod: method("")}, true},
		{"other source", "static confidential", ServiceCredentialEcho{CredentialSource: source("filesystem")}, true},
		{"other registration", "static public", ServiceCredentialEcho{ClientRegistration: registration("cimd")}, true},
		{"other method", "static confidential", ServiceCredentialEcho{TokenEndpointAuthMethod: method("none")}, true},
		{"other client ID", "static confidential", ServiceCredentialEcho{ClientID: clientID("another")}, true},
		{"client ID of a filesystem service", "filesystem", ServiceCredentialEcho{ClientID: clientID("mounted")}, true},
		{"filesystem echo", "filesystem", ServiceCredentialEcho{CredentialSource: source("filesystem"), TokenEndpointAuthMethod: method("")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.differ, storedCredentialEntities()[tc.mode].CredentialMetadata().DiffersFrom(tc.echo))
		})
	}
}

func TestServiceCredentialMetadata_LogValue(t *testing.T) {
	t.Parallel()
	const changedAt = "2026-12-13T11:05:00Z"
	render := func(metadata ServiceCredentialMetadata) map[string]any {
		var buffer bytes.Buffer
		slog.New(slog.NewJSONHandler(&buffer, nil)).Info("test", "credential", metadata)
		var record map[string]any
		require.NoError(t, json.Unmarshal(buffer.Bytes(), &record))
		group, ok := record["credential"].(map[string]any)
		require.True(t, ok, buffer.String())
		return group
	}
	entities := storedCredentialEntities()

	assert.Equal(t, map[string]any{
		"credential_source": "stored", "client_registration": "static", "client_id": "atlas-broker",
		"secret_stored": true, "managed_by": "operator", "changed_at": changedAt,
	}, render(entities["static confidential"].CredentialMetadata()))

	entities["filesystem"].CredentialChangedAt = nil
	assert.Equal(t, map[string]any{
		"credential_source": "filesystem", "client_registration": "static", "secret_stored": false, "managed_by": "operator",
	}, render(entities["filesystem"].CredentialMetadata()))

	hosted := entities["cimd confidential"].CredentialMetadata()
	hosted.ClientID = "https://user:password@broker.example.test/.well-known/oauth-client/1?token=value#part"
	assert.Equal(t, map[string]any{
		"credential_source": "stored", "client_registration": "cimd", "token_endpoint_auth_method": "private_key_jwt",
		"client_id": "https://broker.example.test/.well-known/oauth-client/1", "secret_stored": false,
		"managed_by": "operator", "changed_at": changedAt,
	}, render(hosted))
}
