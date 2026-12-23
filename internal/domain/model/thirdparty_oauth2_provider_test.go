package model

import (
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestThirdpartyOAuth2ProviderEntity_Validate(t *testing.T) {
	t.Parallel()
	metadataURL := "https://github.com/.well-known/oauth-authorization-server"

	tests := []struct {
		name    string
		entity  *ThirdpartyOAuth2ProviderEntity
		wantErr string
	}{
		{
			name: "valid entity with plaintext secret",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewPlaintextSecret("super-secret"),
				IssuerURI:   "https://github.com",
				Discovery: DiscoveryConfig{
					EnableDiscovery: true,
					MetadataURL:     &metadataURL,
				},
				Endpoints: OAuth2Endpoints{
					TokenEndpoint:     "https://github.com/login/oauth/access_token",
					AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
				},
				Scopes: []OAuthScope{
					{ScopeValue: "repo", Description: "Full repository access"},
				},
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
			},
			wantErr: "",
		},
		{
			name: "valid entity with encrypted secret",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewEncryptedSecret([]byte{1, 2, 3, 4}),
				IssuerURI:   "https://github.com",
				Discovery:   DiscoveryConfig{EnableDiscovery: true},
				Endpoints: OAuth2Endpoints{
					TokenEndpoint:     "https://github.com/login/oauth/access_token",
					AuthorizeEndpoint: "https://github.com/login/oauth/authorize",
				},
				Scopes: []OAuthScope{
					{ScopeValue: "repo", Description: "Full repository access"},
				},
			},
			wantErr: "",
		},
		{
			name: "missing ID",
			entity: &ThirdpartyOAuth2ProviderEntity{
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewPlaintextSecret("secret"),
				IssuerURI:   "https://github.com",
			},
			wantErr: "provider ID cannot be empty",
		},
		{
			name: "missing display_name",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:        id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				ClientID:  id.ClientID("Iv1.abcd1234"),
				Secret:    NewPlaintextSecret("secret"),
				IssuerURI: "https://github.com",
			},
			wantErr: "display_name is required",
		},
		{
			name: "display_name too long",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewPlaintextSecret("secret"),
				IssuerURI:   "https://github.com",
			},
			wantErr: "display_name exceeds 255 characters",
		},
		{
			name: "missing client_id",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				Secret:      NewPlaintextSecret("secret"),
				IssuerURI:   "https://github.com",
			},
			wantErr: "client_id is required",
		},
		{
			name: "secret in plaintext state with empty value",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewPlaintextSecret(""),
				IssuerURI:   "https://github.com",
			},
			wantErr: "secret plaintext is empty",
		},
		{
			// A zero-value Secret (var s Secret / Secret{}) is the "uninitialized" state
			// described in the Secret type comment. IsPlaintext() returns true for it, so
			// callers who write "if s.IsPlaintext() { use(s.GetPlaintext()) }" would reach
			// GetPlaintext() — which then errors. Validate() must catch this so that an
			// entity that was never given a real secret is always rejected.
			name: "zero-value Secret (uninitialized) is rejected by Validate",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      Secret{}, // var s Secret — not constructed via NewPlaintextSecret
				IssuerURI:   "https://github.com",
			},
			wantErr: "secret plaintext is empty",
		},
		{
			name: "secret in encrypted state with empty ciphertext",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewEncryptedSecret([]byte{}),
				IssuerURI:   "https://github.com",
			},
			wantErr: "secret ciphertext is empty",
		},
		{
			name: "missing issuer_uri",
			entity: &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "GitHub",
				ClientID:    id.ClientID("Iv1.abcd1234"),
				Secret:      NewPlaintextSecret("secret"),
			},
			wantErr: "issuer_uri is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.entity.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForCreate_FlavorDispatch(t *testing.T) {
	t.Parallel()
	// validGoogleServiceAccountJSON is shared with google_service_account_test.go
	// but we redefine it here for independence of test packages (same package, different file).
	googleJSON := `{
  "type": "service_account",
  "project_id": "my-project-123",
  "private_key_id": "key-id-1234",
  "private_key": "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA2a2rwplBQLf0kTmkGp5RJFBpJOFBBhfJmLO0YjCGSLCuoP7\noc5RfakePrivateKeyDataForTestingPurposesOnlyNotRealCryptographicKey\n-----END RSA PRIVATE KEY-----\n",
  "client_email": "my-service@my-project-123.iam.gserviceaccount.com",
  "client_id": "123456789012345678901",
  "auth_uri": "https://accounts.google.com/o/oauth2/auth",
  "token_uri": "https://oauth2.googleapis.com/token",
  "auth_provider_x509_cert_url": "https://www.googleapis.com/oauth2/v1/certs",
  "client_x509_cert_url": "https://www.googleapis.com/robot/v1/metadata/x509/my-service%40my-project-123.iam.gserviceaccount.com"
}`

	tests := []struct {
		name    string
		entity  *ThirdpartyOAuth2ProviderEntity
		wantErr string
	}{
		{
			name: "Flavor google with valid service account JSON credential succeeds",
			entity: &ThirdpartyOAuth2ProviderEntity{
				DisplayName: "Google Service",
				Flavor:      OAuth2FlavorGoogle,
				Secret:      NewPlaintextSecret(googleJSON),
				// client_id and issuer_uri are optional for google flavor
				Discovery: DiscoveryConfig{EnableDiscovery: false},
				Endpoints: OAuth2Endpoints{
					TokenEndpoint:     "https://oauth2.googleapis.com/token",
					AuthorizeEndpoint: "https://accounts.google.com/o/oauth2/auth",
				},
				Scopes: []OAuthScope{{ScopeValue: "https://www.googleapis.com/auth/cloud-platform", Description: "Cloud Platform"}},
			},
			wantErr: "",
		},
		{
			name: "Flavor google with invalid JSON credential returns error",
			entity: &ThirdpartyOAuth2ProviderEntity{
				DisplayName: "Google Service",
				Flavor:      OAuth2FlavorGoogle,
				Secret:      NewPlaintextSecret(`{not valid json}`),
				Scopes:      []OAuthScope{{ScopeValue: "openid", Description: "OpenID"}},
			},
			wantErr: "invalid Google service account JSON",
		},
		{
			name: "Flavor standard with empty credential returns error",
			entity: &ThirdpartyOAuth2ProviderEntity{
				DisplayName: "Standard Service",
				ClientID:    "client-123",
				Flavor:      OAuth2FlavorStandard,
				Secret:      NewPlaintextSecret(""),
				IssuerURI:   "https://issuer.example.com",
				Discovery:   DiscoveryConfig{EnableDiscovery: false},
				Endpoints: OAuth2Endpoints{
					TokenEndpoint:     "https://issuer.example.com/token",
					AuthorizeEndpoint: "https://issuer.example.com/authorize",
				},
				Scopes: []OAuthScope{{ScopeValue: "openid", Description: "OpenID"}},
			},
			wantErr: "client_secret",
		},
		{
			name: "Unknown Flavor returns error",
			entity: &ThirdpartyOAuth2ProviderEntity{
				DisplayName: "Unknown Flavor Service",
				ClientID:    "client-123",
				Flavor:      OAuth2Flavor("azure"),
				Secret:      NewPlaintextSecret("some-secret"),
				IssuerURI:   "https://issuer.example.com",
				Scopes:      []OAuthScope{{ScopeValue: "openid", Description: "OpenID"}},
			},
			wantErr: "oauth2_flavor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.entity.ValidateForCreate(true) // skipHTTPSValidation=true for tests
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForCreateAndUpdate_TokenEndpointAuthMethod(t *testing.T) {
	t.Parallel()
	privateKeyJWT := TokenEndpointAuthMethod("private_key_jwt")

	newConfidentialEntity := func() *ThirdpartyOAuth2ProviderEntity {
		return &ThirdpartyOAuth2ProviderEntity{
			ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
			DisplayName: "Provider",
			ClientID:    "client-id",
			Secret:      NewPlaintextSecret("client-secret"),
			IssuerURI:   "https://issuer.example.com",
			Discovery:   DiscoveryConfig{EnableDiscovery: true},
		}
	}
	newPublicEntity := func() *ThirdpartyOAuth2ProviderEntity {
		entity := newConfidentialEntity()
		entity.TokenEndpointAuthMethod = TokenEndpointAuthMethodNone
		entity.Secret = NewAbsentSecret()
		return entity
	}
	newCIMDConfidentialEntity := func() *ThirdpartyOAuth2ProviderEntity {
		entity := newConfidentialEntity()
		entity.ClientID = ""
		entity.Secret = NewAbsentSecret()
		entity.TokenEndpointAuthMethod = privateKeyJWT
		entity.Discovery = DiscoveryConfig{EnableDiscovery: false}
		entity.Endpoints = OAuth2Endpoints{
			TokenEndpoint:     "https://issuer.example.com/token",
			AuthorizeEndpoint: "https://issuer.example.com/authorize",
		}
		return entity
	}

	tests := []struct {
		name            string
		newEntity       func() *ThirdpartyOAuth2ProviderEntity
		wantErr         string
		wantErrContains string
		assertEntity    func(*testing.T, *ThirdpartyOAuth2ProviderEntity)
	}{
		{
			name:      "accepts a public client without a secret",
			newEntity: newPublicEntity,
		},
		{
			name: "rejects an unknown token endpoint authentication method",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newConfidentialEntity()
				entity.TokenEndpointAuthMethod = "client_secret_basic"
				return entity
			},
			wantErrContains: "token_endpoint_auth_method",
		},
		{
			name: "rejects public Google before credential-derived enrichment",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newPublicEntity()
				entity.Flavor = OAuth2FlavorGoogle
				entity.Secret = NewPlaintextSecret(validGoogleServiceAccountJSON)
				entity.ClientID = "operator-supplied-client-id"
				entity.IssuerURI = ""
				entity.Endpoints = OAuth2Endpoints{
					TokenEndpoint:     "https://operator.example.com/token",
					AuthorizeEndpoint: "https://operator.example.com/authorize",
				}
				return entity
			},
			wantErr: `token_endpoint_auth_method "none" is not supported for the google flavor: the client identifier is derived from the credential document`,
			assertEntity: func(t *testing.T, entity *ThirdpartyOAuth2ProviderEntity) {
				assert.Equal(t, id.ClientID("operator-supplied-client-id"), entity.ClientID)
				assert.Empty(t, entity.IssuerURI)
				assert.Equal(t, OAuth2Endpoints{
					TokenEndpoint:     "https://operator.example.com/token",
					AuthorizeEndpoint: "https://operator.example.com/authorize",
				}, entity.Endpoints)
			},
		},
		{
			name: "rejects a public client with a secret",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newPublicEntity()
				entity.Secret = NewPlaintextSecret("client-secret")
				return entity
			},
			wantErr: `client_secret must not have a non-empty value when token_endpoint_auth_method is "none"`,
		},
		{
			name: "rejects a public client without a client ID",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newPublicEntity()
				entity.ClientID = ""
				return entity
			},
			wantErr: "client_id is required",
		},
		{
			name: "rejects a static confidential client without a secret",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newConfidentialEntity()
				entity.Secret = NewAbsentSecret()
				return entity
			},
			wantErr: "client_secret is required",
		},
		{
			name:      "accepts static confidential client when authentication method is omitted or null",
			newEntity: newConfidentialEntity,
		},
		{
			name:      "accepts CIMD confidential client while client ID awaits broker generation",
			newEntity: newCIMDConfidentialEntity,
			assertEntity: func(t *testing.T, entity *ThirdpartyOAuth2ProviderEntity) {
				assert.Empty(t, entity.ClientID)
				assert.True(t, entity.Secret.IsAbsent())
			},
		},
		{
			name: "rejects CIMD confidential client with a caller-supplied client ID",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newCIMDConfidentialEntity()
				entity.ClientID = "caller-supplied-client-id"
				return entity
			},
			wantErrContains: "client_id",
		},
		{
			name: "rejects CIMD confidential client with a non-empty secret",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newCIMDConfidentialEntity()
				entity.Secret = NewPlaintextSecret("client-secret")
				return entity
			},
			wantErrContains: "client_secret",
		},
		{
			name: "rejects CIMD confidential Google client before credential-derived enrichment",
			newEntity: func() *ThirdpartyOAuth2ProviderEntity {
				entity := newCIMDConfidentialEntity()
				entity.Flavor = OAuth2FlavorGoogle
				return entity
			},
			wantErrContains: "google",
		},
	}

	validations := []struct {
		name     string
		validate func(*ThirdpartyOAuth2ProviderEntity) error
	}{
		{
			name: "create",
			validate: func(entity *ThirdpartyOAuth2ProviderEntity) error {
				return entity.ValidateForCreate(false)
			},
		},
		{
			name: "update",
			validate: func(entity *ThirdpartyOAuth2ProviderEntity) error {
				return entity.ValidateForUpdate(false)
			},
		},
	}

	for _, validation := range validations {
		validation := validation
		t.Run(validation.name, func(t *testing.T) {
			t.Parallel()

			for _, tt := range tests {
				tt := tt
				t.Run(tt.name, func(t *testing.T) {
					entity := tt.newEntity()
					err := validation.validate(entity)
					if tt.wantErr == "" && tt.wantErrContains == "" {
						require.NoError(t, err)
					} else {
						require.Error(t, err)
						if tt.wantErr != "" {
							require.EqualError(t, err, tt.wantErr)
						}
						if tt.wantErrContains != "" {
							require.ErrorContains(t, err, tt.wantErrContains)
						}
					}
					if tt.assertEntity != nil {
						tt.assertEntity(t, entity)
					}
				})
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForCreateAndUpdate_RejectsPublicOutboundCredentials(t *testing.T) {
	t.Parallel()

	newPublicEntity := func(tokenEndpoint string) *ThirdpartyOAuth2ProviderEntity {
		entity := &ThirdpartyOAuth2ProviderEntity{
			ID:                      id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
			DisplayName:             "Provider",
			ClientID:                "client-id",
			Secret:                  NewAbsentSecret(),
			TokenEndpointAuthMethod: TokenEndpointAuthMethodNone,
			IssuerURI:               "https://issuer.example.com",
			Discovery:               DiscoveryConfig{EnableDiscovery: true},
		}
		if tokenEndpoint != "" {
			entity.Discovery.EnableDiscovery = false
			entity.Endpoints = OAuth2Endpoints{
				TokenEndpoint:     tokenEndpoint,
				AuthorizeEndpoint: "https://issuer.example.com/authorize",
			}
		}
		return entity
	}

	tests := []struct {
		name                string
		authorizationParams map[string]string
		tokenEndpoint       string
		wantErr             string
	}{
		{
			name:                "rejects a client assertion authorization parameter",
			authorizationParams: map[string]string{"Client_Assertion": "assertion"},
			wantErr:             "authorization parameter is not allowed for public clients: Client_Assertion",
		},
		{
			name:                "rejects a client assertion type authorization parameter",
			authorizationParams: map[string]string{"CLIENT_ASSERTION_TYPE": "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
			wantErr:             "authorization parameter is not allowed for public clients: CLIENT_ASSERTION_TYPE",
		},
		{
			name:          "rejects token endpoint userinfo",
			tokenEndpoint: "https://username:password@issuer.example.com/token",
			wantErr:       "token_endpoint must not include userinfo for public clients",
		},
		{
			name:          "rejects a token endpoint client secret query parameter",
			tokenEndpoint: "https://issuer.example.com/token?client_secret=secret",
			wantErr:       "token_endpoint must not include client authentication parameter for public clients: client_secret",
		},
		{
			name:          "rejects a token endpoint client assertion query parameter",
			tokenEndpoint: "https://issuer.example.com/token?client_assertion=assertion",
			wantErr:       "token_endpoint must not include client authentication parameter for public clients: client_assertion",
		},
		{
			name:          "rejects a token endpoint malformed query",
			tokenEndpoint: "https://issuer.example.com/token?client_secret=%zz",
			wantErr:       "token_endpoint query parameters are invalid",
		},
	}

	validations := []struct {
		name     string
		validate func(*ThirdpartyOAuth2ProviderEntity) error
	}{
		{name: "create", validate: func(entity *ThirdpartyOAuth2ProviderEntity) error { return entity.ValidateForCreate(false) }},
		{name: "update", validate: func(entity *ThirdpartyOAuth2ProviderEntity) error { return entity.ValidateForUpdate(false) }},
	}
	for _, validation := range validations {
		validation := validation
		t.Run(validation.name, func(t *testing.T) {
			for _, tt := range tests {
				tt := tt
				t.Run(tt.name, func(t *testing.T) {
					entity := newPublicEntity(tt.tokenEndpoint)
					entity.AuthorizationParams = tt.authorizationParams
					require.EqualError(t, validation.validate(entity), tt.wantErr)
				})
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForCreateAndUpdate_RejectsCIMDOutboundCredentials(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                string
		authorizationParams map[string]string
		tokenEndpoint       string
		wantErr             string
	}{
		{name: "client secret authorization parameter", authorizationParams: map[string]string{"client_secret": "secret"}, wantErr: "client_secret"},
		{name: "client assertion authorization parameter", authorizationParams: map[string]string{"Client_Assertion": "assertion"}, wantErr: "Client_Assertion"},
		{name: "client assertion type authorization parameter", authorizationParams: map[string]string{"CLIENT_ASSERTION_TYPE": "type"}, wantErr: "CLIENT_ASSERTION_TYPE"},
		{name: "token endpoint client secret", tokenEndpoint: "https://issuer.example.com/token?client_secret=secret", wantErr: "client_secret"},
		{name: "token endpoint client assertion", tokenEndpoint: "https://issuer.example.com/token?client_assertion=assertion", wantErr: "client_assertion"},
		{name: "token endpoint client assertion type", tokenEndpoint: "https://issuer.example.com/token?CLIENT_ASSERTION_TYPE=type", wantErr: "CLIENT_ASSERTION_TYPE"},
		{name: "token endpoint userinfo", tokenEndpoint: "https://username:password@issuer.example.com/token", wantErr: "userinfo"},
	}

	for _, operation := range []struct {
		name     string
		validate func(*ThirdpartyOAuth2ProviderEntity) error
	}{
		{name: "create", validate: func(entity *ThirdpartyOAuth2ProviderEntity) error { return entity.ValidateForCreate(false) }},
		{name: "update", validate: func(entity *ThirdpartyOAuth2ProviderEntity) error { return entity.ValidateForUpdate(false) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			t.Parallel()
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					endpoint := tt.tokenEndpoint
					if endpoint == "" {
						endpoint = "https://issuer.example.com/token"
					}
					entity := &ThirdpartyOAuth2ProviderEntity{
						ID: id.NewServiceID(), DisplayName: "CIMD Provider", Secret: NewAbsentSecret(),
						TokenEndpointAuthMethod: TokenEndpointAuthMethodPrivateKeyJWT,
						IssuerURI:               "https://issuer.example.com",
						Endpoints:               OAuth2Endpoints{TokenEndpoint: endpoint, AuthorizeEndpoint: "https://issuer.example.com/authorize"},
						AuthorizationParams:     tt.authorizationParams,
					}
					require.ErrorContains(t, operation.validate(entity), tt.wantErr)
				})
			}
		})
	}
}
func TestThirdpartyOAuth2ProviderEntity_ValidateForCreate_AllowsEmptyScopes(t *testing.T) {
	t.Parallel()

	for _, scopes := range [][]OAuthScope{nil, {}} {
		entity := &ThirdpartyOAuth2ProviderEntity{
			DisplayName: "Scope-less provider",
			ClientID:    "scope-less-client",
			Secret:      NewPlaintextSecret("scope-less-secret"),
			IssuerURI:   "https://idp.example.com",
			Discovery:   DiscoveryConfig{EnableDiscovery: false},
			Endpoints: OAuth2Endpoints{
				TokenEndpoint:     "https://idp.example.com/token",
				AuthorizeEndpoint: "https://idp.example.com/authorize",
			},
			Scopes: scopes,
		}

		require.NoError(t, entity.ValidateForCreate(false))
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForUpdate_AllowsEmptyScopes(t *testing.T) {
	t.Parallel()

	for _, scopes := range [][]OAuthScope{nil, {}} {
		entity := &ThirdpartyOAuth2ProviderEntity{
			ID:          id.NewServiceID(),
			DisplayName: "Scope-less provider",
			ClientID:    "scope-less-client",
			Secret:      NewPlaintextSecret("scope-less-secret"),
			IssuerURI:   "https://idp.example.com",
			Discovery:   DiscoveryConfig{EnableDiscovery: false},
			Endpoints: OAuth2Endpoints{
				TokenEndpoint:     "https://idp.example.com/token",
				AuthorizeEndpoint: "https://idp.example.com/authorize",
			},
			Scopes: scopes,
		}

		require.NoError(t, entity.ValidateForUpdate(false))
	}
}

func TestThirdpartyOAuth2ProviderEntity_NormalizeProtectedResources(t *testing.T) {
	t.Parallel()

	t.Run("normalizes each protected resource in place", func(t *testing.T) {
		t.Parallel()

		entity := &ThirdpartyOAuth2ProviderEntity{
			ProtectedResources: []string{
				"https://api.example.com/",
				"https://api.example.com/v1///",
				"https://api.example.com/v2",
			},
		}

		entity.NormalizeProtectedResources()

		assert.Equal(t, []string{
			"https://api.example.com",
			"https://api.example.com/v1",
			"https://api.example.com/v2",
		}, entity.ProtectedResources)
	})

	t.Run("nil slice remains nil", func(t *testing.T) {
		t.Parallel()

		entity := &ThirdpartyOAuth2ProviderEntity{}

		entity.NormalizeProtectedResources()

		assert.Nil(t, entity.ProtectedResources)
	})

	t.Run("empty slice remains empty", func(t *testing.T) {
		t.Parallel()

		entity := &ThirdpartyOAuth2ProviderEntity{ProtectedResources: []string{}}

		entity.NormalizeProtectedResources()

		assert.Empty(t, entity.ProtectedResources)
	})

	t.Run("normalization is idempotent", func(t *testing.T) {
		t.Parallel()

		entity := &ThirdpartyOAuth2ProviderEntity{ProtectedResources: []string{"https://api.example.com///"}}

		entity.NormalizeProtectedResources()
		firstPass := append([]string(nil), entity.ProtectedResources...)
		entity.NormalizeProtectedResources()

		assert.Equal(t, firstPass, entity.ProtectedResources)
	})
}

func TestThirdpartyOAuth2ProviderEntity_AuthorizationParams(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		params map[string]string
		want   string
	}{
		{name: "valid", params: map[string]string{"business_partner_id": "12345"}},
		{name: "blank key", params: map[string]string{" ": "value"}, want: "authorization parameter name cannot be blank"},
		{name: "blank value", params: map[string]string{"name": "\t"}, want: "authorization parameter value cannot be blank"},
		{name: "reserved key", params: map[string]string{"STATE": "value"}, want: "authorization parameter name is reserved"},
		{name: "reserved authorization code", params: map[string]string{"CoDe": "value"}, want: "authorization parameter name is reserved"},
		{name: "reserved grant type", params: map[string]string{"GrAnT_TyPe": "value"}, want: "authorization parameter name is reserved"},
		{name: "reserved PKCE verifier", params: map[string]string{"CODE_VERIFIER": "value"}, want: "authorization parameter name is reserved"},
		{name: "reserved refresh token", params: map[string]string{"REFRESH_TOKEN": "value"}, want: "authorization parameter name is reserved"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAuthorizationParams(tt.params)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForCreate_ValidatesProtectedResources(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		resources []string
		wantErr   string
	}{
		{name: "empty URI", resources: []string{""}, wantErr: "protected_resources[0]: cannot be empty"},
		{name: "whitespace URI", resources: []string{" \t"}, wantErr: "protected_resources[0]: invalid URI"},
		{name: "relative URI", resources: []string{"/v1/orders"}, wantErr: "protected_resources[0]: must be an absolute URL with scheme and host"},
		{name: "malformed URI", resources: []string{"://invalid"}, wantErr: "protected_resources[0]: invalid URI"},
		{name: "absolute URI", resources: []string{"https://api.example.com/v1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entity := &ThirdpartyOAuth2ProviderEntity{
				DisplayName:        "Provider",
				ClientID:           "client-id",
				Secret:             NewPlaintextSecret("secret"),
				IssuerURI:          "https://issuer.example.com",
				Discovery:          DiscoveryConfig{EnableDiscovery: true},
				ProtectedResources: tt.resources,
			}

			err := entity.ValidateForCreate(false)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForCreate_RejectsDuplicateProtectedResources(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		resources []string
		wantErr   string
	}{
		{name: "rejects exact duplicates", resources: []string{"https://api.example.com/v1", "https://api.example.com/v1"}, wantErr: "protected_resources[1]: duplicate resource \"https://api.example.com/v1\""},
		{name: "rejects normalized duplicates", resources: []string{"https://api.example.com/v1", "https://api.example.com/v1/"}, wantErr: "protected_resources[1]: duplicate resource \"https://api.example.com/v1\""},
		{name: "allows distinct resources", resources: []string{"https://api.example.com/v1", "https://api.example.com/v2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entity := &ThirdpartyOAuth2ProviderEntity{
				DisplayName:        "Provider",
				ClientID:           "client-id",
				Secret:             NewPlaintextSecret("secret"),
				IssuerURI:          "https://issuer.example.com",
				Discovery:          DiscoveryConfig{EnableDiscovery: true},
				ProtectedResources: tt.resources,
			}

			err := entity.ValidateForCreate(false)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateForUpdate_ValidatesProtectedResources(t *testing.T) {
	entity := &ThirdpartyOAuth2ProviderEntity{
		ID:                 id.NewServiceID(),
		DisplayName:        "Provider",
		ClientID:           "client-id",
		Secret:             NewPlaintextSecret("secret"),
		IssuerURI:          "https://issuer.example.com",
		Discovery:          DiscoveryConfig{EnableDiscovery: true},
		ProtectedResources: []string{"relative/path"},
	}

	require.ErrorContains(t, entity.ValidateForUpdate(false), "protected_resources[0]: must be an absolute URL with scheme and host")
}

func TestNormalizeAndValidateProtectedResource(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name        string
		resourceURI string
		want        string
		wantErr     string
	}{
		{name: "normalizes trailing slashes", resourceURI: "https://api.example.com/v1///", want: "https://api.example.com/v1"},
		{name: "preserves query and fragment", resourceURI: "https://api.example.com/v1/?page=1#section", want: "https://api.example.com/v1?page=1#section"},
		{name: "rejects empty URI", wantErr: "cannot be empty"},
		{name: "rejects relative URI", resourceURI: "/v1", wantErr: "must be an absolute URL with scheme and host"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			actual, err := NormalizeAndValidateProtectedResource(tt.resourceURI)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, actual)
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ValidateVersion(t *testing.T) {
	entity := &ThirdpartyOAuth2ProviderEntity{
		ID:          id.NewServiceID(),
		DisplayName: "Provider",
		ClientID:    "client-id",
		Secret:      NewPlaintextSecret("secret"),
		IssuerURI:   "https://issuer.example.com",
		Version:     -1,
	}

	require.ErrorContains(t, entity.Validate(), "version cannot be negative")
}

func TestThirdpartyOAuth2ProviderCanonicalIDValidationAndCopy(t *testing.T) {
	canonicalID := "github-service"
	entity := &ThirdpartyOAuth2ProviderEntity{
		ID:          id.NewServiceID(),
		CanonicalID: &canonicalID,
		DisplayName: "GitHub",
		ClientID:    id.ClientID("github-client"),
		Secret:      NewPlaintextSecret("secret"),
		IssuerURI:   "https://github.com",
	}
	require.NoError(t, entity.Validate())

	copy := entity.Copy()
	require.NotNil(t, copy.CanonicalID)
	*copy.CanonicalID = "other-service"
	assert.Equal(t, canonicalID, *entity.CanonicalID)
}

// discoveryEntity is a discovered CIMD configuration before the broker assigns
// its hosted client ID. The issuer, resource, and token audience are distinct.
func discoveryEntity() *ThirdpartyOAuth2ProviderEntity {
	resourceURL := "https://mcp.example.test/mcp"
	return &ThirdpartyOAuth2ProviderEntity{
		ID:                      id.NewServiceID(),
		DisplayName:             "Example MCP",
		Secret:                  NewAbsentSecret(),
		TokenEndpointAuthMethod: TokenEndpointAuthMethodPrivateKeyJWT,
		IssuerURI:               "https://auth.example.test/tenant",
		Discovery: DiscoveryConfig{
			EnableDiscovery: true,
			ResourceURL:     &resourceURL,
			ClientMethod:    ClientBootstrapCIMD,
		},
		Endpoints: OAuth2Endpoints{
			AuthorizeEndpoint: "https://auth.example.test/tenant/authorize",
			TokenEndpoint:     "https://auth.example.test/tenant/token",
			JWKsURI:           "https://auth.example.test/tenant/jwks",
		},
		AuthorizationParams: map[string]string{"resource": resourceURL},
	}
}

func TestThirdpartyOAuth2ProviderEntity_DiscoveredIssuerAndEndpoints(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		change  func(*ThirdpartyOAuth2ProviderEntity)
		wantErr string
	}{
		{name: "valid discovered issuer and endpoints", change: func(*ThirdpartyOAuth2ProviderEntity) {}},
		{name: "selected issuer is required", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.IssuerURI = ""
		}, wantErr: "issuer_uri"},
		{name: "issuer may not be a lookalike with a query", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.IssuerURI += "?tenant=other"
		}, wantErr: "issuer_uri"},
		{name: "issuer may not include userinfo", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.IssuerURI = "https://admin@auth.example.test/tenant"
		}, wantErr: "issuer_uri"},
		{name: "issuer may not include a fragment", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.IssuerURI += "#tenant"
		}, wantErr: "issuer_uri"},
		{name: "issuer must be public HTTPS even in test mode", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.IssuerURI = "http://auth.example.test/tenant"
		}, wantErr: "issuer_uri"},
		{name: "issuer cannot point at a private address", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.IssuerURI = "https://192.168.1.10/tenant"
		}, wantErr: "issuer_uri"},
		{name: "authorization endpoint is required", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.AuthorizeEndpoint = ""
		}, wantErr: "authorize_endpoint"},
		{name: "authorization endpoint must be HTTPS", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.AuthorizeEndpoint = "http://auth.example.test/authorize"
		}, wantErr: "authorize_endpoint"},
		{name: "authorization endpoint cannot point at a private address", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.AuthorizeEndpoint = "https://192.168.1.10/authorize"
		}, wantErr: "authorize_endpoint"},
		{name: "authorization endpoint cannot contain userinfo", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.AuthorizeEndpoint = "https://user@auth.example.test/authorize"
		}, wantErr: "authorize_endpoint"},
		{name: "authorization endpoint cannot contain a fragment", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.AuthorizeEndpoint += "#fragment"
		}, wantErr: "authorize_endpoint"},
		{name: "token endpoint is required", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint = ""
		}, wantErr: "token_endpoint"},
		{name: "token endpoint must be HTTPS", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint = "http://auth.example.test/token"
		}, wantErr: "token_endpoint"},
		{name: "token endpoint cannot point at a private address", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint = "https://192.168.1.10/token"
		}, wantErr: "token_endpoint"},
		{name: "token endpoint cannot include a resource query", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint += "?resource=https%3A%2F%2Fother.example.test"
		}, wantErr: "resource"},
		{name: "token endpoint cannot contain a fragment", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.TokenEndpoint += "#fragment"
		}, wantErr: "token_endpoint"},
		{name: "JWKs URI is optional", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.JWKsURI = ""
		}},
		{name: "JWKs URI must be HTTPS when present", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.JWKsURI = "http://auth.example.test/jwks"
		}, wantErr: "jwks_uri"},
		{name: "JWKs URI cannot contain userinfo", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.JWKsURI = "https://user@auth.example.test/jwks"
		}, wantErr: "jwks_uri"},
		{name: "JWKs URI cannot point at loopback", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.JWKsURI = "https://127.0.0.1/jwks"
		}, wantErr: "jwks_uri"},
		{name: "JWKs URI cannot contain a fragment", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Endpoints.JWKsURI += "#fragment"
		}, wantErr: "jwks_uri"},
	}
	for _, operation := range []struct {
		name     string
		validate func(*ThirdpartyOAuth2ProviderEntity) error
	}{
		{name: "create", validate: func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForCreate(true) }},
		{name: "update", validate: func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForUpdate(true) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					e := discoveryEntity()
					tc.change(e)
					err := operation.validate(e)
					if tc.wantErr != "" {
						require.ErrorContains(t, err, tc.wantErr)
						return
					}
					require.NoError(t, err)
				})
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_DiscoveryResourceState(t *testing.T) {
	t.Parallel()
	resourceURL := "https://mcp.example.test/mcp"
	tests := []struct {
		name    string
		change  func(*ThirdpartyOAuth2ProviderEntity)
		wantErr string
	}{
		{name: "derived resource is the verified discovery URL", change: func(*ThirdpartyOAuth2ProviderEntity) {}},
		{name: "derived resource cannot silently target another audience", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.AuthorizationParams["resource"] = "https://other.example.test/api"
		}, wantErr: "resource"},
		{name: "selected discovery must have an effective resource", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			delete(e.AuthorizationParams, "resource")
		}, wantErr: "resource"},
		{name: "explicit resource can differ from the discovery source", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ResourceExplicit = true
			e.AuthorizationParams["resource"] = "https://api.example.test/data"
		}},
		{name: "explicit absolute non-HTTP URI is permitted", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ResourceExplicit = true
			e.AuthorizationParams["resource"] = "urn:example:audience:42"
		}},
		{name: "explicit resource cannot be relative", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ResourceExplicit = true
			e.AuthorizationParams["resource"] = "/data"
		}, wantErr: "resource"},
		{name: "explicit resource cannot contain a fragment", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ResourceExplicit = true
			e.AuthorizationParams["resource"] = "https://api.example.test/data#section"
		}, wantErr: "resource"},
		{name: "explicit resource cannot be blank", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ResourceExplicit = true
			e.AuthorizationParams["resource"] = "\t"
		}, wantErr: "blank"},
	}
	for _, operation := range []struct {
		name     string
		validate func(*ThirdpartyOAuth2ProviderEntity) error
	}{
		{name: "create", validate: func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForCreate(false) }},
		{name: "update", validate: func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForUpdate(false) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					e := discoveryEntity()
					e.ProtectedResources = []string{"https://owned.example.test/records"}
					e.AuthorizationParams["locale"] = "en"
					tc.change(e)
					err := operation.validate(e)
					if tc.wantErr != "" {
						require.ErrorContains(t, err, tc.wantErr)
						return
					}
					require.NoError(t, err)
					assert.Equal(t, resourceURL, *e.Discovery.ResourceURL)
					assert.Equal(t, "en", e.AuthorizationParams["locale"])
					assert.Equal(t, []string{"https://owned.example.test/records"}, e.ProtectedResources)
				})
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ManualAndDirectMetadataCompatibility(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*ThirdpartyOAuth2ProviderEntity)
	}{
		{name: "manual endpoints keep existing resource parameter behavior", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.AuthorizationParams = map[string]string{"resource": "provider-specific-resource"}
		}},
		{name: "direct authorization-server metadata needs no resource or explicit endpoints", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			metadataURL := "https://auth.example.test/.well-known/oauth-authorization-server/tenant"
			e.Discovery = DiscoveryConfig{EnableDiscovery: true, MetadataURL: &metadataURL}
			e.Endpoints = OAuth2Endpoints{}
		}},
		{name: "legacy issuer-based discovery needs no resource", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Discovery.EnableDiscovery = true
			e.Endpoints = OAuth2Endpoints{}
		}},
		{name: "direct metadata retains existing localhost test-mode allowance", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			metadataURL := "http://localhost:9080/.well-known/oauth-authorization-server"
			e.Discovery = DiscoveryConfig{EnableDiscovery: true, MetadataURL: &metadataURL}
			e.Endpoints = OAuth2Endpoints{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, operation := range []struct {
				name     string
				validate func(*ThirdpartyOAuth2ProviderEntity) error
			}{
				{name: "create", validate: func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForCreate(true) }},
				{name: "update", validate: func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForUpdate(true) }},
			} {
				t.Run(operation.name, func(t *testing.T) {
					t.Parallel()
					e := &ThirdpartyOAuth2ProviderEntity{
						ID:          id.NewServiceID(),
						DisplayName: "Manual provider",
						ClientID:    "existing-client",
						Secret:      NewPlaintextSecret("existing-secret"),
						IssuerURI:   "https://auth.example.test/tenant",
						Endpoints: OAuth2Endpoints{
							AuthorizeEndpoint: "https://auth.example.test/tenant/authorize",
							TokenEndpoint:     "https://auth.example.test/tenant/token",
						},
					}
					tc.change(e)
					require.NoError(t, operation.validate(e))
				})
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_CopyDiscoveryValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*ThirdpartyOAuth2ProviderEntity)
	}{
		{name: "derived discovery resource", change: func(*ThirdpartyOAuth2ProviderEntity) {}},
		{name: "explicit audience separate from resource source and ownership", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ResourceExplicit = true
			e.AuthorizationParams["resource"] = "https://api.example.test/data"
			e.ProtectedResources = []string{"https://owned.example.test/records"}
		}},
		{name: "direct metadata URL", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			metadataURL := "https://auth.example.test/.well-known/oauth-authorization-server/tenant"
			e.Discovery = DiscoveryConfig{EnableDiscovery: true, MetadataURL: &metadataURL}
			e.ResourceExplicit = false
			e.AuthorizationParams = nil
		}},
		{name: "nullable fields stay nil", change: func(e *ThirdpartyOAuth2ProviderEntity) {
			e.Discovery = DiscoveryConfig{}
			e.DiscoveryStatus = DiscoveryStatus{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			attempt := time.Date(2026, time.October, 7, 10, 0, 0, 0, time.UTC)
			success := attempt.Add(-time.Hour)
			reason := "authorization_server_metadata_invalid"
			e := discoveryEntity()
			e.DiscoveryStatus = DiscoveryStatus{
				LastAttemptAt: &attempt, LastSuccessAt: &success, FailureReason: &reason,
			}
			tc.change(e)
			original := e.Copy()
			copied := e.Copy()
			require.Equal(t, original.Discovery, copied.Discovery)
			require.Equal(t, original.DiscoveryStatus, copied.DiscoveryStatus)
			assert.Equal(t, original.ResourceExplicit, copied.ResourceExplicit)
			assert.Equal(t, original.AuthorizationParams, copied.AuthorizationParams)
			assert.Equal(t, original.ProtectedResources, copied.ProtectedResources)

			if e.Discovery.ResourceURL != nil {
				*e.Discovery.ResourceURL = "https://mcp.example.test/changed"
				assert.Equal(t, *original.Discovery.ResourceURL, *copied.Discovery.ResourceURL)
				*copied.Discovery.ResourceURL = "https://mcp.example.test/copied"
				assert.Equal(t, "https://mcp.example.test/changed", *e.Discovery.ResourceURL)
			} else {
				assert.Nil(t, copied.Discovery.ResourceURL)
			}
			if e.Discovery.MetadataURL != nil {
				*e.Discovery.MetadataURL = "https://auth.example.test/changed"
				assert.Equal(t, *original.Discovery.MetadataURL, *copied.Discovery.MetadataURL)
				*copied.Discovery.MetadataURL = "https://auth.example.test/copied"
				assert.Equal(t, "https://auth.example.test/changed", *e.Discovery.MetadataURL)
			} else {
				assert.Nil(t, copied.Discovery.MetadataURL)
			}
			if e.DiscoveryStatus.LastAttemptAt != nil {
				*e.DiscoveryStatus.LastAttemptAt = e.DiscoveryStatus.LastAttemptAt.Add(time.Minute)
				*e.DiscoveryStatus.LastSuccessAt = e.DiscoveryStatus.LastSuccessAt.Add(time.Minute)
				*e.DiscoveryStatus.FailureReason = "resource_mismatch"
				assert.Equal(t, *original.DiscoveryStatus.LastAttemptAt, *copied.DiscoveryStatus.LastAttemptAt)
				assert.Equal(t, *original.DiscoveryStatus.LastSuccessAt, *copied.DiscoveryStatus.LastSuccessAt)
				assert.Equal(t, *original.DiscoveryStatus.FailureReason, *copied.DiscoveryStatus.FailureReason)
				*copied.DiscoveryStatus.FailureReason = "issuer_mismatch"
				assert.Equal(t, "resource_mismatch", *e.DiscoveryStatus.FailureReason)
			} else {
				assert.Nil(t, copied.DiscoveryStatus.LastAttemptAt)
				assert.Nil(t, copied.DiscoveryStatus.LastSuccessAt)
				assert.Nil(t, copied.DiscoveryStatus.FailureReason)
			}
			if e.AuthorizationParams != nil {
				copied.AuthorizationParams["resource"] = "https://new.example.test/audience"
				assert.Equal(t, original.AuthorizationParams["resource"], e.AuthorizationParams["resource"])
			}
			if e.ProtectedResources != nil {
				copied.ProtectedResources[0] = "https://new.example.test/owned"
				assert.Equal(t, original.ProtectedResources, e.ProtectedResources)
			}
		})
	}
}

// A persisted public DCR service avoids the pre-registration CIMD state used by
// discoveryEntity, so the repository validator can check stored state.
func storedDiscoveryEntity() *ThirdpartyOAuth2ProviderEntity {
	e := discoveryEntity()
	e.ClientID = "registered-client"
	e.Discovery.ClientMethod = ClientBootstrapDCR
	e.TokenEndpointAuthMethod = TokenEndpointAuthMethodNone
	success := time.Date(2026, time.October, 7, 10, 0, 0, 0, time.UTC)
	e.DiscoveryStatus = DiscoveryStatus{LastAttemptAt: &success, LastSuccessAt: &success}
	return e
}

func TestThirdpartyOAuth2ProviderEntity_StoredDiscoveryStatusInvariants(t *testing.T) {
	t.Parallel()
	success := time.Date(2026, time.October, 7, 10, 0, 0, 0, time.UTC)
	later := success.Add(time.Hour)
	earlier := success.Add(-time.Minute)
	reason := "authorization_server_metadata_invalid"
	unsafeReason := "provider returned secret=credential"

	for _, tc := range []struct {
		name    string
		manual  bool
		status  DiscoveryStatus
		wantErr bool
	}{
		{name: "manual service has nullable timestamps and reason", manual: true},
		{name: "discovery success has equal timestamps", status: DiscoveryStatus{LastAttemptAt: &success, LastSuccessAt: &success}},
		{name: "failed refresh retains earlier success", status: DiscoveryStatus{LastAttemptAt: &later, LastSuccessAt: &success, FailureReason: &reason}},
		{name: "manual service cannot retain discovery status", manual: true, status: DiscoveryStatus{LastAttemptAt: &success, LastSuccessAt: &success}, wantErr: true},
		{name: "discovered service needs attempt timestamp", status: DiscoveryStatus{LastSuccessAt: &success}, wantErr: true},
		{name: "discovered service needs last success timestamp", status: DiscoveryStatus{LastAttemptAt: &success}, wantErr: true},
		{name: "successful attempt cannot be newer than last success", status: DiscoveryStatus{LastAttemptAt: &later, LastSuccessAt: &success}, wantErr: true},
		{name: "failed attempt must strictly follow last success", status: DiscoveryStatus{LastAttemptAt: &success, LastSuccessAt: &success, FailureReason: &reason}, wantErr: true},
		{name: "failed attempt cannot precede last success", status: DiscoveryStatus{LastAttemptAt: &earlier, LastSuccessAt: &success, FailureReason: &reason}, wantErr: true},
		{name: "failure reason must be a safe code", status: DiscoveryStatus{LastAttemptAt: &later, LastSuccessAt: &success, FailureReason: &unsafeReason}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := storedDiscoveryEntity()
			if tc.manual {
				e.Discovery = DiscoveryConfig{}
			}
			e.DiscoveryStatus = tc.status
			err := e.ValidateStoredClientAuthentication()
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_EffectiveResourceAfterSourceChange(t *testing.T) {
	t.Parallel()

	newURL := "https://mcp.example.test/new-resource"
	override := "https://api.example.test/audience"
	for _, tc := range []struct {
		name        string
		wasExplicit bool
		explicit    bool
		resource    string
		wantErr     bool
	}{
		{name: "derived audience follows the newly verified source", resource: newURL},
		{name: "stale derived audience cannot target the old source", resource: "https://mcp.example.test/mcp", wantErr: true},
		{name: "explicit audience survives a source change", explicit: true, resource: override},
		{name: "clearing override restores the newly verified source", wasExplicit: true, resource: newURL},
		{name: "cleared override cannot retain the former audience", wasExplicit: true, resource: override, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := storedDiscoveryEntity()
			if tc.wasExplicit || tc.explicit {
				e.ResourceExplicit = true
				e.AuthorizationParams["resource"] = override
			}
			require.NoError(t, e.Validate(), "previous active configuration must be valid")
			e.Discovery.ResourceURL = &newURL
			e.ResourceExplicit = tc.explicit
			e.AuthorizationParams["resource"] = tc.resource
			err := e.Validate()
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ClientRegistrationRequests(t *testing.T) {
	t.Parallel()
	newEntity := func() *ThirdpartyOAuth2ProviderEntity {
		return &ThirdpartyOAuth2ProviderEntity{
			ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
			DisplayName: "Provider",
			ClientID:    "operator-client",
			Secret:      NewPlaintextSecret("client-secret"),
			IssuerURI:   "https://issuer.example.com",
			Discovery:   DiscoveryConfig{EnableDiscovery: true},
		}
	}
	for _, operation := range []struct {
		name     string
		validate func(*ThirdpartyOAuth2ProviderEntity) error
	}{
		{"create", func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForCreate(false) }},
		{"update", func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForUpdate(false) }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			for _, tc := range []struct {
				name         string
				registration ClientRegistration
				provided     bool
				method       TokenEndpointAuthMethod
				want         ClientRegistration
				wantErr      string
			}{
				{"static confidential", ClientRegistrationStatic, true, "", ClientRegistrationStatic, ""},
				{"static public", ClientRegistrationStatic, true, TokenEndpointAuthMethodNone, ClientRegistrationStatic, ""},
				{"CIMD confidential", ClientRegistrationCIMD, true, TokenEndpointAuthMethodPrivateKeyJWT, ClientRegistrationCIMD, ""},
				{"CIMD public", ClientRegistrationCIMD, true, TokenEndpointAuthMethodNone, ClientRegistrationCIMD, ""},
				{"static private key", ClientRegistrationStatic, true, TokenEndpointAuthMethodPrivateKeyJWT, ClientRegistrationStatic, "client_registration"},
				{"CIMD shared secret", ClientRegistrationCIMD, true, "", ClientRegistrationCIMD, "client_registration"},
				{"omitted confidential", "", false, "", ClientRegistrationStatic, ""},
				{"omitted public", "", false, TokenEndpointAuthMethodNone, ClientRegistrationStatic, ""},
				{"omitted private key", "", false, TokenEndpointAuthMethodPrivateKeyJWT, ClientRegistrationCIMD, ""},
				{"explicit null", "", true, TokenEndpointAuthMethodNone, "", "client_registration"},
				{"explicit empty", "", true, TokenEndpointAuthMethodNone, "", "client_registration"},
				{"unknown", "dynamic", true, TokenEndpointAuthMethodNone, "dynamic", "client_registration"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					e := newEntity()
					e.ClientRegistration, e.ClientRegistrationProvided = tc.registration, tc.provided
					e.TokenEndpointAuthMethod = tc.method
					if tc.method != "" {
						e.Secret = NewAbsentSecret()
					}
					if tc.method == TokenEndpointAuthMethodPrivateKeyJWT || tc.registration == ClientRegistrationCIMD && tc.method == TokenEndpointAuthMethodNone {
						e.ClientID = ""
					}
					originalID, originalSecret := e.ClientID, e.Secret
					err := operation.validate(e)
					if tc.wantErr != "" {
						require.ErrorContains(t, err, tc.wantErr)
						require.Equal(t, originalID, e.ClientID)
						require.Equal(t, originalSecret, e.Secret)
					} else {
						require.NoError(t, err)
					}
					require.Equal(t, tc.want, e.ClientRegistration)
				})
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_CIMDPublicRejectsCallerCredentials(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		clientID id.ClientID
		secret   Secret
		wantErr  string
	}{
		{"client ID", "operator-client", NewAbsentSecret(), "client_id"},
		{"client secret", "", NewPlaintextSecret("secret"), "client_secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "Provider", ClientRegistration: ClientRegistrationCIMD,
				ClientRegistrationProvided: true, TokenEndpointAuthMethod: TokenEndpointAuthMethodNone,
				ClientID: tc.clientID, Secret: tc.secret, IssuerURI: "https://issuer.example.com",
				Discovery: DiscoveryConfig{EnableDiscovery: true},
			}
			for _, validate := range []func(*ThirdpartyOAuth2ProviderEntity) error{
				func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForCreate(false) },
				func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForUpdate(false) },
			} {
				require.ErrorContains(t, validate(e), tc.wantErr)
				require.Equal(t, tc.clientID, e.ClientID)
				require.Equal(t, tc.secret, e.Secret)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_ClientRegistrationRestrictions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		configure func(*ThirdpartyOAuth2ProviderEntity)
	}{
		{"google", func(e *ThirdpartyOAuth2ProviderEntity) { e.Flavor = OAuth2FlavorGoogle }},
		{"filesystem", func(e *ThirdpartyOAuth2ProviderEntity) {
			e.CredentialSource = CredentialSourceFilesystem
			e.Secret = NewAbsentSecret()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &ThirdpartyOAuth2ProviderEntity{
				ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
				DisplayName: "Provider", ClientRegistration: ClientRegistrationCIMD,
				ClientRegistrationProvided: true, TokenEndpointAuthMethod: TokenEndpointAuthMethodNone,
				Secret: NewAbsentSecret(), IssuerURI: "https://issuer.example.com",
				Discovery: DiscoveryConfig{EnableDiscovery: true},
			}
			tc.configure(e)
			for _, validate := range []func(*ThirdpartyOAuth2ProviderEntity) error{
				func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForCreate(false) },
				func(e *ThirdpartyOAuth2ProviderEntity) error { return e.ValidateForUpdate(false) },
			} {
				require.ErrorContains(t, validate(e), "client_registration")
				require.Equal(t, ClientRegistrationCIMD, e.ClientRegistration)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_DiscoveryRejectsClientRegistration(t *testing.T) {
	t.Parallel()
	for _, registration := range []ClientRegistration{ClientRegistrationStatic, ClientRegistrationCIMD, ""} {
		e := discoveryEntity()
		e.Discovery.ClientMethod = ""
		e.TokenEndpointAuthMethod = ""
		e.ClientRegistration, e.ClientRegistrationProvided = registration, true
		require.ErrorContains(t, e.ValidateDiscoveryRequest(), "client_registration")
		require.Equal(t, registration, e.ClientRegistration)
	}
}

func TestThirdpartyOAuth2ProviderEntity_StoredClientRegistrationConsistency(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		registration ClientRegistration
		method       TokenEndpointAuthMethod
		clientMethod ClientBootstrapMethod
		secret       bool
		filesystem   bool
		valid        bool
	}{
		{"static public", ClientRegistrationStatic, TokenEndpointAuthMethodNone, "", false, false, true},
		{"CIMD public", ClientRegistrationCIMD, TokenEndpointAuthMethodNone, "", false, false, true},
		{"CIMD confidential", ClientRegistrationCIMD, TokenEndpointAuthMethodPrivateKeyJWT, "", false, false, true},
		{"missing registration resolves", "", TokenEndpointAuthMethodPrivateKeyJWT, "", false, false, true},
		{"static with private key", ClientRegistrationStatic, TokenEndpointAuthMethodPrivateKeyJWT, "", false, false, false},
		{"CIMD with shared secret", ClientRegistrationCIMD, "", "", true, false, false},
		{"CIMD public with secret", ClientRegistrationCIMD, TokenEndpointAuthMethodNone, "", true, false, false},
		{"CIMD filesystem", ClientRegistrationCIMD, "", "", false, true, false},
		{"static hosted discovery", ClientRegistrationStatic, TokenEndpointAuthMethodPrivateKeyJWT, ClientBootstrapCIMD, false, false, false},
		{"CIMD DCR discovery", ClientRegistrationCIMD, TokenEndpointAuthMethodNone, ClientBootstrapDCR, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := storedDiscoveryEntity()
			if tc.clientMethod == "" {
				e.Discovery = DiscoveryConfig{}
				e.DiscoveryStatus = DiscoveryStatus{}
			}
			e.ClientRegistration = tc.registration
			e.TokenEndpointAuthMethod = tc.method
			e.Discovery.ClientMethod = tc.clientMethod
			e.Secret = NewAbsentSecret()
			e.ClientID = "https://broker.example/.well-known/oauth-client/650e8400-e29b-41d4-a716-446655440001"
			if tc.secret {
				e.Secret = NewEncryptedSecret([]byte("ciphertext"))
			}
			if tc.filesystem {
				e.CredentialSource = CredentialSourceFilesystem
			}
			before := e.ClientRegistration
			err := e.ValidateStoredClientAuthentication()
			if tc.valid {
				require.NoError(t, err)
				if before == "" {
					require.Equal(t, ClientRegistrationCIMD, e.ClientRegistration)
				}
			} else {
				require.Error(t, err)
				require.Equal(t, before, e.ClientRegistration)
			}
		})
	}
}

func TestEffectiveClientIDChange(t *testing.T) {
	serviceID := id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010")
	cimdID, err := CIMDClientID("https://broker.example.test", serviceID)
	require.NoError(t, err)
	stored := func(clientID id.ClientID, mutate ...func(*ThirdpartyOAuth2ProviderEntity)) *ThirdpartyOAuth2ProviderEntity {
		entity := &ThirdpartyOAuth2ProviderEntity{
			ID:                 serviceID,
			DisplayName:        "Acme CRM",
			ClientID:           clientID,
			Secret:             NewPlaintextSecret("secret-1"),
			CredentialSource:   CredentialSourceStored,
			ClientRegistration: ClientRegistrationStatic,
			Scopes:             []OAuthScope{{ScopeValue: "crm.read"}},
			Version:            3,
		}
		for _, apply := range mutate {
			apply(entity)
		}
		return entity
	}
	filesystem := func() *ThirdpartyOAuth2ProviderEntity {
		return &ThirdpartyOAuth2ProviderEntity{ID: serviceID, CredentialSource: CredentialSourceFilesystem, Secret: NewAbsentSecret()}
	}
	cimd := func(entity *ThirdpartyOAuth2ProviderEntity) {
		entity.ClientRegistration = ClientRegistrationCIMD
		entity.TokenEndpointAuthMethod = TokenEndpointAuthMethodPrivateKeyJWT
		entity.Secret = NewAbsentSecret()
	}

	tests := []struct {
		name        string
		previous    *ThirdpartyOAuth2ProviderEntity
		proposed    *ThirdpartyOAuth2ProviderEntity
		wantChanged bool
		wantCurrent id.ClientID
	}{
		{"stored A to B", stored("client-a"), stored("client-b"), true, "client-b"},
		{"repeated client ID A", stored("client-a"), stored("client-a"), false, "client-a"},
		{"static to cimd with a different derived client ID", stored("client-a"), stored(cimdID, cimd), true, cimdID},
		{"cimd to static with a different operator client ID", stored(cimdID, cimd), stored("client-a"), true, "client-a"},
		{"static already using the derived CIMD URL switched to cimd", stored(cimdID), stored(cimdID, cimd), false, cimdID},
		{"filesystem to stored", filesystem(), stored("client-b"), true, "client-b"},
		{"stored to filesystem", stored("client-a"), filesystem(), false, ""},
		{"filesystem to filesystem", filesystem(), filesystem(), false, ""},
		{"secret rotation", stored("client-a"), stored("client-a", func(e *ThirdpartyOAuth2ProviderEntity) { e.Secret = NewPlaintextSecret("secret-2") }), false, "client-a"},
		{"icon change", stored("client-a"), stored("client-a", func(e *ThirdpartyOAuth2ProviderEntity) { icon := "<svg/>"; e.IconSVG = &icon }), false, "client-a"},
		{"scope change", stored("client-a"), stored("client-a", func(e *ThirdpartyOAuth2ProviderEntity) { e.Scopes = []OAuthScope{{ScopeValue: "crm.write"}} }), false, "client-a"},
		{"metadata change", stored("client-a"), stored("client-a", func(e *ThirdpartyOAuth2ProviderEntity) {
			e.ObjectMetadata = RestoreObjectMetadata(map[string]string{"tier": "gold"}, nil)
		}), false, "client-a"},
		{"protected-resource change", stored("client-a"), stored("client-a", func(e *ThirdpartyOAuth2ProviderEntity) { e.ProtectedResources = []string{"https://api.example.test"} }), false, "client-a"},
		{"discovery status change", stored("client-a"), stored("client-a", func(e *ThirdpartyOAuth2ProviderEntity) {
			reason := "metadata_unavailable"
			e.DiscoveryStatus = DiscoveryStatus{FailureReason: &reason}
		}), false, "client-a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			current, changed := EffectiveClientIDChange(tc.previous, tc.proposed)
			assert.Equal(t, tc.wantChanged, changed)
			if tc.wantChanged {
				assert.Equal(t, tc.wantCurrent, current)
			}
		})
	}
}

func TestThirdpartyOAuth2ProviderEntity_CopyKeepsClientIdentityEpoch(t *testing.T) {
	entity := &ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), ClientIdentityEpoch: 3}

	assert.Equal(t, int64(3), entity.Copy().ClientIdentityEpoch)
}

// credentialModeEntities builds one valid service for each credential mode. Discovery-backed
// services have a CIMD and a DCR form.
func credentialModeEntities() map[string]func() *ThirdpartyOAuth2ProviderEntity {
	static := func() *ThirdpartyOAuth2ProviderEntity {
		return &ThirdpartyOAuth2ProviderEntity{
			ID:          id.MustParseServiceID("650e8400-e29b-41d4-a716-446655440001"),
			DisplayName: "Provider",
			ClientID:    "client-id",
			Secret:      NewPlaintextSecret("client-secret"),
			IssuerURI:   "https://issuer.example.com",
			Endpoints: OAuth2Endpoints{
				TokenEndpoint:     "https://issuer.example.com/token",
				AuthorizeEndpoint: "https://issuer.example.com/authorize",
			},
		}
	}
	secretless := func(method TokenEndpointAuthMethod, registration ClientRegistration, clientID id.ClientID) *ThirdpartyOAuth2ProviderEntity {
		entity := static()
		entity.Secret = NewAbsentSecret()
		entity.TokenEndpointAuthMethod = method
		entity.ClientRegistration = registration
		entity.ClientID = clientID
		return entity
	}
	return map[string]func() *ThirdpartyOAuth2ProviderEntity{
		"static confidential": static,
		"static public": func() *ThirdpartyOAuth2ProviderEntity {
			return secretless(TokenEndpointAuthMethodNone, ClientRegistrationStatic, "client-id")
		},
		"cimd confidential": func() *ThirdpartyOAuth2ProviderEntity {
			return secretless(TokenEndpointAuthMethodPrivateKeyJWT, ClientRegistrationCIMD, "")
		},
		"cimd public": func() *ThirdpartyOAuth2ProviderEntity {
			return secretless(TokenEndpointAuthMethodNone, ClientRegistrationCIMD, "")
		},
		"google": func() *ThirdpartyOAuth2ProviderEntity {
			entity := static()
			entity.Flavor = OAuth2FlavorGoogle
			entity.Secret = NewPlaintextSecret(validGoogleServiceAccountJSON)
			entity.ClientID, entity.IssuerURI, entity.Endpoints = "", "", OAuth2Endpoints{}
			return entity
		},
		"filesystem": func() *ThirdpartyOAuth2ProviderEntity {
			entity := secretless("", ClientRegistrationStatic, "")
			canonicalID := "mounted-service"
			entity.CanonicalID = &canonicalID
			entity.CredentialSource = CredentialSourceFilesystem
			return entity
		},
		"discovery cimd": discoveryEntity,
		"discovery dcr": func() *ThirdpartyOAuth2ProviderEntity {
			entity := discoveryEntity()
			entity.Discovery.ClientMethod = ClientBootstrapDCR
			entity.ClientID = "registered-client"
			entity.Secret = NewPlaintextSecret("registered-secret")
			entity.TokenEndpointAuthMethod = TokenEndpointAuthMethodClientSecretBasic
			return entity
		},
	}
}

func TestThirdpartyOAuth2ProviderEntity_CredentialModeRules(t *testing.T) {
	t.Parallel()

	type entity = ThirdpartyOAuth2ProviderEntity
	valid := func(*entity) {}
	tests := []struct {
		mode, name string
		change     func(*entity)
		wantCreate string
		wantUpdate string
	}{
		{"static confidential", "valid", valid, "", ""},
		{"static confidential", "absent secret", func(e *entity) { e.Secret = NewAbsentSecret() },
			"client_secret is required", "client_secret is required"},
		{"static confidential", "encrypted secret", func(e *entity) { e.Secret = NewEncryptedSecret([]byte("ciphertext")) },
			"client_secret is required for create", "client_secret is required for update"},
		{"static confidential", "empty secret", func(e *entity) { e.Secret = NewPlaintextSecret("") },
			"client_secret is required", "client_secret is required"},
		{"static confidential", "missing client ID", func(e *entity) { e.ClientID = "" },
			"client_id is required", "client_id is required"},
		{"static confidential", "unknown credential source", func(e *entity) { e.CredentialSource = "vault" },
			"credential_source must be stored or filesystem", "credential_source must be stored or filesystem"},
		{"static confidential", "private_key_jwt without cimd", func(e *entity) {
			e.ClientRegistration = ClientRegistrationStatic
			e.TokenEndpointAuthMethod = TokenEndpointAuthMethodPrivateKeyJWT
		}, "token_endpoint_auth_method private_key_jwt requires cimd client_registration",
			"token_endpoint_auth_method private_key_jwt requires cimd client_registration"},
		{"static confidential", "DCR method without discovery", func(e *entity) {
			e.TokenEndpointAuthMethod = TokenEndpointAuthMethodClientSecretBasic
		}, "token_endpoint_auth_method requires protected-resource DCR",
			"token_endpoint_auth_method requires protected-resource DCR"},
		{"static confidential", "configuration error before credential error", func(e *entity) {
			e.DisplayName = ""
			e.Secret = NewAbsentSecret()
		}, "display_name is required", "display_name is required"},
		{"static confidential", "credential error before issuer error", func(e *entity) {
			e.IssuerURI = ""
			e.Secret = NewAbsentSecret()
		}, "client_secret is required", "client_secret is required"},

		{"static public", "valid", valid, "", ""},
		{"static public", "secret", func(e *entity) { e.Secret = NewPlaintextSecret("client-secret") },
			`client_secret must not have a non-empty value when token_endpoint_auth_method is "none"`,
			`client_secret must not have a non-empty value when token_endpoint_auth_method is "none"`},
		{"static public", "missing client ID", func(e *entity) { e.ClientID = "" },
			"client_id is required", "client_id is required"},
		{"static public", "credential in the token endpoint", func(e *entity) { e.Endpoints.TokenEndpoint += "?client_secret=x" },
			"token_endpoint must not include client authentication parameter for public clients: client_secret",
			"token_endpoint must not include client authentication parameter for public clients: client_secret"},

		{"cimd confidential", "valid", valid, "", ""},
		{"cimd confidential", "secret", func(e *entity) { e.Secret = NewPlaintextSecret("client-secret") },
			"client_secret must be absent for a CIMD service", "client_secret must be absent for a CIMD service"},
		{"cimd confidential", "client ID", func(e *entity) { e.ClientID = "client-id" },
			"client_id must be absent for a CIMD service", "client_id must be absent for a CIMD service"},
		{"cimd confidential", "missing method", func(e *entity) { e.TokenEndpointAuthMethod = "" },
			"client_registration cimd requires private_key_jwt or none", "client_registration cimd requires private_key_jwt or none"},
		{"cimd confidential", "google flavor", func(e *entity) { e.Flavor = OAuth2FlavorGoogle },
			"client_registration cimd is not supported for the google flavor", "client_registration cimd is not supported for the google flavor"},

		{"cimd public", "valid", valid, "", ""},
		{"cimd public", "secret", func(e *entity) { e.Secret = NewPlaintextSecret("client-secret") },
			"client_secret must be absent for a CIMD service", "client_secret must be absent for a CIMD service"},
		{"cimd public", "client ID", func(e *entity) { e.ClientID = "client-id" },
			"client_id must be absent for a CIMD service", "client_id must be absent for a CIMD service"},

		{"google", "valid", valid, "", ""},
		{"google", "absent key", func(e *entity) { e.Secret = NewAbsentSecret() },
			"client_secret is required", "client_secret is required"},
		{"google", "encrypted key", func(e *entity) { e.Secret = NewEncryptedSecret([]byte("ciphertext")) },
			"client_secret is required for create", "client_secret is required for update"},
		{"google", "issuer of another host", func(e *entity) { e.IssuerURI = "https://issuer.example.com" },
			`issuer_uri host "issuer.example.com" must match token_uri host "oauth2.googleapis.com" from service account JSON`,
			`issuer_uri host "issuer.example.com" must match token_uri host "oauth2.googleapis.com" from service account JSON`},
		{"google", "public method", func(e *entity) {
			e.TokenEndpointAuthMethod = TokenEndpointAuthMethodNone
		}, `token_endpoint_auth_method "none" is not supported for the google flavor: the client identifier is derived from the credential document`,
			`token_endpoint_auth_method "none" is not supported for the google flavor: the client identifier is derived from the credential document`},

		{"filesystem", "valid", valid, "", ""},
		{"filesystem", "missing canonical ID", func(e *entity) { e.CanonicalID = nil },
			"canonical_id is required for filesystem credential_source", "canonical_id is required for filesystem credential_source"},
		{"filesystem", "client ID", func(e *entity) { e.ClientID = "client-id" },
			"inline credentials must be absent for filesystem credential_source", "inline credentials must be absent for filesystem credential_source"},
		{"filesystem", "secret", func(e *entity) { e.Secret = NewPlaintextSecret("client-secret") },
			"inline credentials must be absent for filesystem credential_source", "inline credentials must be absent for filesystem credential_source"},
		{"filesystem", "authentication method", func(e *entity) { e.TokenEndpointAuthMethod = TokenEndpointAuthMethodNone },
			"filesystem credential_source is not supported for this authentication mode", "filesystem credential_source is not supported for this authentication mode"},
		{"filesystem", "cimd registration", func(e *entity) { e.ClientRegistration = ClientRegistrationCIMD },
			"client_registration cimd is not supported for filesystem credential_source", "client_registration cimd is not supported for filesystem credential_source"},

		{"discovery cimd", "valid", valid, "", ""},
		{"discovery cimd", "client ID", func(e *entity) { e.ClientID = "client-id" },
			"discovery.client_method cimd requires private_key_jwt and an unassigned client_id without a client_secret",
			"discovery.client_method cimd requires private_key_jwt and an unassigned client_id without a client_secret"},
		{"discovery dcr", "valid", valid, "", ""},
		{"discovery dcr", "retained ciphertext", func(e *entity) { e.Secret = NewEncryptedSecret([]byte("ciphertext")) },
			"client_secret is required for create", ""},
		{"discovery dcr", "missing secret", func(e *entity) { e.Secret = NewAbsentSecret() },
			"client_secret is required for confidential DCR clients", "client_secret is required for confidential DCR clients"},
		{"discovery dcr", "missing client ID", func(e *entity) { e.ClientID = "" },
			"discovery.client_method dcr requires a registered client_id", "discovery.client_method dcr requires a registered client_id"},
		{"discovery dcr", "filesystem source", func(e *entity) { e.CredentialSource = CredentialSourceFilesystem },
			"filesystem credential_source is not supported for this authentication mode", "filesystem credential_source is not supported for this authentication mode"},
	}

	modes := credentialModeEntities()
	for _, tt := range tests {
		t.Run(tt.mode+"/"+tt.name, func(t *testing.T) {
			t.Parallel()
			for operation, want := range map[string]string{"create": tt.wantCreate, "update": tt.wantUpdate} {
				subject := modes[tt.mode]()
				tt.change(subject)
				validate := subject.ValidateForCreate
				if operation == "update" {
					validate = subject.ValidateForUpdate
				}
				if err := validate(false); want == "" {
					assert.NoError(t, err, operation)
				} else {
					assert.EqualError(t, err, want, operation)
				}
			}
		})
	}
}

// The retention rule of the domain service applies only to an absent secret, so an empty one must
// not carry the sentinel.
func TestThirdpartyOAuth2ProviderEntity_EmptySecretIsNotAnAbsentSecret(t *testing.T) {
	t.Parallel()
	subject := credentialModeEntities()["static confidential"]()
	subject.Secret = NewPlaintextSecret("")
	require.NotErrorIs(t, subject.ValidateForUpdate(false), ErrClientSecretRequired)
	subject.Secret = NewAbsentSecret()
	require.ErrorIs(t, subject.ValidateForUpdate(false), ErrClientSecretRequired)
}
