//go:build integration
// +build integration

package postgres

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// FR-024: two replicas, each with its own adapter and lock, never hold the capability-model write
// lock at the same time, and a waiter whose context ends gives up without running its callback.
func TestCapabilityModelLock_SerializesAcrossReplicas(t *testing.T) {
	connString, cleanup := setupMigratedConnString(t)
	defer cleanup()
	replica := func() *CapabilityModelLock {
		adapter, err := NewAdapter(testStorageConfig(connString), slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		require.NoError(t, adapter.Initialize(context.Background()))
		t.Cleanup(func() { _ = adapter.Close(context.Background()) })
		return NewCapabilityModelLock(adapter)
	}
	first, second := replica(), replica()

	held, release := make(chan struct{}), make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- first.WithLock(context.Background(), func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	waitCtx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	err := second.WithLock(waitCtx, func(context.Context) error { return errCallbackRan })
	require.Error(t, err)
	assert.NotErrorIs(t, err, errCallbackRan, "the second replica must not run while the first holds the lock")
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)

	entered := make(chan struct{})
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- second.WithLock(context.Background(), func(context.Context) error {
			close(entered)
			return nil
		})
	}()
	select {
	case <-entered:
		t.Fatal("the second replica entered while the first held the lock")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-firstDone)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the second replica did not enter after the first released the lock")
	}
	require.NoError(t, <-secondDone)
}
