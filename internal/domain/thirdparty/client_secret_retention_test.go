package thirdparty

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestUpdateStoredClientSecretRetention(t *testing.T) {
	const changedClient = "client_secret is required when client_id, issuer_uri, or token_endpoint changes"
	const missingSecret = "client_secret is required"
	version, futureVersion := int64(3), int64(4)
	for _, tt := range []struct {
		name            string
		change          func(request, persisted *model.ThirdpartyOAuth2ProviderEntity)
		expectedVersion *int64
		getErr          error
		wantError       string
		wantKind        storage.ErrorKind
		preflight       bool
	}{
		{name: "retain ciphertext with the stored version"},
		{name: "retain with a matching If-Match", expectedVersion: &version},
		{name: "reject If-Match newer than the ciphertext read", expectedVersion: &futureVersion, wantError: "provider version does not match"},
		{name: "legacy empty source", change: func(_, persisted *model.ThirdpartyOAuth2ProviderEntity) {
			persisted.CredentialSource = ""
		}},
		{name: "changed client ID", wantError: changedClient, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.ClientID = "other-client"
		}},
		{name: "changed issuer", wantError: changedClient, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.IssuerURI = "https://other.example.com"
		}},
		{name: "changed resolved token endpoint", wantError: changedClient, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.Discovery.EnableDiscovery = true
			request.Endpoints.TokenEndpoint += "/other"
		}},
		{name: "persisted public client", wantError: missingSecret, change: func(_, persisted *model.ThirdpartyOAuth2ProviderEntity) {
			persisted.TokenEndpointAuthMethod = model.TokenEndpointAuthMethodNone
			persisted.Secret = model.NewAbsentSecret()
		}},
		{name: "persisted DCR client", wantError: missingSecret, change: func(_, persisted *model.ThirdpartyOAuth2ProviderEntity) {
			persisted.Discovery.ClientMethod = model.ClientBootstrapDCR
		}},
		{name: "return from filesystem to stored", wantError: missingSecret, change: func(request, persisted *model.ThirdpartyOAuth2ProviderEntity) {
			persisted.CredentialSource = model.CredentialSourceFilesystem
			persisted.ClientID = ""
			persisted.Secret = model.NewAbsentSecret()
			request.CredentialSource = model.CredentialSourceStored
			request.CredentialSourceProvided = true
			request.ClientIDProvided = true
		}},
		{name: "Google is not eligible", wantError: missingSecret, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.Flavor = model.OAuth2FlavorGoogle
		}},
		{name: "persisted Google credential cannot become a shared secret", wantError: missingSecret, change: func(_, persisted *model.ThirdpartyOAuth2ProviderEntity) {
			persisted.Flavor = model.OAuth2FlavorGoogle
		}},
		{name: "preflight before endpoint discovery", preflight: true, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.Discovery.EnableDiscovery = true
			request.Endpoints = model.OAuth2Endpoints{}
		}},
		{name: "preflight rejects changed manual token endpoint", preflight: true, wantError: changedClient, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.Endpoints.TokenEndpoint += "/other"
		}},
		{name: "preflight rejects changed discovered token endpoint", preflight: true, wantError: changedClient, change: func(request, _ *model.ThirdpartyOAuth2ProviderEntity) {
			request.Discovery.EnableDiscovery = true
			request.Endpoints.TokenEndpoint += "/other"
		}},
		{
			name:      "missing persisted service falls back to client_secret required",
			getErr:    storage.NewStorageError("GetProvider", storage.ErrorKindNotFound, nil, "provider not found"),
			wantError: missingSecret,
			wantKind:  storage.ErrorKindValidation,
		},
		{
			name:      "repository error during retention passes through unchanged",
			getErr:    storage.NewStorageError("GetProvider", storage.ErrorKindConnection, nil, "database unavailable"),
			wantError: "database unavailable",
			wantKind:  storage.ErrorKindConnection,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			serviceID := id.NewServiceID()
			ciphertext := []byte("persisted-ciphertext")
			persisted := minimalValidEntity(serviceID, model.NewEncryptedSecret(ciphertext))
			persisted.CredentialSource = model.CredentialSourceStored
			persisted.Version = version
			persisted.Discovery.EnableDiscovery = false
			persisted.Endpoints = model.OAuth2Endpoints{
				TokenEndpoint:     persisted.IssuerURI + "/token",
				AuthorizeEndpoint: persisted.IssuerURI + "/authorize",
			}
			request := persisted.Copy()
			request.CredentialSource = ""
			request.Secret = model.NewAbsentSecret()
			if tt.change != nil {
				tt.change(request, persisted)
			}
			writes := 0
			repo := &functionFieldProviderRepository{
				getFn: func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
					if tt.getErr != nil {
						return nil, tt.getErr
					}
					return persisted, nil
				},
				updateFn: func(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
					writes++
					actual, err := entity.Secret.GetCiphertext()
					require.NoError(t, err)
					require.Equal(t, ciphertext, actual)
					require.NotNil(t, expectedVersion)
					require.Equal(t, version, *expectedVersion)
					return nil
				},
			}
			encryption := new(MockEncryption)
			svc := NewThirdpartyOAuth2ProviderService(repo, encryption, newNoopBranchKeyManager(), nil, false, slog.New(slog.DiscardHandler))
			if tt.preflight {
				err := svc.ValidateUpdate(t.Context(), request)
				if tt.wantError != "" {
					require.ErrorContains(t, err, tt.wantError)
					var storageErr *storage.StorageError
					require.ErrorAs(t, err, &storageErr)
					require.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
					require.Equal(t, tt.wantError, storageErr.Message)
				} else {
					require.NoError(t, err)
				}
				require.True(t, request.Secret.IsAbsent(), "preflight must not mutate the request")
				require.Zero(t, writes)
			} else if tt.wantError != "" {
				err := svc.Update(t.Context(), request, tt.expectedVersion)
				require.ErrorContains(t, err, tt.wantError)
				require.Zero(t, writes)
				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				if tt.wantError == changedClient {
					require.Equal(t, changedClient, storageErr.Message)
				}
				wantKind := tt.wantKind
				if wantKind == "" {
					if tt.expectedVersion != nil {
						wantKind = storage.ErrorKindConflict
					} else {
						wantKind = storage.ErrorKindValidation
					}
				}
				require.Equal(t, wantKind, storageErr.Kind)
			} else {
				require.NoError(t, svc.Update(t.Context(), request, tt.expectedVersion))
				require.Equal(t, 1, writes)
			}
			encryption.AssertNotCalled(t, "Encrypt")
			encryption.AssertNotCalled(t, "Decrypt")
		})
	}
}
