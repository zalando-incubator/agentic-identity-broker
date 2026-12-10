package keylifecycle

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEffectiveCurrent(t *testing.T) {
	now := time.Now().UTC()
	previous := &storage.SigningKey{KID: id.NewKeyID("previous"), ActivatesAt: now.Add(-time.Minute)}
	pending := &storage.SigningKey{KID: id.NewKeyID("pending"), IsCurrent: true, ActivatesAt: now.Add(time.Minute)}
	active := &storage.SigningKey{KID: id.NewKeyID("active"), IsCurrent: true, ActivatesAt: now.Add(-time.Second)}

	assert.Equal(t, active, EffectiveCurrent([]*storage.SigningKey{previous, pending, active}, now))
	assert.Equal(t, previous, EffectiveCurrent([]*storage.SigningKey{previous, pending}, now))
	assert.Nil(t, EffectiveCurrent([]*storage.SigningKey{pending}, now))
}

func TestEngine_GenerateWithInitialActivationSerializesConcurrentFirstGeneration(t *testing.T) {
	repository := &lifecycleTestRepository{}
	engine := NewEngine(repository, &lifecycleTestCoordinator{}, lifecycleTestEncryption{}, lifecycleTestBranchKeys{}, slog.New(slog.DiscardHandler))
	policy := Policy{
		Domain: storage.KeyDomainCIMDClientAuthentication,
		NewKID: func() id.KeyID { return UUIDKID(domainencryption.CIMDClientAuthenticationKeyIDPrefix) },
		NewSubject: func(kid id.KeyID) (domainencryption.BranchKeySubject, error) {
			return domainencryption.NewCIMDClientAuthenticationKeyBranchKeySubject(kid), nil
		},
	}
	firstActivation := time.Date(2026, time.September, 23, 12, 0, 0, 0, time.UTC)
	laterActivation := firstActivation.Add(10 * time.Minute)

	start := make(chan struct{})
	errs := make(chan error, 2)
	keys := make(chan *storage.SigningKey, 2)
	for range 2 {
		go func() {
			<-start
			key, err := engine.GenerateWithInitialActivation(context.Background(), policy, firstActivation, laterActivation)
			keys <- key
			errs <- err
		}()
	}
	close(start)
	for range 2 {
		require.NoError(t, <-errs)
		require.NotNil(t, <-keys)
	}

	repository.mu.Lock()
	defer repository.mu.Unlock()
	assert.Equal(t, []int{0, 1}, repository.counts)
	require.Len(t, repository.keys, 2)
	activations := map[time.Time]struct{}{}
	for _, key := range repository.keys {
		activations[key.ActivatesAt] = struct{}{}
	}
	assert.Contains(t, activations, firstActivation)
	assert.Contains(t, activations, laterActivation)
}

func lifecycleTestPolicy() Policy {
	return Policy{
		Domain: storage.KeyDomainCIMDClientAuthentication,
		NewKID: func() id.KeyID { return UUIDKID(domainencryption.CIMDClientAuthenticationKeyIDPrefix) },
		NewSubject: func(kid id.KeyID) (domainencryption.BranchKeySubject, error) {
			return domainencryption.NewCIMDClientAuthenticationKeyBranchKeySubject(kid), nil
		},
	}
}

func TestEngine_BranchKeyProvisioningFailureIsMarked(t *testing.T) {
	cause := context.DeadlineExceeded
	engine := NewEngine(&lifecycleTestRepository{}, &lifecycleTestCoordinator{}, lifecycleTestEncryption{}, lifecycleTestBranchKeys{err: cause}, slog.New(slog.DiscardHandler))

	_, err := engine.GenerateAndStore(context.Background(), lifecycleTestPolicy(), "ES256", true, time.Time{})

	require.ErrorIs(t, err, ErrBranchKeyProvisioning)
	require.ErrorIs(t, err, cause)
	require.NotErrorIs(t, err, ErrCountActiveKeys)
	assert.EqualError(t, err, "provision branch key: context deadline exceeded")
}

func TestEngine_OtherFailureWithProvisioningTextIsNotMarked(t *testing.T) {
	cause := errors.New("provision branch key")
	engine := NewEngine(&lifecycleTestRepository{}, &lifecycleTestCoordinator{}, lifecycleTestEncryption{err: cause}, lifecycleTestBranchKeys{}, slog.New(slog.DiscardHandler))

	_, err := engine.GenerateAndStore(context.Background(), lifecycleTestPolicy(), "ES256", true, time.Time{})

	require.ErrorIs(t, err, cause)
	assert.NotErrorIs(t, err, ErrBranchKeyProvisioning)
}

func TestEngine_CountFailureIsMarked(t *testing.T) {
	cause := context.Canceled
	key := &storage.SigningKey{KID: id.NewKeyID("previous"), KeyDomain: storage.KeyDomainCIMDClientAuthentication}
	operations := map[string]func(*Engine) error{
		"EnsureInitialKey": func(engine *Engine) error {
			_, _, err := engine.EnsureInitialKey(context.Background(), lifecycleTestPolicy(), time.Now().UTC())
			return err
		},
		"GenerateWithInitialActivation": func(engine *Engine) error {
			now := time.Now().UTC()
			_, err := engine.GenerateWithInitialActivation(context.Background(), lifecycleTestPolicy(), now, now)
			return err
		},
		"Delete": func(engine *Engine) error {
			return engine.Delete(context.Background(), lifecycleTestPolicy(), key.KID, time.Now().UTC())
		},
	}
	for name, operation := range operations {
		t.Run(name, func(t *testing.T) {
			repository := &lifecycleTestRepository{countErr: cause, stored: key}
			engine := NewEngine(repository, &lifecycleTestCoordinator{}, lifecycleTestEncryption{}, lifecycleTestBranchKeys{}, slog.New(slog.DiscardHandler))

			err := operation(engine)

			require.ErrorIs(t, err, ErrCountActiveKeys)
			require.ErrorIs(t, err, cause)
			assert.NotErrorIs(t, err, ErrBranchKeyProvisioning)
		})
	}
}

type lifecycleTestCoordinator struct{ mu sync.Mutex }

func (c *lifecycleTestCoordinator) WithBootstrapLock(_ context.Context, fn func(context.Context) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return fn(context.Background())
}

type lifecycleTestRepository struct {
	mu       sync.Mutex
	keys     []*storage.SigningKey
	counts   []int
	countErr error
	stored   *storage.SigningKey
}

func (r *lifecycleTestRepository) Create(context.Context, *storage.SigningKey) error { return nil }

func (r *lifecycleTestRepository) CreateAndSetCurrent(_ context.Context, key *storage.SigningKey) error {
	r.keys = append(r.keys, key)
	return nil
}

func (r *lifecycleTestRepository) GetByKIDInDomain(context.Context, storage.KeyDomain, id.KeyID) (*storage.SigningKey, error) {
	if r.stored != nil {
		return r.stored, nil
	}
	return nil, ports.ErrNotFound
}

func (r *lifecycleTestRepository) GetCurrentInDomain(context.Context, storage.KeyDomain) (*storage.SigningKey, error) {
	return nil, ports.ErrNotFound
}

func (r *lifecycleTestRepository) ListActiveInDomain(context.Context, storage.KeyDomain) ([]*storage.SigningKey, error) {
	return nil, nil
}

func (r *lifecycleTestRepository) KeySetVersion(context.Context) (int64, error) {
	return 0, nil
}

func (r *lifecycleTestRepository) SetPublicJWK(context.Context, id.KeyID, []byte) (bool, error) {
	return false, nil
}

func (r *lifecycleTestRepository) SetCurrentInDomain(context.Context, storage.KeyDomain, id.KeyID, time.Time) (*storage.SigningKey, error) {
	return nil, ports.ErrNotFound
}

func (r *lifecycleTestRepository) DeleteInDomain(context.Context, storage.KeyDomain, id.KeyID) error {
	return ports.ErrNotFound
}

func (r *lifecycleTestRepository) CountActiveInDomain(_ context.Context, _ storage.KeyDomain) (int, error) {
	if r.countErr != nil {
		return 0, r.countErr
	}
	count := len(r.keys)
	r.counts = append(r.counts, count)
	return count, nil
}

type lifecycleTestEncryption struct{ err error }

func (e lifecycleTestEncryption) Encrypt(_ context.Context, plaintext []byte, _ map[string]string) ([]byte, error) {
	if e.err != nil {
		return nil, e.err
	}
	return append([]byte(nil), plaintext...), nil
}

func (lifecycleTestEncryption) Decrypt(_ context.Context, ciphertext []byte, _ map[string]string) ([]byte, error) {
	return append([]byte(nil), ciphertext...), nil
}

type lifecycleTestBranchKeys struct{ err error }

func (b lifecycleTestBranchKeys) Create(context.Context, domainencryption.BranchKeySubject) (string, error) {
	return "", b.err
}

var _ ports.SigningKeyRepository = (*lifecycleTestRepository)(nil)
var _ ports.SigningKeyBootstrapCoordinator = (*lifecycleTestCoordinator)(nil)
var _ ports.EncryptionPort = lifecycleTestEncryption{}
var _ ports.BranchKeyManager = lifecycleTestBranchKeys{}
