package model

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const refusedValue = "submitted-value-that-must-not-return"

// storedCredentialModes returns each mode as the repository returns it: no plaintext, and the
// values that a credential write resolved.
func storedCredentialModes(t *testing.T) map[string]*ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	modes := map[string]*ThirdpartyOAuth2ProviderEntity{}
	for name, build := range credentialModeEntities() {
		entity := build()
		if name == "google" {
			require.NoError(t, entity.ValidateForUpdate(false))
		}
		if !entity.Secret.IsAbsent() {
			entity.Secret = NewEncryptedSecret([]byte("ciphertext"))
		}
		if entity.IsCIMDClient() {
			entity.ClientID = "https://broker.example.com/.well-known/oauth-client/" + id.ClientID(entity.ID.String())
		}
		entity.ClientRegistration = ResolveClientRegistration(entity.TokenEndpointAuthMethod)
		if strings.HasPrefix(name, "cimd") {
			entity.ClientRegistration = ClientRegistrationCIMD
		}
		if entity.CredentialSource == "" {
			entity.CredentialSource = CredentialSourceStored
		}
		modes[name] = entity
	}
	return modes
}

func TestValidateConfigurationUpdate_NeedsNoSecret(t *testing.T) {
	t.Parallel()
	for name, stored := range storedCredentialModes(t) {
		if stored.Discovery.ResourceURL != nil {
			continue
		}
		t.Run(name, func(t *testing.T) {
			before := stored.Copy()
			require.NoError(t, stored.ValidateConfigurationUpdate(false))
			assert.Equal(t, before.ClientID, stored.ClientID)
			assert.Equal(t, before.Secret, stored.Secret)
			assert.Equal(t, before.Endpoints, stored.Endpoints)
			assert.Equal(t, before.IssuerURI, stored.IssuerURI)

			for rule, change := range map[string]func(*ThirdpartyOAuth2ProviderEntity){
				"display_name":         func(e *ThirdpartyOAuth2ProviderEntity) { e.DisplayName = "" },
				"canonical_id":         func(e *ThirdpartyOAuth2ProviderEntity) { e.CanonicalID = new("not valid") },
				"oauth2_flavor":        func(e *ThirdpartyOAuth2ProviderEntity) { e.Flavor = "unknown" },
				"scopes":               func(e *ThirdpartyOAuth2ProviderEntity) { e.Scopes = []OAuthScope{{}} },
				"icon_svg":             func(e *ThirdpartyOAuth2ProviderEntity) { e.IconSVG = new("not svg") },
				"metadata_url":         func(e *ThirdpartyOAuth2ProviderEntity) { e.Discovery.MetadataURL = new("ftp://x") },
				"authorization_params": func(e *ThirdpartyOAuth2ProviderEntity) { e.AuthorizationParams = map[string]string{"client_id": "x"} },
			} {
				changed := before.Copy()
				change(changed)
				assert.Error(t, changed.ValidateConfigurationUpdate(false), rule)
			}
		})
	}
}

func TestServiceCredentialWrite_AcceptedModes(t *testing.T) {
	t.Parallel()
	secret := NewPlaintextSecret("new-secret")
	none, jwt := TokenEndpointAuthMethodNone, TokenEndpointAuthMethodPrivateKeyJWT
	static, cimd := ClientRegistrationStatic, ClientRegistrationCIMD
	clientID := id.ClientID("new-client")
	tests := []struct {
		name  string
		write ServiceCredentialWrite
		want  ServiceCredentialMetadata
	}{
		{"static confidential", ServiceCredentialWrite{CredentialSource: CredentialSourceStored, ClientID: &clientID, Secret: secret, SecretStated: true},
			ServiceCredentialMetadata{CredentialSource: CredentialSourceStored, ClientRegistration: static, ClientID: clientID, SecretStored: true, ManagedBy: CredentialManagedByOperator}},
		{"static public", ServiceCredentialWrite{CredentialSource: CredentialSourceStored, ClientID: &clientID, TokenEndpointAuthMethod: &none},
			ServiceCredentialMetadata{CredentialSource: CredentialSourceStored, ClientRegistration: static, TokenEndpointAuthMethod: none, ClientID: clientID, ManagedBy: CredentialManagedByOperator}},
		{"cimd confidential with omitted registration", ServiceCredentialWrite{CredentialSource: CredentialSourceStored, TokenEndpointAuthMethod: &jwt},
			ServiceCredentialMetadata{CredentialSource: CredentialSourceStored, ClientRegistration: cimd, TokenEndpointAuthMethod: jwt, ManagedBy: CredentialManagedByOperator}},
		{"cimd public", ServiceCredentialWrite{CredentialSource: CredentialSourceStored, ClientRegistration: &cimd, TokenEndpointAuthMethod: &none},
			ServiceCredentialMetadata{CredentialSource: CredentialSourceStored, ClientRegistration: cimd, TokenEndpointAuthMethod: none, ManagedBy: CredentialManagedByOperator}},
	}
	for _, stored := range []string{"static confidential", "static public", "cimd confidential", "cimd public", "filesystem", "discovery cimd", "discovery dcr"} {
		for _, tt := range tests {
			t.Run(stored+" to "+tt.name, func(t *testing.T) {
				current := storedCredentialModes(t)[stored]
				before := current.Copy()
				proposed, err := tt.write.Apply(current)
				require.NoError(t, err)
				assert.Equal(t, tt.want, proposed.CredentialMetadata())
				assert.Equal(t, before, current, "the stored entity must not change")
				assert.Equal(t, before.CredentialSource != CredentialSourceStored, proposed.CredentialSourceTransitioned)
				assert.Nil(t, proposed.Discovery.ResourceURL)
				assert.Empty(t, proposed.Discovery.ClientMethod)
				assert.Equal(t, DiscoveryStatus{}, proposed.DiscoveryStatus)
				assert.Equal(t, before.DisplayName, proposed.DisplayName)
				assert.Equal(t, before.IssuerURI, proposed.IssuerURI)
				assert.Equal(t, before.Endpoints, proposed.Endpoints)
				assert.NoError(t, tt.write.ValidateResolved(proposed, false))
			})
		}
	}
}

func TestServiceCredentialWrite_Filesystem(t *testing.T) {
	t.Parallel()
	stored := storedCredentialModes(t)["static confidential"]
	write := ServiceCredentialWrite{CredentialSource: CredentialSourceFilesystem, CanonicalID: new("files-b"), IssuerURI: new("https://other.example.com")}
	proposed, err := write.Apply(stored)
	require.NoError(t, err)
	assert.Equal(t, "files-b", *proposed.CanonicalID)
	assert.Equal(t, "https://other.example.com", proposed.IssuerURI)
	assert.True(t, proposed.CredentialSourceTransitioned)
	assert.True(t, proposed.ClientID.IsZero())
	assert.True(t, proposed.Secret.IsAbsent())
	assert.Nil(t, stored.CanonicalID)

	proposed.CredentialSourceTransitioned = true
	again, err := ServiceCredentialWrite{CredentialSource: CredentialSourceFilesystem}.Apply(proposed)
	require.NoError(t, err)
	assert.True(t, again.CredentialSourceTransitioned, "the transition evidence is never reset")
}

func googleKey(t *testing.T, change func(map[string]any)) Secret {
	t.Helper()
	var key map[string]any
	require.NoError(t, json.Unmarshal([]byte(validGoogleServiceAccountJSON), &key))
	if change != nil {
		change(key)
	}
	encoded, err := json.Marshal(key)
	require.NoError(t, err)
	return NewPlaintextSecret(string(encoded))
}

func TestServiceCredentialWrite_GoogleKey(t *testing.T) {
	t.Parallel()
	stored := storedCredentialModes(t)["google"]
	rotate := func(change func(map[string]any)) (*ThirdpartyOAuth2ProviderEntity, error) {
		return ServiceCredentialWrite{CredentialSource: CredentialSourceStored, Secret: googleKey(t, change), SecretStated: true}.Apply(stored)
	}

	stored.IssuerURI += "/tenant"
	proposed, err := rotate(func(key map[string]any) {
		key["client_id"] = "second-client"
		key["token_uri"] = stored.Endpoints.TokenEndpoint + "/v2"
	})
	require.NoError(t, err)
	assert.Equal(t, id.ClientID("second-client"), proposed.ClientID)
	assert.Equal(t, stored.Endpoints.TokenEndpoint+"/v2", proposed.Endpoints.TokenEndpoint)
	assert.Equal(t, stored.IssuerURI, proposed.IssuerURI, "a nonempty issuer is kept")

	for name, change := range map[string]func(map[string]any){
		"missing client_email": func(key map[string]any) { delete(key, "client_email") },
		"missing client_id":    func(key map[string]any) { delete(key, "client_id") },
		"other token_uri host": func(key map[string]any) { key["token_uri"] = "https://" + refusedValue + ".example.com/token" },
		"wrong type":           func(key map[string]any) { key["type"] = refusedValue },
	} {
		_, err := rotate(change)
		requireRejection(t, err, ServiceCredentialGoogleKeyInvalid, name)
	}

	google := OAuth2FlavorGoogle
	standard := storedCredentialModes(t)["static confidential"]
	standard.IssuerURI = ""
	converted, err := ServiceCredentialWrite{CredentialSource: CredentialSourceStored, Flavor: &google, Secret: googleKey(t, nil), SecretStated: true}.Apply(standard)
	require.NoError(t, err)
	assert.Equal(t, OAuth2FlavorGoogle, converted.Flavor)
	assert.NotEmpty(t, converted.IssuerURI)
	assert.NotEqual(t, standard.Endpoints, converted.Endpoints)
}

// The key that the Admin API document shows is accepted, so that an operator can start from it.
func TestServiceCredentialWrite_DocumentedGoogleKey(t *testing.T) {
	t.Parallel()
	const documented = `{"type":"service_account","client_id":"100000000000000000001","client_email":"broker@synthetic-project.iam.gserviceaccount.com","token_uri":"https://oauth2.googleapis.com/token","private_key":"synthetic"}`
	stored := storedCredentialModes(t)["google"]
	stored.IssuerURI = ""
	write := ServiceCredentialWrite{CredentialSource: CredentialSourceStored, Secret: NewPlaintextSecret(documented), SecretStated: true}
	proposed, err := write.Apply(stored)
	require.NoError(t, err)
	assert.Equal(t, id.ClientID("100000000000000000001"), proposed.ClientID)

	write.Secret = NewPlaintextSecret(strings.Replace(documented, `"client_email":"broker@synthetic-project.iam.gserviceaccount.com",`, "", 1))
	_, err = write.Apply(stored)
	requireRejection(t, err, ServiceCredentialGoogleKeyInvalid, "client_email")
}

func TestServiceCredentialWrite_Refusals(t *testing.T) {
	t.Parallel()
	type write = ServiceCredentialWrite
	secret := NewPlaintextSecret(refusedValue)
	clientID := id.ClientID("client")
	endpoints := &OAuth2Endpoints{TokenEndpoint: "https://" + refusedValue + ".example.com/token", AuthorizeEndpoint: "https://" + refusedValue + ".example.com/authorize"}
	issuer := new("https://" + refusedValue + ".example.com")
	stored := CredentialSourceStored
	for _, tt := range []struct {
		name, mode string
		write      write
		want       ServiceCredentialRejectionReason
	}{
		{"secret only", "static confidential", write{Secret: secret, SecretStated: true}, ServiceCredentialSourceRequired},
		{"unknown source", "static confidential", write{CredentialSource: refusedValue}, ServiceCredentialModeInvalid},
		{"unknown registration", "static confidential", write{CredentialSource: stored, ClientRegistration: new(ClientRegistration(refusedValue))}, ServiceCredentialModeInvalid},
		{"unknown method", "static confidential", write{CredentialSource: stored, TokenEndpointAuthMethod: new(TokenEndpointAuthMethod(refusedValue))}, ServiceCredentialModeInvalid},
		{"empty method", "static confidential", write{CredentialSource: stored, TokenEndpointAuthMethod: new(TokenEndpointAuthMethod(""))}, ServiceCredentialModeInvalid},
		{"DCR method", "static confidential", write{CredentialSource: stored, ClientID: &clientID, Secret: secret, SecretStated: true, TokenEndpointAuthMethod: new(TokenEndpointAuthMethodClientSecretBasic)}, ServiceCredentialModeInvalid},
		{"empty registration", "static confidential", write{CredentialSource: stored, ClientRegistration: new(ClientRegistration("")), ClientID: new(id.ClientID("client")), Secret: NewPlaintextSecret("secret"), SecretStated: true}, ServiceCredentialModeInvalid},
		{"static with private_key_jwt", "static confidential", write{CredentialSource: stored, ClientRegistration: new(ClientRegistrationStatic), TokenEndpointAuthMethod: new(TokenEndpointAuthMethodPrivateKeyJWT)}, ServiceCredentialModeInvalid},
		{"missing client ID", "static confidential", write{CredentialSource: stored, Secret: secret, SecretStated: true}, ServiceCredentialClientIDRequired},
		{"missing secret", "static confidential", write{CredentialSource: stored, ClientID: &clientID}, ServiceCredentialSecretRequired},
		{"empty secret", "static confidential", write{CredentialSource: stored, ClientID: &clientID, Secret: NewPlaintextSecret(""), SecretStated: true}, ServiceCredentialSecretRequired},
		{"placeholder", "static confidential", write{CredentialSource: stored, ClientID: &clientID, Secret: NewPlaintextSecret("REDACTED"), SecretStated: true}, ServiceCredentialSecretPlaceholder},
		{"secret for a public client", "static public", write{CredentialSource: stored, ClientID: &clientID, Secret: secret, SecretStated: true, TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone)}, ServiceCredentialMemberNotAccepted},
		{"client ID for a hosted client", "cimd public", write{CredentialSource: stored, ClientID: &clientID, ClientRegistration: new(ClientRegistrationCIMD), TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone)}, ServiceCredentialMemberNotAccepted},
		{"filesystem with a secret", "filesystem", write{CredentialSource: CredentialSourceFilesystem, Secret: secret, SecretStated: true}, ServiceCredentialMemberNotAccepted},
		{"filesystem with a null secret", "filesystem", write{CredentialSource: CredentialSourceFilesystem, SecretStated: true}, ServiceCredentialMemberNotAccepted},
		{"filesystem with a null client ID", "filesystem", write{CredentialSource: CredentialSourceFilesystem, ClientID: new(id.ClientID(""))}, ServiceCredentialMemberNotAccepted},
		{"filesystem without canonical ID", "static confidential", write{CredentialSource: CredentialSourceFilesystem}, ServiceCredentialCanonicalIDRequired},
		{"canonical ID with a stored source", "static confidential", write{CredentialSource: stored, ClientID: &clientID, Secret: secret, SecretStated: true, CanonicalID: new("files-b")}, ServiceCredentialCanonicalIDNotAccepted},
		{"invalid canonical ID", "filesystem", write{CredentialSource: CredentialSourceFilesystem, CanonicalID: new(refusedValue + " with spaces")}, ServiceCredentialCanonicalIDInvalid},
		{"destination for a public client", "static public", write{CredentialSource: stored, ClientID: &clientID, TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone), IssuerURI: issuer}, ServiceCredentialDestinationNotAccepted},
		{"endpoints for a hosted client", "cimd public", write{CredentialSource: stored, ClientRegistration: new(ClientRegistrationCIMD), TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone), Endpoints: endpoints}, ServiceCredentialDestinationNotAccepted},
		{"flavor inside the standard family", "static confidential", write{CredentialSource: stored, ClientID: &clientID, Secret: secret, SecretStated: true, Flavor: new(OAuth2FlavorGitHub)}, ServiceCredentialFlavorNotAccepted},
		{"repeated google flavor", "google", write{CredentialSource: stored, Secret: secret, SecretStated: true, Flavor: new(OAuth2FlavorGoogle)}, ServiceCredentialFlavorNotAccepted},
		{"unknown flavor", "static confidential", write{CredentialSource: stored, Flavor: new(OAuth2Flavor(refusedValue))}, ServiceCredentialFlavorNotAccepted},
		{"leaving google without a destination", "google", write{CredentialSource: stored, ClientID: &clientID, Secret: secret, SecretStated: true, Flavor: new(OAuth2FlavorStandard)}, ServiceCredentialDestinationRequired},
		{"leaving google without endpoints", "google", write{CredentialSource: stored, ClientID: &clientID, TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone), Flavor: new(OAuth2FlavorStandard), IssuerURI: issuer}, ServiceCredentialDestinationRequired},
		{"google with a method", "google", write{CredentialSource: stored, ClientID: &clientID, TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone)}, ServiceCredentialModeInvalid},
		{"google key with other endpoints", "google", write{CredentialSource: stored, Secret: googleKey(t, nil), SecretStated: true, Endpoints: endpoints}, ServiceCredentialDestinationInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			current := storedCredentialModes(t)[tt.mode]
			before := current.Copy()
			_, err := tt.write.Apply(current)
			requireRejection(t, err, tt.want, tt.name)
			assert.Equal(t, before, current)
		})
	}
}

func TestServiceCredentialWrite_PlaceholderIsCaseSensitive(t *testing.T) {
	t.Parallel()
	clientID := id.ClientID("client")
	_, err := ServiceCredentialWrite{CredentialSource: CredentialSourceStored, ClientID: &clientID, Secret: NewPlaintextSecret("redacted"), SecretStated: true}.
		Apply(storedCredentialModes(t)["static confidential"])
	require.NoError(t, err)
}

func TestServiceCredentialWrite_LeavesGoogleForEveryTargetMode(t *testing.T) {
	t.Parallel()
	clientID := id.ClientID("client")
	destination := ServiceCredentialWrite{
		CredentialSource: CredentialSourceStored, Flavor: new(OAuth2FlavorStandard), IssuerURI: new("https://target.example.com"),
		Endpoints: &OAuth2Endpoints{TokenEndpoint: "https://target.example.com/token", AuthorizeEndpoint: "https://target.example.com/authorize"},
	}
	for name, change := range map[string]func(*ServiceCredentialWrite){
		"confidential": func(w *ServiceCredentialWrite) {
			w.ClientID, w.Secret, w.SecretStated = &clientID, NewPlaintextSecret("secret"), true
		},
		"public": func(w *ServiceCredentialWrite) {
			w.ClientID, w.TokenEndpointAuthMethod = &clientID, new(TokenEndpointAuthMethodNone)
		},
		"hosted": func(w *ServiceCredentialWrite) { w.TokenEndpointAuthMethod = new(TokenEndpointAuthMethodPrivateKeyJWT) },
		"filesystem": func(w *ServiceCredentialWrite) {
			w.CredentialSource, w.CanonicalID = CredentialSourceFilesystem, new("files-a")
		},
	} {
		t.Run(name, func(t *testing.T) {
			write := destination
			change(&write)
			stored := storedCredentialModes(t)["google"]
			proposed, err := write.Apply(stored)
			require.NoError(t, err)
			require.NoError(t, write.ValidateResolved(proposed, false))
			assert.True(t, write.LeavesGoogle(stored))
			assert.Equal(t, OAuth2FlavorStandard, proposed.Flavor)
			assert.Equal(t, *write.Endpoints, proposed.Endpoints)
			assert.Equal(t, *write.IssuerURI, proposed.IssuerURI)
		})
	}
}

func TestServiceCredentialWrite_ValidateResolved(t *testing.T) {
	t.Parallel()
	clientID := id.ClientID("client")
	write := ServiceCredentialWrite{CredentialSource: CredentialSourceStored, ClientID: &clientID, Secret: NewPlaintextSecret("secret"), SecretStated: true, IssuerURI: new("https://issuer.example.com")}
	for name, change := range map[string]func(*ThirdpartyOAuth2ProviderEntity){
		"no endpoints":          func(e *ThirdpartyOAuth2ProviderEntity) { e.Endpoints = OAuth2Endpoints{} },
		"no authorize endpoint": func(e *ThirdpartyOAuth2ProviderEntity) { e.Endpoints.AuthorizeEndpoint = "" },
		"insecure token endpoint": func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint = "http://" + refusedValue + "/token"
		},
		"insecure issuer": func(e *ThirdpartyOAuth2ProviderEntity) { e.IssuerURI = "http://" + refusedValue },
		"empty issuer":    func(e *ThirdpartyOAuth2ProviderEntity) { e.IssuerURI = "" },
		"no endpoints, discovered": func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints, e.Discovery.EnableDiscovery = OAuth2Endpoints{}, true
		},
	} {
		proposed, err := write.Apply(storedCredentialModes(t)["static confidential"])
		require.NoError(t, err)
		change(proposed)
		requireRejection(t, write.ValidateResolved(proposed, false), ServiceCredentialDestinationInvalid, name)
	}

	public := ServiceCredentialWrite{CredentialSource: CredentialSourceStored, ClientID: &clientID, TokenEndpointAuthMethod: new(TokenEndpointAuthMethodNone)}
	stored := storedCredentialModes(t)["static confidential"]
	stored.Endpoints.TokenEndpoint += "?client_secret=" + refusedValue
	proposed, err := public.Apply(stored)
	require.NoError(t, err)
	requireRejection(t, public.ValidateResolved(proposed, false), ServiceCredentialModeInvalid, "credential in the stored endpoint")
}

func requireRejection(t *testing.T, err error, want ServiceCredentialRejectionReason, name string) {
	t.Helper()
	var rejection *ServiceCredentialRejection
	require.ErrorAs(t, err, &rejection, name)
	assert.Equal(t, want, rejection.Reason, "%s: %v", name, err)
	assert.NotEmpty(t, rejection.Error(), name)
	assert.NotContains(t, rejection.Error(), refusedValue, name)
	assert.Equal(t, want == ServiceCredentialCIMDKeyUnavailable || want == ServiceCredentialSessionsExist, rejection.Reason.IsConflict(), name)
}
