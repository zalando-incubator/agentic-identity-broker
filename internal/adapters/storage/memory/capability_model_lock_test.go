package memory

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCapabilityModelLock(t *testing.T) {
	lock := NewCapabilityModelLock()

	t.Run("a waiter runs only after the holder returns", func(t *testing.T) {
		held, release, entered := make(chan struct{}), make(chan struct{}), make(chan struct{})
		holderDone := make(chan error, 1)
		go func() {
			holderDone <- lock.WithLock(context.Background(), func(context.Context) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		waiterDone := make(chan error, 1)
		go func() {
			waiterDone <- lock.WithLock(context.Background(), func(context.Context) error {
				close(entered)
				return nil
			})
		}()
		select {
		case <-entered:
			t.Fatal("the waiter entered while the holder held the lock")
		case <-time.After(50 * time.Millisecond):
		}
		close(release)
		require.NoError(t, <-holderDone)
		require.NoError(t, <-waiterDone)
	})

	t.Run("a waiter whose context ends does not run", func(t *testing.T) {
		release := make(chan struct{})
		held := make(chan struct{})
		go func() {
			_ = lock.WithLock(context.Background(), func(context.Context) error {
				close(held)
				<-release
				return nil
			})
		}()
		<-held
		defer close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		ran := false
		err := lock.WithLock(ctx, func(context.Context) error {
			ran = true
			return nil
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.False(t, ran)
	})
}
