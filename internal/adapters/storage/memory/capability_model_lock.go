package memory

import "context"

// CapabilityModelLock serializes capability-model writes within the process.
type CapabilityModelLock struct {
	held chan struct{}
}

// NewCapabilityModelLock returns an unheld lock.
func NewCapabilityModelLock() *CapabilityModelLock {
	return &CapabilityModelLock{held: make(chan struct{}, 1)}
}

// WithLock implements ports.CapabilityModelWriteLock.
func (l *CapabilityModelLock) WithLock(ctx context.Context, fn func(context.Context) error) error {
	select {
	case l.held <- struct{}{}:
		defer func() { <-l.held }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return fn(ctx)
}
