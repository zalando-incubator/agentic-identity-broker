package postgres

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// capabilityModelLockID is the advisory lock key serializing capability-model writes.
const capabilityModelLockID int64 = 0x4341504d4f44454c

// CapabilityModelLock serializes capability-model writes across replicas with a transaction-scoped
// advisory lock. Callers in one process queue on a semaphore first, so waiting callers do not hold
// pool connections that the holder's own transactions need.
type CapabilityModelLock struct {
	adapter *Adapter
	local   chan struct{}
}

// NewCapabilityModelLock returns the lock for adapter's database.
func NewCapabilityModelLock(adapter *Adapter) *CapabilityModelLock {
	return &CapabilityModelLock{adapter: adapter, local: make(chan struct{}, 1)}
}

// WithLock implements ports.CapabilityModelWriteLock. fn runs after the lock span ends, with the
// caller's context. The holding transaction ends when fn returns, which releases the lock.
func (l *CapabilityModelLock) WithLock(ctx context.Context, fn func(context.Context) error) (err error) {
	const operation = "CapabilityModelLock.WithLock"
	select {
	case l.local <- struct{}{}:
		defer func() { <-l.local }()
	case <-ctx.Done():
		return ctx.Err()
	}

	lockCtx, endLockSpan := startStorageSpan(ctx, "storage.lock.capability_model", operation)
	lockSpanEnded := false
	defer func() {
		if !lockSpanEnded {
			endLockSpan(err)
		}
	}()
	if l.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	// Waiting for a pool connection stays cancelable. The holding transaction then ignores a
	// cancelled ctx until fn returns, so cancellation cannot release the lock while fn writes.
	// fn's repositories write on other connections, so if PostgreSQL ends the holding session
	// during fn, the lock is released while fn still writes (#688).
	conn, err := l.adapter.db.Connx(lockCtx)
	if err != nil {
		return capabilityModelLockError(operation, err)
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTxx(context.WithoutCancel(lockCtx), nil)
	if err != nil {
		return capabilityModelLockError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(lockCtx, `SELECT pg_advisory_xact_lock($1)`, capabilityModelLockID); err != nil {
		return capabilityModelLockError(operation, err)
	}
	lockSpanEnded = true
	endLockSpan(nil)

	return fn(ctx)
}

func capabilityModelLockError(operation string, err error) error {
	if isContextTimeoutOrCanceled(err) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "capability model lock was not acquired in time")
	}
	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "failed to acquire capability model lock")
}
