package thirdparty_test

import (
	"context"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The canonical ID of a filesystem service selects its credential files, so only a credential
// write changes it.
func TestCredentialSourceFilesystemCanonicalIDNeedsACredentialWrite(t *testing.T) {
	renamed := "Different.Provider_ID"
	for name, change := range map[string]func(*model.ThirdpartyOAuth2ProviderEntity){
		"clear":  func(e *model.ThirdpartyOAuth2ProviderEntity) { e.CanonicalID, e.ClearCanonicalID = nil, true },
		"rename": func(e *model.ThirdpartyOAuth2ProviderEntity) { e.CanonicalID = &renamed },
	} {
		for _, versioned := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "/unversioned", true: "/versioned"}[versioned], func(t *testing.T) {
				fixture := newCredentialSourceFixture(t)
				entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
				require.NoError(t, fixture.service.Create(context.Background(), entity))
				before := persistedCredentialSource(t, fixture, entity.ID)
				update := configurationOf(before)
				change(update)
				var expectedVersion *int64
				if versioned {
					expectedVersion = &before.Version
				}

				err := fixture.service.UpdateConfiguration(context.Background(), update, model.ServiceCredentialEcho{}, expectedVersion)

				require.ErrorIs(t, err, thirdparty.ErrFilesystemBindingKeyChange)
				assertCredentialSourceConflict(t, err)
				assert.Zero(t, fixture.repo.configurations)
				assertCredentialSourceUnchanged(t, fixture, before)
			})
		}
	}
}

func TestCredentialSourceFilesystemCanonicalValidationPrecedesPersistence(t *testing.T) {
	for _, canonicalID := range []string{"", " ", "path/segment", strings.Repeat("x", 129), "11111111-1111-4111-8111-111111111111"} {
		t.Run("canonical="+canonicalID, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
			entity.CanonicalID = &canonicalID
			require.Error(t, fixture.service.Create(context.Background(), entity))
			assert.Zero(t, fixture.repo.creates)
			assert.Zero(t, fixture.crypto.encryptCalls)
			assert.Zero(t, fixture.keys.calls)

			entity = credentialSourceEntity(entity.ID, model.CredentialSourceFilesystem)
			require.NoError(t, fixture.service.Create(context.Background(), entity))
			before := persistedCredentialSource(t, fixture, entity.ID)
			write := filesystemCredential()
			write.CanonicalID = &canonicalID
			_, err := fixture.service.ReplaceCredential(context.Background(), testOperator, entity.ID, write, before.Version)
			assertCredentialRejection(t, err, model.ServiceCredentialCanonicalIDInvalid)
			assert.Zero(t, fixture.repo.credentials)
			assertCredentialSourceUnchanged(t, fixture, before)
		})
	}
}

func TestCredentialWriteBindsAFilesystemServiceToANewCanonicalID(t *testing.T) {
	ctx := context.Background()
	fixture := newCredentialSourceFixture(t)
	entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
	require.NoError(t, fixture.service.Create(ctx, entity))
	before := persistedCredentialSource(t, fixture, entity.ID)
	newCanonicalID := "Different.Provider_ID"
	write := filesystemCredential()
	write.CanonicalID = &newCanonicalID

	_, err := fixture.service.ReplaceCredential(ctx, testOperator, entity.ID, write, before.Version)

	require.NoError(t, err)
	after := persistedCredentialSource(t, fixture, entity.ID)
	assert.Equal(t, &newCanonicalID, after.CanonicalID)
	assert.Equal(t, model.CredentialSourceFilesystem, after.CredentialSource)
	assert.True(t, after.ClientID.IsZero())
	assert.True(t, after.Secret.IsAbsent())
	assert.False(t, after.CredentialSourceTransitioned, "a new binding key is not a credential-source transition")
	assert.Equal(t, before.Version+1, after.Version)
	assert.Equal(t, before.ProtectedResources, after.ProtectedResources)
	resolved, err := fixture.service.ResolveID(ctx, newCanonicalID)
	require.NoError(t, err)
	assert.Equal(t, entity.ID, resolved)
	for _, unknown := range []string{*before.CanonicalID, strings.ToLower(newCanonicalID)} {
		_, err = fixture.service.ResolveID(ctx, unknown)
		require.Error(t, err)
	}
	assert.Zero(t, fixture.crypto.encryptCalls)
	records := fixture.events(t, "service.thirdparty.credential_changed")
	require.Len(t, records, 1)
	assert.Equal(t, []any{"binding_key"}, records[0]["changes"])
}

func TestCredentialSourceReleasedCanonicalIDDoesNotSelectFilesystemForNewStoredOwner(t *testing.T) {
	ctx := context.Background()
	fixture := newCredentialSourceFixture(t)
	filesystem := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
	require.NoError(t, fixture.service.Create(ctx, filesystem))
	oldCanonicalID := *filesystem.CanonicalID
	newCanonicalID := "moved-filesystem-service"
	write := filesystemCredential()
	write.CanonicalID = &newCanonicalID
	_, err := fixture.service.ReplaceCredential(ctx, testOperator, filesystem.ID, write, 1)
	require.NoError(t, err)

	stored := credentialSourceEntity(id.NewServiceID(), "")
	stored.CanonicalID = &oldCanonicalID
	stored.ClientID = "new-owner-client"
	stored.Secret = model.NewPlaintextSecret("new-owner-secret")
	stored.ProtectedResources = []string{"https://api.example/new-owner"}
	require.NoError(t, fixture.service.Create(ctx, stored))

	filesystemRecord := persistedCredentialSource(t, fixture, filesystem.ID)
	assert.Equal(t, model.CredentialSourceFilesystem, filesystemRecord.CredentialSource)
	assert.True(t, filesystemRecord.Secret.IsAbsent())
	assert.True(t, filesystemRecord.ClientID.IsZero())
	storedRecord, err := fixture.repo.GetByCanonicalID(ctx, oldCanonicalID)
	require.NoError(t, err)
	assert.Equal(t, stored.ID, storedRecord.ID)
	assert.Equal(t, model.CredentialSourceStored, storedRecord.CredentialSource)
	assert.Equal(t, id.ClientID("new-owner-client"), storedRecord.ClientID)
	assert.True(t, storedRecord.Secret.IsEncrypted())
	read, err := fixture.service.Get(ctx, stored.ID)
	require.NoError(t, err)
	secret, err := read.Secret.GetPlaintext()
	require.NoError(t, err)
	assert.Equal(t, "new-owner-secret", secret)
	assert.False(t, storedRecord.CredentialSourceTransitioned)
}

func TestCredentialSourceCanonicalCollisionRetainsFilesystemStateAndIndexes(t *testing.T) {
	ctx := context.Background()
	fixture := newCredentialSourceFixture(t)
	filesystem := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceFilesystem)
	require.NoError(t, fixture.service.Create(ctx, filesystem))
	other := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
	otherCanonical := "already-owned"
	other.CanonicalID = &otherCanonical
	other.ProtectedResources = []string{"https://api.example/other-owner"}
	require.NoError(t, fixture.service.Create(ctx, other))
	before := persistedCredentialSource(t, fixture, filesystem.ID)
	write := filesystemCredential()
	write.CanonicalID = &otherCanonical

	_, err := fixture.service.ReplaceCredential(ctx, testOperator, filesystem.ID, write, before.Version)

	assertCredentialRejection(t, err, model.ServiceCredentialCanonicalIDInvalid)

	assertCredentialSourceUnchanged(t, fixture, before)
	owner, err := fixture.repo.GetByCanonicalID(ctx, otherCanonical)
	require.NoError(t, err)
	assert.Equal(t, other.ID, owner.ID)
}

func TestCredentialSourceStoredCanonicalClearRetainsExistingMetadataSemantics(t *testing.T) {
	ctx := context.Background()
	fixture := newCredentialSourceFixture(t)
	entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
	require.NoError(t, fixture.service.Create(ctx, entity))
	before := persistedCredentialSource(t, fixture, entity.ID)
	update := configurationOf(before)
	update.CanonicalID, update.ClearCanonicalID = nil, true

	require.NoError(t, fixture.service.UpdateConfiguration(ctx, update, model.ServiceCredentialEcho{}, nil))

	after := persistedCredentialSource(t, fixture, entity.ID)
	assert.Nil(t, after.CanonicalID)
	assert.Equal(t, model.CredentialSourceStored, after.CredentialSource)
	assert.Equal(t, before.ClientID, after.ClientID)
	assert.True(t, after.Secret.IsEncrypted())
	assert.False(t, after.CredentialSourceTransitioned)
	assert.Equal(t, before.ProtectedResources, after.ProtectedResources)
	assert.Equal(t, before.Version+1, after.Version)
	_, err := fixture.service.ResolveID(ctx, *before.CanonicalID)
	assert.Error(t, err)
}

func TestCredentialSourceTransitionWithOmittedCanonicalIDPreservesExistingSelector(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	entity := credentialSourceEntity(id.NewServiceID(), model.CredentialSourceStored)
	require.NoError(t, fixture.service.Create(context.Background(), entity))
	before := persistedCredentialSource(t, fixture, entity.ID)

	_, err := fixture.service.ReplaceCredential(context.Background(), testOperator, entity.ID, filesystemCredential(), before.Version)
	require.NoError(t, err)

	after := persistedCredentialSource(t, fixture, entity.ID)
	assert.Equal(t, before.CanonicalID, after.CanonicalID)
	assert.Equal(t, model.CredentialSourceFilesystem, after.CredentialSource)
	assert.True(t, after.Secret.IsAbsent())
	assert.True(t, after.ClientID.IsZero())
	assert.True(t, after.CredentialSourceTransitioned)
	assert.Equal(t, before.ProtectedResources, after.ProtectedResources)
}
