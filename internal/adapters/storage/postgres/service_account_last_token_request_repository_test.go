//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func lastTokenRequest(succeededAt, failedAt *time.Time, class model.TokenRequestFailureClass) model.ServiceAccountLastTokenRequest {
	facts := model.ServiceAccountLastTokenRequest{SucceededAt: succeededAt, FailedAt: failedAt}
	if failedAt != nil {
		facts.FailureClass = &class
	}
	return facts
}

func TestServiceAccountLastTokenRequestRepository(t *testing.T) {
	ctx := context.Background()
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	accounts, repo := NewServiceAccountRepository(adapter), NewServiceAccountLastTokenRequestRepository(adapter)
	base := time.Date(2026, 12, 23, 10, 0, 0, 123456000, time.UTC)
	at := func(seconds int) *time.Time {
		instant := base.Add(time.Duration(seconds) * time.Second)
		return &instant
	}
	const rejected, unavailable = model.TokenRequestProviderRejected, model.TokenRequestProviderUnavailable

	type step func(t *testing.T, account *model.ServiceAccount)
	success := func(version int64, seconds int) step {
		return func(t *testing.T, account *model.ServiceAccount) {
			require.NoError(t, repo.RecordTokenSuccess(ctx, account.ServiceID, account.ID, version, *at(seconds)))
		}
	}
	failure := func(version int64, seconds int, class model.TokenRequestFailureClass) step {
		return func(t *testing.T, account *model.ServiceAccount) {
			require.NoError(t, repo.RecordTokenFailure(ctx, account.ServiceID, account.ID, version, *at(seconds), class))
		}
	}
	for _, tc := range []struct {
		name  string
		steps []step
		want  model.ServiceAccountLastTokenRequest
	}{
		{"nothing recorded", nil, model.ServiceAccountLastTokenRequest{}},
		{"a success", []step{success(1, 1)}, lastTokenRequest(at(1), nil, "")},
		{"a failure without a success", []step{failure(1, 1, rejected)}, lastTokenRequest(nil, at(1), rejected)},
		{"a failure keeps the success time", []step{success(1, 1), failure(1, 2, rejected)}, lastTokenRequest(at(1), at(2), rejected)},
		{"a success clears the failure", []step{failure(1, 1, rejected), success(1, 2)}, lastTokenRequest(at(2), nil, "")},
		{"a later failure replaces the class", []step{failure(1, 1, rejected), failure(1, 2, unavailable)}, lastTokenRequest(nil, at(2), unavailable)},
		{"a stale version writes nothing", []step{success(1, 1), success(2, 2), failure(2, 3, rejected)}, lastTokenRequest(at(1), nil, "")},
		{"an earlier failure written late", []step{success(1, 5), failure(1, 4, rejected)}, lastTokenRequest(at(5), nil, "")},
		{"an earlier success written late", []step{failure(1, 5, rejected), success(1, 4)}, lastTokenRequest(nil, at(5), rejected)},
		{"an earlier success after success and failure", []step{success(1, 1), failure(1, 5, rejected), success(1, 4)}, lastTokenRequest(at(1), at(5), rejected)},
		{"an equal time keeps a success", []step{success(1, 5), failure(1, 5, rejected)}, lastTokenRequest(at(5), nil, "")},
		{"an equal time keeps a failure", []step{failure(1, 5, rejected), success(1, 5)}, lastTokenRequest(nil, at(5), rejected)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := newLinkTestAccount(t, adapter)
			for _, step := range tc.steps {
				step(t, account)
			}
			stored, err := accounts.Get(ctx, account.ServiceID, account.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.want, stored.LastTokenRequest)
			assert.Equal(t, tc.want.SucceededAt != nil || tc.want.FailedAt != nil, stored.LastTokenRequest.Recorded())
			assert.Equal(t, account.Version, stored.Version, "recording never raises the version")
			assert.True(t, account.UpdatedAt.Equal(stored.UpdatedAt))
		})
	}

	t.Run("a time finer than the stored precision counts as equal", func(t *testing.T) {
		account := newLinkTestAccount(t, adapter)
		require.NoError(t, repo.RecordTokenSuccess(ctx, account.ServiceID, account.ID, 1, base))
		require.NoError(t, repo.RecordTokenFailure(ctx, account.ServiceID, account.ID, 1, base.Add(900*time.Nanosecond), rejected))
		stored, err := accounts.Get(ctx, account.ServiceID, account.ID)
		require.NoError(t, err)
		assert.Equal(t, lastTokenRequest(at(0), nil, ""), stored.LastTokenRequest)
	})

	t.Run("a missing or foreign account writes nothing without error", func(t *testing.T) {
		account := newLinkTestAccount(t, adapter)
		require.NoError(t, repo.RecordTokenSuccess(ctx, account.ServiceID, id.NewServiceAccountID(), 1, base))
		require.NoError(t, repo.RecordTokenFailure(ctx, id.NewServiceID(), account.ID, 1, base, rejected))
		stored, err := accounts.Get(ctx, account.ServiceID, account.ID)
		require.NoError(t, err)
		assert.False(t, stored.LastTokenRequest.Recorded())
	})

	t.Run("a class the constraint refuses is a validation error", func(t *testing.T) {
		account := newLinkTestAccount(t, adapter)
		err := repo.RecordTokenFailure(ctx, account.ServiceID, account.ID, 1, base, "")
		var storageErr *storage.StorageError
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
	})

	t.Run("each write has one span without identifiers", func(t *testing.T) {
		account := newLinkTestAccount(t, adapter)
		for method, record := range map[string]func() error{
			"RecordTokenSuccess": func() error { return repo.RecordTokenSuccess(ctx, account.ServiceID, account.ID, 1, base) },
			"RecordTokenFailure": func() error {
				return repo.RecordTokenFailure(ctx, account.ServiceID, account.ID, 1, base, rejected)
			},
		} {
			recorder := recordStorageSpans(t)
			require.NoError(t, record())
			span := requireOneStorageSpan(t, recorder, "storage.record_last_token_request.service_account")
			assertStorageSpanResult(t, span, codes.Unset, "", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": method}, spanAttributes(span))
		}
	})
}

func TestServiceAccountLastTokenRequestRepository_ErrorSpans(t *testing.T) {
	for name, adapter := range map[string]func(*testing.T) *Adapter{
		"nil adapter":            func(*testing.T) *Adapter { return nil },
		"uninitialized database": func(*testing.T) *Adapter { return &Adapter{} },
		"unreachable database":   newUnreachableAdapter,
	} {
		t.Run(name, func(t *testing.T) {
			repo := NewServiceAccountLastTokenRequestRepository(adapter(t))
			recorder := recordStorageSpans(t)
			err := repo.RecordTokenFailure(context.Background(), id.NewServiceID(), id.NewServiceAccountID(), 1, time.Now(), model.TokenRequestProviderRejected)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConnection, storageErr.Kind)
			span := requireOneStorageSpan(t, recorder, "storage.record_last_token_request.service_account")
			assertStorageSpanResult(t, span, codes.Error, "connection", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "RecordTokenFailure", "error.type": "connection"}, spanAttributes(span))
		})
	}
}
