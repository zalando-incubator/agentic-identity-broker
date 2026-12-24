//go:build integration
// +build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// callbackObservation is what a callback of a lock method sees when it runs.
type callbackObservation struct {
	span        trace.SpanContext
	endedBefore []string
}

func observeCallback(ctx context.Context, recorder *tracetest.SpanRecorder) callbackObservation {
	observation := callbackObservation{span: trace.SpanFromContext(ctx).SpanContext()}
	for _, span := range recorder.Ended() {
		observation.endedBefore = append(observation.endedBefore, span.Name())
	}
	return observation
}

// requireStorageSpans returns the ended spans after checking their names and that each one is a
// child of the caller's span.
func requireStorageSpans(t *testing.T, recorder *tracetest.SpanRecorder, caller trace.SpanContext, names ...string) []sdktrace.ReadOnlySpan {
	t.Helper()
	spans := recorder.Ended()
	got := make([]string, 0, len(spans))
	for _, span := range spans {
		got = append(got, span.Name())
		assert.Equal(t, caller.SpanID(), span.Parent().SpanID(), "%s must be a child of the caller's span", span.Name())
	}
	require.Equal(t, names, got)
	return spans
}

func TestUserSessionLockSpans(t *testing.T) {
	adapter, cleanup := setupUserSessionTestDB(t)
	defer cleanup()
	repo := NewUserSessionRepository(adapter)

	serviceID := id.NewServiceID()
	insertTestService(t, adapter, serviceID)
	principal := id.Principal("lock-spans@example.com")
	expired := time.Now().UTC().Add(-time.Hour)
	require.NoError(t, repo.Create(context.Background(), &storage.UserSession{PrincipalKind: id.PrincipalKindHuman,
		ID: id.NewSessionID(), Principal: principal, ServiceID: serviceID,
		EncryptedAccessToken: []byte("access"), EncryptedRefreshToken: []byte("refresh"),
		TokenType: "Bearer", AccessTokenExpiresAt: &expired, Scope: []string{"repo"},
		EncryptionContext: storage.EncryptionContext{ServiceID: serviceID},
		InitiatedAt:       time.Now().UTC(), CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}))

	t.Run("the refresh runs between the lock and the commit span, with the caller's span", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
		defer caller.End()

		var observed callbackObservation
		_, err := repo.WithLockedSession(ctx, principal, serviceID, func(ctx context.Context, session *storage.UserSession) (bool, error) {
			observed = observeCallback(ctx, recorder)
			session.EncryptedAccessToken = []byte("new-access")
			session.UpdatedAt = time.Now().UTC()
			return true, nil
		})
		require.NoError(t, err)

		assert.Equal(t, caller.SpanContext(), observed.span)
		assert.Equal(t, []string{"storage.lock.user_session"}, observed.endedBefore)
		spans := requireStorageSpans(t, recorder, caller.SpanContext(), "storage.lock.user_session", "storage.commit_locked.user_session")
		for _, span := range spans {
			assertStorageSpanResult(t, span, codes.Unset, "", "")
		}
	})

	t.Run("a failed refresh is not a storage error", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
		defer caller.End()
		refreshErr := errors.New("provider rejected the refresh token")

		_, err := repo.WithLockedSession(ctx, principal, serviceID, func(context.Context, *storage.UserSession) (bool, error) {
			return false, refreshErr
		})
		require.ErrorIs(t, err, refreshErr)

		spans := requireStorageSpans(t, recorder, caller.SpanContext(), "storage.lock.user_session")
		assertStorageSpanResult(t, spans[0], codes.Unset, "", "")
	})

	t.Run("a missing session ends only the lock span", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
		defer caller.End()

		session, err := repo.WithLockedSession(ctx, id.Principal("nobody@example.com"), serviceID, func(context.Context, *storage.UserSession) (bool, error) {
			t.Fatal("the refresh must not run without a session")
			return false, nil
		})
		require.NoError(t, err)
		assert.Nil(t, session)

		spans := requireStorageSpans(t, recorder, caller.SpanContext(), "storage.lock.user_session")
		assertStorageSpanResult(t, spans[0], codes.Unset, "", "")
	})
}

func TestSigningKeyBootstrapLockSpans(t *testing.T) {
	adapter, cleanup := setupSigningKeyTestDB(t)
	defer cleanup()
	repo := NewSigningKeyRepo(adapter)

	t.Run("the callback runs between the lock and the commit span, with the caller's span", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
		defer caller.End()

		var observed callbackObservation
		require.NoError(t, repo.WithBootstrapLock(ctx, func(ctx context.Context) error {
			observed = observeCallback(ctx, recorder)
			return nil
		}))

		assert.Equal(t, caller.SpanContext(), observed.span)
		assert.Equal(t, []string{"storage.lock_bootstrap.signing_key"}, observed.endedBefore)
		spans := requireStorageSpans(t, recorder, caller.SpanContext(), "storage.lock_bootstrap.signing_key", "storage.commit_bootstrap.signing_key")
		for _, span := range spans {
			assertStorageSpanResult(t, span, codes.Unset, "", "")
		}
	})

	t.Run("a failed callback is not a storage error", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
		defer caller.End()
		bootstrapErr := errors.New("key provisioning failed")

		err := repo.WithBootstrapLock(ctx, func(context.Context) error { return bootstrapErr })
		require.ErrorIs(t, err, bootstrapErr)

		spans := requireStorageSpans(t, recorder, caller.SpanContext(), "storage.lock_bootstrap.signing_key")
		assertStorageSpanResult(t, spans[0], codes.Unset, "", "")
	})
}

func TestStorageSpans_DomainErrorsForHandledResults(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()

	t.Run("an unregistered resource is not found", func(t *testing.T) {
		recorder := recordStorageSpans(t)

		_, err := NewPostgresThirdpartyOAuth2ProviderRepository(adapter).FindByProtectedResource(ctx, "https://api.example.com/unregistered")
		require.ErrorIs(t, err, tokenexchange.ErrResourceUnregistered)

		span := requireOneStorageSpan(t, recorder, "storage.find_by_protected_resource.thirdparty_provider")
		assertStorageSpanResult(t, span, codes.Unset, "", "not_found")
	})

	t.Run("a scoped write reports a missing service and a stale version", func(t *testing.T) {
		providers := NewPostgresThirdpartyOAuth2ProviderRepository(adapter)
		serviceID := id.NewServiceID()
		insertTestService(t, adapter, serviceID)
		stored, err := providers.Get(ctx, serviceID)
		require.NoError(t, err)
		missing := stored.Copy()
		missing.ID = id.NewServiceID()
		for name, write := range map[string]func(*model.ThirdpartyOAuth2ProviderEntity, int64) error{
			"storage.update_configuration.thirdparty_provider": func(entity *model.ThirdpartyOAuth2ProviderEntity, version int64) error {
				return providers.UpdateConfiguration(ctx, entity, version)
			},
			"storage.replace_credential.thirdparty_provider": func(entity *model.ThirdpartyOAuth2ProviderEntity, version int64) error {
				return providers.ReplaceCredential(ctx, entity, version, nil)
			},
		} {
			recorder := recordStorageSpans(t)
			require.ErrorIs(t, write(missing, missing.Version), ports.ErrNotFound)
			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, name), codes.Unset, "", "not_found")

			recorder = recordStorageSpans(t)
			require.ErrorIs(t, write(stored.Copy(), stored.Version+1), storage.ErrProviderVersionStale)
			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, name), codes.Unset, "", "conflict")
		}
	})

	t.Run("deleting the last active signing key is a conflict", func(t *testing.T) {
		keys := NewSigningKeyRepo(adapter)
		key := testSigningKeyInDomain("kid-span-last", storage.KeyDomainCIMDClientAuthentication, true)
		require.NoError(t, keys.Create(ctx, key))
		recorder := recordStorageSpans(t)

		err := keys.DeleteInDomain(ctx, key.KeyDomain, key.KID)
		require.ErrorIs(t, err, ports.ErrLastActiveKey)

		span := requireOneStorageSpan(t, recorder, "storage.delete.signing_key")
		assertStorageSpanResult(t, span, codes.Unset, "", "conflict")
	})
}
