//go:build integration

package storage_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// SC-007: of two writes that start at one version exactly one is accepted, and neither write
// undoes the columns of the other.
func TestConfigurationAndCredentialWritesRaceAtOneVersion(t *testing.T) {
	store := newClientIdentityStore(t)
	serviceID := store.createOperatorService(t).ID
	ciphertextOf := func(entity *model.ThirdpartyOAuth2ProviderEntity) string {
		t.Helper()
		ciphertext, err := entity.Secret.GetCiphertext()
		require.NoError(t, err)
		return string(ciphertext)
	}

	accepted := map[string]int{}
	for run := range 50 {
		before := store.read(t, serviceID)
		name, secret := fmt.Sprintf("Atlas %d", run), fmt.Sprintf("ciphertext %d", run)
		configuration, credential := before.Copy(), before.Copy()
		configuration.DisplayName = name
		changedAt := credentialSetAt.Add(time.Duration(run+1) * time.Minute)
		credential.Secret, credential.CredentialChangedAt = model.NewEncryptedSecret([]byte(secret)), &changedAt

		var configurationErr, credentialErr error
		start := make(chan struct{})
		var writers sync.WaitGroup
		writers.Go(func() {
			<-start
			configurationErr = store.providers.UpdateConfiguration(store.ctx, configuration, before.Version)
		})
		writers.Go(func() {
			<-start
			credentialErr = store.providers.ReplaceCredential(store.ctx, credential, before.Version, nil)
		})
		close(start)
		writers.Wait()

		after := store.read(t, serviceID)
		require.Equal(t, before.Version+1, after.Version, "exactly one write increments the version")
		if configurationErr == nil {
			accepted["configuration"]++
			require.ErrorIs(t, credentialErr, storage.ErrProviderVersionStale)
			assert.Equal(t, name, after.DisplayName)
			assert.Equal(t, ciphertextOf(before), ciphertextOf(after))
			assert.Equal(t, before.CredentialChangedAt, after.CredentialChangedAt)
			retry := after.Copy()
			retry.Secret, retry.CredentialChangedAt = credential.Secret, &changedAt
			require.NoError(t, store.providers.ReplaceCredential(store.ctx, retry, after.Version, nil))
		} else {
			accepted["credential"]++
			require.ErrorIs(t, configurationErr, storage.ErrProviderVersionStale)
			require.NoError(t, credentialErr)
			assert.Equal(t, before.DisplayName, after.DisplayName)
			assert.Equal(t, secret, ciphertextOf(after))
			retry := after.Copy()
			retry.DisplayName = name
			require.NoError(t, store.providers.UpdateConfiguration(store.ctx, retry, after.Version))
		}
		final := store.read(t, serviceID)
		assert.Equal(t, name, final.DisplayName)
		assert.Equal(t, secret, ciphertextOf(final))
		assert.Equal(t, before.Version+2, final.Version)
	}
	t.Logf("accepted first: %v", accepted)
}
