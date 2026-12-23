package thirdparty_test

import (
	"context"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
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
