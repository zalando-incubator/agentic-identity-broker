package thirdparty_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests exercise registration against a versioned repository fake.
// File bindings belong to the session domain; registration has no file-reader port.
type credentialSourceRepository struct {
	ports.ThirdpartyOAuth2ProviderRepository
	ports.ThirdpartyOAuth2ProviderCanonicalIDRepository
	rows    map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	creates int
	updates int
	// configurations and credentials count the calls of the scoped writer.
	configurations int
	credentials    int
	writeErr       error
	afterGet       func()
	changes        []credentialSourceIdentityChange
}

type credentialSourceIdentityChange struct {
	serviceID       id.ServiceID
	expectedVersion int64
	current         id.ClientID
	changedAt       time.Time
}

func (r *credentialSourceRepository) Create(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
	r.creates++
	if r.rows[entity.ID] != nil {
		return storage.NewStorageError("Create provider", storage.ErrorKindConflict, nil, "provider already exists")
	}
	if err := r.checkOwnership("Create provider", entity); err != nil {
		return err
	}
	entity.Version = 1
	r.rows[entity.ID] = entity.Copy()
	return nil
}

func (r *credentialSourceRepository) snapshot(serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if row := r.rows[serviceID]; row != nil {
		return row.Copy(), nil
	}
	return nil, storage.NewStorageError("Get provider", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
}

func (r *credentialSourceRepository) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	entity, err := r.snapshot(serviceID)
	if err == nil && r.afterGet != nil {
		hook := r.afterGet
		r.afterGet = nil
		hook()
	}
	return entity, err
}

func (r *credentialSourceRepository) Update(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) error {
	r.updates++
	const operation = "Update provider"
	previous := r.rows[entity.ID]
	if previous == nil {
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if expectedVersion != nil && *expectedVersion != previous.Version {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "provider version does not match")
	}
	proposed := *entity
	if expectedVersion == nil {
		proposed.ProtectedResources = previous.ProtectedResources
	}
	if err := r.checkOwnership(operation, &proposed); err != nil {
		return err
	}
	proposed.CreatedAt = previous.CreatedAt
	proposed.ClientIdentityEpoch = previous.ClientIdentityEpoch
	proposed.Version = previous.Version + 1
	r.rows[entity.ID] = proposed.Copy()
	*entity = proposed
	return nil
}

func (r *credentialSourceRepository) UpdateWithClientIdentityChange(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, current id.ClientID, changedAt time.Time) error {
	if err := r.Update(ctx, entity, &expectedVersion); err != nil {
		return err
	}
	entity.ClientIdentityEpoch++
	r.rows[entity.ID] = entity.Copy()
	r.changes = append(r.changes, credentialSourceIdentityChange{serviceID: entity.ID, expectedVersion: expectedVersion, current: current, changedAt: changedAt})
	return nil
}

func (r *credentialSourceRepository) scopedWrite(entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	const operation = "Scoped provider write"
	if r.writeErr != nil {
		return nil, r.writeErr
	}
	stored := r.rows[entity.ID]
	if stored == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	if stored.Version != expectedVersion {
		return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, storage.ErrProviderVersionStale, "provider version does not match")
	}
	if err := r.checkOwnership(operation, entity); err != nil {
		return nil, err
	}
	return stored.Copy(), nil
}

func (r *credentialSourceRepository) commit(entity, written *model.ThirdpartyOAuth2ProviderEntity) {
	written.Version++
	r.rows[entity.ID] = written.Copy()
	*entity = *written
}

// UpdateConfiguration writes the configuration columns only, as the PostgreSQL statement does.
func (r *credentialSourceRepository) UpdateConfiguration(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64) error {
	r.configurations++
	written, err := r.scopedWrite(entity, expectedVersion)
	if err != nil {
		return err
	}
	written.DisplayName, written.CanonicalID, written.IconSVG, written.ObjectMetadata = entity.DisplayName, entity.CanonicalID, entity.IconSVG, entity.ObjectMetadata
	written.Flavor, written.IssuerURI, written.Endpoints, written.Discovery = entity.Flavor, entity.IssuerURI, entity.Endpoints, entity.Discovery
	written.Scopes, written.ProtectedResources, written.AuthorizationParams = entity.Scopes, entity.ProtectedResources, entity.AuthorizationParams
	written.UpdatedAt = entity.UpdatedAt
	r.commit(entity, written)
	return nil
}

// ReplaceCredential writes the columns that a credential write owns, as the PostgreSQL statement does.
func (r *credentialSourceRepository) ReplaceCredential(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion int64, change *model.ClientIdentityChange) error {
	r.credentials++
	written, err := r.scopedWrite(entity, expectedVersion)
	if err != nil {
		return err
	}
	written.CredentialSource, written.CredentialSourceTransitioned = entity.CredentialSource, entity.CredentialSourceTransitioned
	written.ClientRegistration, written.TokenEndpointAuthMethod = entity.ClientRegistration, entity.TokenEndpointAuthMethod
	written.ClientID, written.Secret, written.CredentialChangedAt = entity.ClientID, entity.Secret, entity.CredentialChangedAt
	written.Flavor, written.IssuerURI, written.Endpoints, written.CanonicalID = entity.Flavor, entity.IssuerURI, entity.Endpoints, entity.CanonicalID
	written.Discovery.ResourceURL, written.Discovery.ClientMethod = entity.Discovery.ResourceURL, entity.Discovery.ClientMethod
	written.ResourceExplicit, written.DiscoveryStatus = entity.ResourceExplicit, entity.DiscoveryStatus
	written.UpdatedAt = entity.UpdatedAt
	if change != nil {
		written.ClientIdentityEpoch++
		r.changes = append(r.changes, credentialSourceIdentityChange{serviceID: entity.ID, expectedVersion: expectedVersion, current: change.ClientID, changedAt: change.ChangedAt})
	}
	r.commit(entity, written)
	return nil
}

func (r *credentialSourceRepository) checkOwnership(operation string, candidate *model.ThirdpartyOAuth2ProviderEntity) error {
	for serviceID, row := range r.rows {
		if serviceID == candidate.ID {
			continue
		}
		if candidate.CanonicalID != nil && row.CanonicalID != nil && *candidate.CanonicalID == *row.CanonicalID {
			return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "provider canonical ID already exists")
		}
		for _, resource := range candidate.ProtectedResources {
			if slices.Contains(row.ProtectedResources, resource) {
				return storage.NewStorageError(operation, storage.ErrorKindConflict, storage.ErrProtectedResourceOwned, "protected resource is already owned")
			}
		}
	}
	return nil
}

func (r *credentialSourceRepository) List(context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	rows := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(r.rows))
	for _, row := range r.rows {
		rows = append(rows, row.Copy())
	}
	return rows, nil
}

func (r *credentialSourceRepository) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	for _, row := range r.rows {
		if row.CanonicalID != nil && *row.CanonicalID == canonicalID {
			return row.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("Get provider by canonical ID", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
}

func (r *credentialSourceRepository) FindByProtectedResource(_ context.Context, resource string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	for _, row := range r.rows {
		if slices.Contains(row.ProtectedResources, resource) {
			return row.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("Find provider by resource", storage.ErrorKindNotFound, ports.ErrNotFound, "protected resource not found")
}

func (r *credentialSourceRepository) AddProtectedResource(_ context.Context, serviceID id.ServiceID, resource string) (ports.ProtectedResourceMutationResult, error) {
	const operation = "Add protected resource"
	row := r.rows[serviceID]
	if row == nil {
		return ports.ProtectedResourceMutationResult{}, storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
	}
	changed := !slices.Contains(row.ProtectedResources, resource)
	if changed {
		proposed := *row
		proposed.ProtectedResources = append(slices.Clone(row.ProtectedResources), resource)
		if err := r.checkOwnership(operation, &proposed); err != nil {
			return ports.ProtectedResourceMutationResult{}, err
		}
		slices.Sort(proposed.ProtectedResources)
		proposed.Version++
		*row = proposed
	}
	return ports.ProtectedResourceMutationResult{Resource: resource, ProtectedResources: slices.Clone(row.ProtectedResources), Version: row.Version, Changed: changed}, nil
}

type credentialSourceEncryption struct {
	ports.EncryptionPort
	encryptCalls int
	decryptCalls int
	encryptErr   error
}

func (e *credentialSourceEncryption) Encrypt(ctx context.Context, plaintext []byte, aad map[string]string) ([]byte, error) {
	e.encryptCalls++
	if e.encryptErr != nil {
		return nil, e.encryptErr
	}
	return e.EncryptionPort.Encrypt(ctx, plaintext, aad)
}

func (e *credentialSourceEncryption) Decrypt(ctx context.Context, ciphertext []byte, aad map[string]string) ([]byte, error) {
	e.decryptCalls++
	return e.EncryptionPort.Decrypt(ctx, ciphertext, aad)
}

type credentialSourceBranchKeys struct {
	calls int
}

func (b *credentialSourceBranchKeys) Create(context.Context, domainencryption.BranchKeySubject) (string, error) {
	b.calls++
	return "", nil
}

type credentialSourceFixture struct {
	repo    *credentialSourceRepository
	crypto  *credentialSourceEncryption
	keys    *credentialSourceBranchKeys
	service *thirdparty.ThirdpartyOAuth2ProviderService
	logs    *bytes.Buffer
}

// events returns the log records whose event is one of the given identifiers.
func (f *credentialSourceFixture) events(t *testing.T, identifiers ...string) []map[string]any {
	t.Helper()
	matching := []map[string]any{}
	for line := range strings.Lines(f.logs.String()) {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if event, _ := record["event"].(string); slices.Contains(identifiers, event) {
			matching = append(matching, record)
		}
	}
	return matching
}

func newCredentialSourceFixture(t *testing.T) *credentialSourceFixture {
	t.Helper()
	return newCredentialSourceFixtureWith(t, false)
}

func newCredentialSourceFixtureWith(t *testing.T, skipHTTPSValidation bool) *credentialSourceFixture {
	t.Helper()
	repo := &credentialSourceRepository{rows: make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)}
	crypto := &credentialSourceEncryption{EncryptionPort: testutil.NewTestEncryptionAdapter(t)}
	keys := &credentialSourceBranchKeys{}
	logs := new(bytes.Buffer)
	service := thirdparty.NewThirdpartyOAuth2ProviderService(repo, crypto, keys, nil, skipHTTPSValidation, slog.New(slog.NewJSONHandler(logs, nil))).WithScopedWriter(repo)
	return &credentialSourceFixture{repo: repo, crypto: crypto, keys: keys, service: service, logs: logs}
}

func credentialSourceEntity(serviceID id.ServiceID, source model.CredentialSource) *model.ThirdpartyOAuth2ProviderEntity {
	canonicalID := "credential-service"
	entity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:                       serviceID,
		CanonicalID:              &canonicalID,
		DisplayName:              "Credential service",
		CredentialSource:         source,
		CredentialSourceProvided: source != "",
		IssuerURI:                "https://provider.example",
		Endpoints: model.OAuth2Endpoints{
			AuthorizeEndpoint: "https://provider.example/authorize",
			TokenEndpoint:     "https://provider.example/token",
		},
		Scopes:             []model.OAuthScope{{ScopeValue: "read", Description: "Read access"}},
		ProtectedResources: []string{"https://api.example/original"},
		Secret:             model.NewAbsentSecret(),
	}
	if source != model.CredentialSourceFilesystem {
		entity.ClientID = id.ClientID("inline-client")
		entity.Secret = model.NewPlaintextSecret("inline-secret")
		entity.ClientIDProvided = true
	}
	return entity
}

// configurationOf returns a configuration write that states the stored configuration and no credential.
func configurationOf(stored *model.ThirdpartyOAuth2ProviderEntity) *model.ThirdpartyOAuth2ProviderEntity {
	return &model.ThirdpartyOAuth2ProviderEntity{
		ID: stored.ID, CanonicalID: stored.CanonicalID, DisplayName: stored.DisplayName, Flavor: stored.Flavor,
		IssuerURI: stored.IssuerURI, Endpoints: stored.Endpoints, Discovery: stored.Discovery, Scopes: stored.Scopes,
		AuthorizationParams: stored.AuthorizationParams,
	}
}

func persistedCredentialSource(t *testing.T, fixture *credentialSourceFixture, serviceID id.ServiceID) *model.ThirdpartyOAuth2ProviderEntity {
	t.Helper()
	entity, err := fixture.repo.snapshot(serviceID)
	require.NoError(t, err)
	return entity
}

func assertCredentialSourceUnchanged(t *testing.T, fixture *credentialSourceFixture, before *model.ThirdpartyOAuth2ProviderEntity) {
	t.Helper()
	after := persistedCredentialSource(t, fixture, before.ID)
	assert.Equal(t, before, after, "a rejected update must preserve the entire persisted record, including ciphertext and version")
	if before.CanonicalID != nil {
		owner, err := fixture.repo.GetByCanonicalID(context.Background(), *before.CanonicalID)
		require.NoError(t, err)
		assert.Equal(t, before.ID, owner.ID)
	}
	for _, resource := range before.ProtectedResources {
		owner, err := fixture.repo.FindByProtectedResource(context.Background(), resource)
		require.NoError(t, err)
		assert.Equal(t, before.ID, owner.ID)
	}
}

func assertCredentialSourceConflict(t *testing.T, err error) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
}

func TestCredentialSourceCreateFilesystemStoresAbsentCredentials(t *testing.T) {
	for _, flavor := range []model.OAuth2Flavor{model.OAuth2FlavorStandard, model.OAuth2FlavorGitHub} {
		t.Run(string(flavor), func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
			entity.Flavor = flavor

			require.NoError(t, fixture.service.Create(context.Background(), entity))

			stored := persistedCredentialSource(t, fixture, entity.ID)
			assert.Equal(t, model.CredentialSourceFilesystem, stored.CredentialSource)
			assert.True(t, stored.ClientID.IsZero(), "filesystem registration must not synthesize a client ID")
			assert.True(t, stored.Secret.IsAbsent(), "filesystem registration must not encrypt a placeholder")
			_, err := stored.Secret.GetCiphertext()
			require.Error(t, err)
			assert.False(t, stored.CredentialSourceTransitioned)
			assert.Zero(t, fixture.crypto.encryptCalls)

			read, err := fixture.service.Get(context.Background(), entity.ID)
			require.NoError(t, err)
			assert.True(t, read.Secret.IsAbsent())
			assert.True(t, read.ClientID.IsZero())
			listed, err := fixture.service.DescribeAll(context.Background())
			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.True(t, listed[0].Secret.IsAbsent())
			assert.Equal(t, model.CredentialSourceFilesystem, listed[0].CredentialSource)
			assert.Zero(t, fixture.crypto.decryptCalls)
		})
	}
}

func TestCredentialSourceCreateStoredDefaultsAndEncryptsInlineSecret(t *testing.T) {
	for _, source := range []model.CredentialSource{"", model.CredentialSourceStored} {
		t.Run("source="+string(source), func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			entity := credentialSourceEntity(id.NewServiceID(), source)
			require.NoError(t, fixture.service.Create(context.Background(), entity))

			stored := persistedCredentialSource(t, fixture, entity.ID)
			assert.Equal(t, model.CredentialSourceStored, stored.CredentialSource)
			assert.Equal(t, id.ClientID("inline-client"), stored.ClientID)
			assert.True(t, stored.Secret.IsEncrypted())
			assert.False(t, stored.CredentialSourceTransitioned)
			ciphertext, err := stored.Secret.GetCiphertext()
			require.NoError(t, err)
			assert.NotEqual(t, []byte("inline-secret"), ciphertext)
			plaintext, err := fixture.crypto.EncryptionPort.Decrypt(context.Background(), ciphertext, map[string]string{"service_id": entity.ID.String()})
			require.NoError(t, err)
			assert.Equal(t, "inline-secret", string(plaintext))
		})
	}
}

func TestCredentialSourceCreateStoredRequiresInlineCredentials(t *testing.T) {
	cases := []struct {
		name       string
		invalidate func(*model.ThirdpartyOAuth2ProviderEntity)
	}{
		{"missing client ID", func(e *model.ThirdpartyOAuth2ProviderEntity) { e.ClientID = ""; e.ClientIDProvided = false }},
		{"absent secret for a different client", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.ClientID = "replacement-client"
			e.Secret = model.NewAbsentSecret()
		}},
		{"empty secret", func(e *model.ThirdpartyOAuth2ProviderEntity) { e.Secret = model.NewPlaintextSecret("") }},
		{"encrypted request secret", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.Secret = model.NewEncryptedSecret([]byte("not-an-inline-secret"))
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
			test.invalidate(entity)
			require.Error(t, fixture.service.Create(context.Background(), entity))
			assert.Zero(t, fixture.repo.creates)
			assert.Zero(t, fixture.crypto.encryptCalls)
			assert.Zero(t, fixture.keys.calls)
		})
	}
}

func TestCredentialSourceCreateRefusesInvalidSelectorsAndMixedFilesystemInput(t *testing.T) {
	cases := []struct {
		name       string
		invalidate func(*model.ThirdpartyOAuth2ProviderEntity)
	}{
		{"unknown selector", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.CredentialSource = "automatic"
			e.ClientID = "valid-stored-client"
			e.Secret = model.NewPlaintextSecret("valid-stored-secret")
			e.ClientIDProvided = true
		}},
		{"null selector", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.CredentialSource = ""
			e.CredentialSourceProvided = true
			e.ClientID = "valid-stored-client"
			e.Secret = model.NewPlaintextSecret("valid-stored-secret")
			e.ClientIDProvided = true
		}},
		{"missing canonical ID", func(e *model.ThirdpartyOAuth2ProviderEntity) { e.CanonicalID = nil; e.ClearCanonicalID = true }},
		{"inline client ID", func(e *model.ThirdpartyOAuth2ProviderEntity) { e.ClientID = "mixed-client"; e.ClientIDProvided = true }},
		{"inline secret", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.Secret = model.NewPlaintextSecret("mixed-secret")
		}},
		{"both inline credentials", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.ClientID = "mixed-client"
			e.Secret = model.NewPlaintextSecret("mixed-secret")
			e.ClientIDProvided = true
		}},
		{"empty client ID", func(e *model.ThirdpartyOAuth2ProviderEntity) { e.ClientIDProvided = true }},
		{"empty secret", func(e *model.ThirdpartyOAuth2ProviderEntity) {
			e.Secret = model.NewPlaintextSecret("")
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			invalid := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
			test.invalidate(invalid)
			require.Error(t, fixture.service.Create(context.Background(), invalid))
			assert.Zero(t, fixture.repo.creates)
			assert.Zero(t, fixture.crypto.encryptCalls)
			assert.Zero(t, fixture.keys.calls)
		})
	}
}
