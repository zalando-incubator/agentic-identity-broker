package thirdparty_test

import (
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialWriteRecordsAClientIdentityChangeOnlyForAnEffectiveClientIDChange(t *testing.T) {
	for _, test := range []struct {
		name    string
		initial string
		write   model.ServiceCredentialWrite
		changed id.ClientID
	}{
		{name: "stored client ID A to B", initial: "confidential", write: confidentialCredential("client-B", "inline-secret"), changed: "client-B"},
		{name: "filesystem to stored with client ID B", initial: "filesystem", write: confidentialCredential("client-B", "inline-secret"), changed: "client-B"},
		{name: "repeated client ID with a rotated secret", initial: "confidential", write: confidentialCredential("inline-client", "rotated-secret")},
		{name: "repeated client ID as a public client", initial: "confidential", write: publicCredential("inline-client")},
		{name: "stored to filesystem", initial: "confidential", write: filesystemCredential()},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCredentialSourceFixture(t)
			before := createInMode(t, fixture, test.initial)
			started := time.Now().UTC()

			_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, test.write, before.Version)

			require.NoError(t, err)
			after := persistedCredentialSource(t, fixture, before.ID)
			if test.changed == "" {
				assert.Empty(t, fixture.repo.changes, "a write that keeps the effective client ID records no client-identity change")
				assert.Equal(t, before.ClientIdentityEpoch, after.ClientIdentityEpoch)
				return
			}
			require.Len(t, fixture.repo.changes, 1)
			change := fixture.repo.changes[0]
			assert.Equal(t, before.ID, change.serviceID)
			assert.Equal(t, change.expectedVersion, before.Version)
			assert.Equal(t, test.changed, change.current)
			assert.Equal(t, time.UTC, change.changedAt.Location())
			assert.False(t, change.changedAt.Before(started))
			assert.Equal(t, before.ClientIdentityEpoch+1, after.ClientIdentityEpoch)
		})
	}
}

func TestRefusedCredentialWriteRecordsNoClientIdentityChange(t *testing.T) {
	fixture := newCredentialSourceFixture(t)
	before := createInMode(t, fixture, "confidential")

	_, err := fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, confidentialCredential("client-B", "inline-secret"), before.Version-1)
	require.ErrorIs(t, err, storage.ErrProviderVersionStale)
	_, err = fixture.service.ReplaceCredential(t.Context(), testOperator, before.ID, confidentialCredential("client-B", ""), before.Version)
	require.Error(t, err)

	assert.Zero(t, fixture.repo.credentials)
	assert.Empty(t, fixture.repo.changes)
	assertCredentialSourceUnchanged(t, fixture, before)
}
