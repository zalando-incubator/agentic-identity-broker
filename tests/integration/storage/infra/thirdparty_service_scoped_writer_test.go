//go:build integration

package storage_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var (
	credentialColumns = []string{
		"client_id", "client_secret_encrypted", "token_endpoint_auth_method", "credential_source",
		"credential_source_transitioned", "client_registration", "credential_changed_at",
	}
	configurationColumns = []string{
		"display_name", "canonical_id", "icon_svg", "oauth2_flavor", "issuer_uri", "enable_discovery", "metadata_url",
		"token_endpoint", "authorize_endpoint", "scopes", "authorization_params", "labels", "annotations",
	}
	bookkeepingColumns = []string{"updated_at", "version"}
)

// row returns the stored service row as PostgreSQL renders it, so that a comparison covers every column.
func (s *clientIdentityStore) row(t *testing.T, serviceID id.ServiceID) map[string]any {
	t.Helper()
	var raw []byte
	require.NoError(t, s.db.QueryRowContext(s.ctx, `SELECT row_to_json(service) FROM thirdparty_oauth2_services service WHERE id = $1`, serviceID).Scan(&raw))
	var row map[string]any
	require.NoError(t, json.Unmarshal(raw, &row))
	return row
}

func assertOnlyChanged(t *testing.T, before, after map[string]any, columns ...[]string) {
	t.Helper()
	expected := make(map[string]bool)
	for _, group := range columns {
		for _, column := range group {
			require.Contains(t, before, column)
			expected[column] = true
		}
	}
	for column := range before {
		if expected[column] {
			assert.NotEqual(t, before[column], after[column], "%s must change", column)
		} else {
			assert.Equal(t, before[column], after[column], "%s must not change", column)
		}
	}
}

var credentialSetAt = time.Date(2026, 12, 13, 11, 5, 0, 0, time.UTC)

func (s *clientIdentityStore) createOperatorService(t *testing.T) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	changedAt := credentialSetAt
	canonicalID := "atlas"
	entity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          id.NewServiceID(),
		CanonicalID: &canonicalID, DisplayName: "Atlas", ClientID: "atlas-broker", Secret: model.NewEncryptedSecret([]byte("first ciphertext")),
		CredentialChangedAt: &changedAt, CredentialSource: model.CredentialSourceStored, ClientRegistration: model.ClientRegistrationStatic,
		Flavor: model.OAuth2FlavorStandard, IssuerURI: "https://atlas.example.test",
		Endpoints:           model.OAuth2Endpoints{TokenEndpoint: "https://atlas.example.test/token", AuthorizeEndpoint: "https://atlas.example.test/authorize"},
		Scopes:              []model.OAuthScope{{ScopeValue: "read", Description: "Read"}},
		AuthorizationParams: map[string]string{"prompt": "consent"},
		ProtectedResources:  []string{"https://api.atlas.example.test"},
		CreatedAt:           credentialSetAt, UpdatedAt: credentialSetAt,
	}
	require.NoError(t, s.providers.Create(s.ctx, entity))
	return s.read(t, entity.ID)
}

func (s *clientIdentityStore) createDiscoveryService(t *testing.T) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	changedAt, resource := credentialSetAt, "https://mcp.example.test/mcp"
	entity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          id.NewServiceID(),
		DisplayName: "Discovered", ClientID: "dcr-client", Secret: model.NewEncryptedSecret([]byte("registered ciphertext")),
		TokenEndpointAuthMethod: model.TokenEndpointAuthMethodClientSecretBasic, CredentialChangedAt: &changedAt,
		CredentialSource: model.CredentialSourceStored, ClientRegistration: model.ClientRegistrationStatic,
		Flavor: model.OAuth2FlavorStandard, IssuerURI: "https://as.example.test",
		Discovery:           model.DiscoveryConfig{EnableDiscovery: true, ResourceURL: &resource, ClientMethod: model.ClientBootstrapDCR},
		DiscoveryStatus:     model.DiscoveryStatus{LastAttemptAt: &changedAt, LastSuccessAt: &changedAt},
		Endpoints:           model.OAuth2Endpoints{TokenEndpoint: "https://as.example.test/token", AuthorizeEndpoint: "https://as.example.test/authorize"},
		Scopes:              []model.OAuthScope{{ScopeValue: "read", Description: "Read"}},
		AuthorizationParams: map[string]string{"resource": resource},
		ProtectedResources:  []string{resource},
		CreatedAt:           credentialSetAt, UpdatedAt: credentialSetAt,
	}
	require.NoError(t, s.providers.Create(s.ctx, entity))
	return s.read(t, entity.ID)
}

func (s *clientIdentityStore) read(t *testing.T, serviceID id.ServiceID) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	entity, err := s.providers.Get(s.ctx, serviceID)
	require.NoError(t, err)
	return entity
}

func TestCredentialChangedAtIsStoredAndRead(t *testing.T) {
	store := newClientIdentityStore(t)
	created := store.createOperatorService(t)
	unrecorded := store.seedService(t, "older-client")

	byCanonicalID, err := store.providers.GetByCanonicalID(store.ctx, *created.CanonicalID)
	require.NoError(t, err)
	listed, err := store.providers.List(store.ctx)
	require.NoError(t, err)
	byID := make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity, len(listed))
	for _, entity := range listed {
		byID[entity.ID] = entity
	}

	for name, entity := range map[string]*model.ThirdpartyOAuth2ProviderEntity{"Get": created, "GetByCanonicalID": byCanonicalID, "List": byID[created.ID]} {
		require.NotNil(t, entity, name)
		require.NotNil(t, entity.CredentialChangedAt, name)
		assert.Equal(t, credentialSetAt, *entity.CredentialChangedAt, name)
	}
	require.NotNil(t, byID[unrecorded])
	assert.Nil(t, byID[unrecorded].CredentialChangedAt)
}

func TestUpdateConfigurationWritesNoCredentialColumn(t *testing.T) {
	store := newClientIdentityStore(t)
	entity := store.createOperatorService(t)
	before := store.row(t, entity.ID)

	canonicalID, icon, metadataURL, later := "atlas-renamed", "<svg/>", "https://other.example.test/metadata", credentialSetAt.Add(time.Hour)
	metadata, err := model.NewObjectMetadata(map[string]string{"team": "atlas"}, map[string]string{"note": "renamed"})
	require.NoError(t, err)
	entity.DisplayName, entity.CanonicalID, entity.IconSVG, entity.ObjectMetadata = "Renamed", &canonicalID, &icon, metadata
	entity.Flavor, entity.IssuerURI = model.OAuth2FlavorGitHub, "https://other.example.test"
	entity.Discovery = model.DiscoveryConfig{EnableDiscovery: true, MetadataURL: &metadataURL}
	entity.Endpoints = model.OAuth2Endpoints{TokenEndpoint: "https://other.example.test/token", AuthorizeEndpoint: "https://other.example.test/authorize"}
	entity.Scopes = []model.OAuthScope{{ScopeValue: "write", Description: "Write"}}
	entity.AuthorizationParams = map[string]string{"prompt": "login"}
	entity.ProtectedResources = []string{"https://new.atlas.example.test"}
	// The statement must ignore a credential that the caller changed by mistake.
	entity.ClientID, entity.Secret, entity.CredentialChangedAt = "another-client", model.NewEncryptedSecret([]byte("other ciphertext")), &later
	entity.UpdatedAt = later

	require.NoError(t, store.providers.UpdateConfiguration(store.ctx, entity, entity.Version))

	assertOnlyChanged(t, before, store.row(t, entity.ID), configurationColumns, bookkeepingColumns)
	assert.Equal(t, int64(2), entity.Version)
	read := store.read(t, entity.ID)
	assert.Equal(t, int64(2), read.Version)
	assert.Equal(t, []string{"https://new.atlas.example.test"}, read.ProtectedResources)
	assert.Equal(t, map[string]string{"prompt": "login"}, read.AuthorizationParams)
	assert.Empty(t, store.history(t, entity.ID))
}

func TestUpdateConfigurationKeepsOmittedAuthorizationParams(t *testing.T) {
	store := newClientIdentityStore(t)
	entity := store.createOperatorService(t)
	entity.AuthorizationParams, entity.UpdatedAt = nil, credentialSetAt.Add(time.Hour)

	require.NoError(t, store.providers.UpdateConfiguration(store.ctx, entity, entity.Version))

	assert.Equal(t, map[string]string{"prompt": "consent"}, entity.AuthorizationParams)
	assert.Equal(t, map[string]string{"prompt": "consent"}, store.read(t, entity.ID).AuthorizationParams)
}

func TestReplaceCredentialWritesOnlyTheCredential(t *testing.T) {
	store := newClientIdentityStore(t)
	entity := store.createOperatorService(t)
	before := store.row(t, entity.ID)
	later := credentialSetAt.Add(time.Hour)
	entity.Secret, entity.CredentialChangedAt, entity.UpdatedAt = model.NewEncryptedSecret([]byte("second ciphertext")), &later, later
	// The statement must ignore configuration that the caller changed by mistake.
	entity.DisplayName, entity.Scopes, entity.ProtectedResources = "Renamed", nil, nil
	entity.AuthorizationParams = map[string]string{"prompt": "login"}

	require.NoError(t, store.providers.ReplaceCredential(store.ctx, entity, entity.Version, nil))

	assertOnlyChanged(t, before, store.row(t, entity.ID), []string{"client_secret_encrypted", "credential_changed_at"}, bookkeepingColumns)
	assert.Equal(t, int64(2), entity.Version)
	read := store.read(t, entity.ID)
	assert.Equal(t, []string{"https://api.atlas.example.test"}, read.ProtectedResources)
	ciphertext, err := read.Secret.GetCiphertext()
	require.NoError(t, err)
	assert.Equal(t, []byte("second ciphertext"), ciphertext)
}

func TestReplaceCredentialRecordsAClientIdentityChange(t *testing.T) {
	store := newClientIdentityStore(t)
	entity := store.createOperatorService(t)
	before := store.row(t, entity.ID)
	later := credentialSetAt.Add(time.Hour)
	entity.ClientID, entity.Secret = "atlas-second", model.NewEncryptedSecret([]byte("second ciphertext"))
	entity.CredentialChangedAt, entity.UpdatedAt = &later, later

	require.NoError(t, store.providers.ReplaceCredential(store.ctx, entity, entity.Version, &model.ClientIdentityChange{ClientID: "atlas-second", ChangedAt: later}))

	assertOnlyChanged(t, before, store.row(t, entity.ID),
		[]string{"client_id", "client_secret_encrypted", "credential_changed_at", "client_identity_epoch"}, bookkeepingColumns)
	assert.Equal(t, int64(1), entity.ClientIdentityEpoch)
	history := store.history(t, entity.ID)
	require.Len(t, history, 1)
	assert.Equal(t, model.ClientIdentityChange{Epoch: 1, ClientID: "atlas-second", ChangedAt: later}, normalizedChange(history[0]))
}

func TestReplaceCredentialStoresTheGoogleKeyDestination(t *testing.T) {
	store := newClientIdentityStore(t)
	for name, tc := range map[string]struct{ stored, validated string }{
		"issuer retained": {stored: "https://accounts.google.com", validated: "https://accounts.google.com"},
		"issuer derived":  {stored: "", validated: "https://oauth2.googleapis.com"},
	} {
		t.Run(name, func(t *testing.T) {
			serviceID := store.seedService(t, "100000000000000000001")
			_, err := store.db.ExecContext(store.ctx, `UPDATE thirdparty_oauth2_services SET oauth2_flavor = 'google', issuer_uri = $2 WHERE id = $1`, serviceID, tc.stored)
			require.NoError(t, err)
			entity := store.read(t, serviceID)
			later := credentialSetAt.Add(time.Hour)
			entity.IssuerURI = tc.validated
			entity.Endpoints = model.OAuth2Endpoints{TokenEndpoint: "https://oauth2.googleapis.com/token", AuthorizeEndpoint: "https://accounts.google.com/o/oauth2/v2/auth"}
			entity.ClientID, entity.Secret = "100000000000000000002", model.NewEncryptedSecret([]byte("second key"))
			entity.CredentialChangedAt, entity.UpdatedAt = &later, later

			require.NoError(t, store.providers.ReplaceCredential(store.ctx, entity, entity.Version, nil))

			read := store.read(t, serviceID)
			assert.Equal(t, tc.validated, read.IssuerURI)
			assert.Equal(t, entity.Endpoints, read.Endpoints)
			assert.Equal(t, id.ClientID("100000000000000000002"), read.ClientID)
		})
	}
}

func TestReplaceCredentialRebindsAFilesystemService(t *testing.T) {
	store := newClientIdentityStore(t)
	serviceID := store.seedService(t, "")
	entity := store.read(t, serviceID)
	before := store.row(t, serviceID)
	canonicalID, later := "rebound", time.Now().UTC().Truncate(time.Microsecond)
	entity.CanonicalID, entity.CredentialChangedAt, entity.UpdatedAt = &canonicalID, &later, later

	require.NoError(t, store.providers.ReplaceCredential(store.ctx, entity, entity.Version, nil))

	assertOnlyChanged(t, before, store.row(t, serviceID), []string{"canonical_id", "credential_changed_at"}, bookkeepingColumns)
	assert.False(t, entity.CredentialSourceTransitioned)
}

func TestReplaceCredentialEndsDiscoveryManagement(t *testing.T) {
	store := newClientIdentityStore(t)
	entity := store.createDiscoveryService(t)
	before := store.row(t, entity.ID)
	later := credentialSetAt.Add(time.Hour)
	entity.Discovery.ResourceURL, entity.Discovery.ClientMethod, entity.ResourceExplicit = nil, "", false
	entity.DiscoveryStatus = model.DiscoveryStatus{}
	entity.ClientID, entity.Secret, entity.TokenEndpointAuthMethod = "", model.NewAbsentSecret(), ""
	canonicalID := "manual"
	entity.CanonicalID, entity.CredentialSource = &canonicalID, model.CredentialSourceFilesystem
	entity.CredentialChangedAt, entity.UpdatedAt = &later, later

	require.NoError(t, store.providers.ReplaceCredential(store.ctx, entity, entity.Version, nil))

	assertOnlyChanged(t, before, store.row(t, entity.ID), []string{
		"client_id", "client_secret_encrypted", "token_endpoint_auth_method", "credential_source", "credential_source_transitioned",
		"credential_changed_at", "canonical_id", "resource_url", "client_method", "discovery_last_attempt_at", "discovery_last_success_at",
	}, bookkeepingColumns)
	assert.True(t, entity.CredentialSourceTransitioned)
}

func TestScopedWritesChangeNothingWhenRejected(t *testing.T) {
	store := newClientIdentityStore(t)
	writes := map[string]func(*model.ThirdpartyOAuth2ProviderEntity, int64) error{
		"UpdateConfiguration": func(entity *model.ThirdpartyOAuth2ProviderEntity, version int64) error {
			return store.providers.UpdateConfiguration(store.ctx, entity, version)
		},
		"ReplaceCredential": func(entity *model.ThirdpartyOAuth2ProviderEntity, version int64) error {
			return store.providers.ReplaceCredential(store.ctx, entity, version, &model.ClientIdentityChange{ClientID: "other", ChangedAt: credentialSetAt})
		},
	}
	for _, tc := range []struct {
		name  string
		alter func(*model.ThirdpartyOAuth2ProviderEntity) int64
		cause error
	}{
		{"stale version", func(entity *model.ThirdpartyOAuth2ProviderEntity) int64 { return entity.Version + 1 }, storage.ErrProviderVersionStale},
		{"issuer change with sessions", func(entity *model.ThirdpartyOAuth2ProviderEntity) int64 {
			entity.IssuerURI = "https://moved.example.test"
			return entity.Version
		}, storage.ErrIssuerChangeHasSessions},
		{"resource change with sessions", func(entity *model.ThirdpartyOAuth2ProviderEntity) int64 {
			entity.ResourceExplicit = true
			entity.AuthorizationParams = map[string]string{"resource": "https://moved.example.test/mcp"}
			return entity.Version
		}, storage.ErrResourceChangeHasSessions},
	} {
		for name, write := range writes {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				entity := store.createDiscoveryService(t)
				defer func() { require.NoError(t, store.providers.Delete(store.ctx, entity.ID)) }()
				sessionID := store.seedSession(t, "user@example.com", entity.ID, seededSession{established: clientIDPointer("dcr-client")})
				before := store.row(t, entity.ID)
				entity.UpdatedAt = credentialSetAt.Add(time.Hour)
				version := tc.alter(entity)
				unchanged := entity.Copy()

				err := write(entity, version)

				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
				require.ErrorIs(t, err, tc.cause)
				assert.Equal(t, before, store.row(t, entity.ID))
				assert.Equal(t, unchanged.Version, entity.Version)
				assert.Empty(t, store.history(t, entity.ID))
				_, err = store.db.ExecContext(store.ctx, `DELETE FROM user_sessions WHERE id = $1`, sessionID)
				require.NoError(t, err)
			})
		}
	}

	for name, write := range writes {
		t.Run("missing service/"+name, func(t *testing.T) {
			entity := store.createOperatorService(t)
			require.NoError(t, store.providers.Delete(store.ctx, entity.ID))
			require.ErrorIs(t, write(entity, entity.Version), ports.ErrNotFound)
		})
	}
}

func TestScopedWritesReportATakenCanonicalID(t *testing.T) {
	store := newClientIdentityStore(t)
	taken := store.createOperatorService(t)
	entity := store.read(t, store.seedService(t, ""))
	entity.CanonicalID = taken.CanonicalID

	require.ErrorIs(t, store.providers.UpdateConfiguration(store.ctx, entity, entity.Version), storage.ErrServiceCanonicalIDTaken)
	require.ErrorIs(t, store.providers.ReplaceCredential(store.ctx, entity, entity.Version, nil), storage.ErrServiceCanonicalIDTaken)
}

func TestFullRowUpdateOfADiscoveryBackedService(t *testing.T) {
	store := newClientIdentityStore(t)
	entity := store.createDiscoveryService(t)
	before := store.row(t, entity.ID)
	attempted := credentialSetAt.Add(time.Hour)
	entity.DisplayName, entity.UpdatedAt = "Renamed", attempted
	entity.DiscoveryStatus = model.DiscoveryStatus{LastAttemptAt: &attempted, LastSuccessAt: &attempted}

	require.NoError(t, store.providers.Update(store.ctx, entity, &entity.Version))

	assertOnlyChanged(t, before, store.row(t, entity.ID),
		[]string{"display_name", "discovery_last_attempt_at", "discovery_last_success_at"}, bookkeepingColumns)

	registered := attempted.Add(time.Hour)
	entity.IssuerURI, entity.ClientID, entity.Secret = "https://second.example.test", "dcr-second", model.NewEncryptedSecret([]byte("second registration"))
	entity.CredentialChangedAt, entity.UpdatedAt = &registered, registered
	entity.DiscoveryStatus = model.DiscoveryStatus{LastAttemptAt: &registered, LastSuccessAt: &registered}

	require.NoError(t, store.providers.UpdateWithClientIdentityChange(store.ctx, entity, entity.Version, entity.ClientID, registered))

	read := store.read(t, entity.ID)
	require.NotNil(t, read.CredentialChangedAt)
	assert.Equal(t, registered, *read.CredentialChangedAt)
	assert.Equal(t, id.ClientID("dcr-second"), read.ClientID)
}
