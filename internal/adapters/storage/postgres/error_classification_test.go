package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// failingConnector returns err from every connection attempt, so each repository method receives
// err from its first database call.
type failingConnector struct{ err error }

func (c failingConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.err }

func (c failingConnector) Driver() driver.Driver { return failingDriver(c) }

type failingDriver struct{ err error }

func (d failingDriver) Open(string) (driver.Conn, error) { return nil, d.err }

func newFailingAdapter(t *testing.T, err error) *Adapter {
	t.Helper()
	db := sqlx.NewDb(sql.OpenDB(failingConnector{err: err}), "pgx")
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return &Adapter{
		db:                 db,
		timeouts:           ports.StorageTimeouts{Read: time.Second, Write: time.Second},
		lockedSessionSlots: make(chan struct{}, 1),
	}
}

// pgxTimeoutError has the form of the pgconn error for a query whose context deadline passed:
// its text differs from the text of context.DeadlineExceeded, and it wraps it.
type pgxTimeoutError struct{}

func (pgxTimeoutError) Error() string { return "timeout: context deadline exceeded" }

func (pgxTimeoutError) Unwrap() error { return context.DeadlineExceeded }

// errDeadlineText has the text of context.DeadlineExceeded without wrapping it.
var errDeadlineText = errors.New("context deadline exceeded")

// storageErrorCalls calls each repository method that classifies the error of its first
// database call.
func storageErrorCalls(adapter *Adapter) map[string]func() error {
	ctx := context.Background()
	agents := NewAgentRepository(adapter)
	syncState := NewApprovalSyncStateRepository(adapter)
	approvals := NewToolApprovalRepository(adapter)
	agentID := id.NewAgentID()
	approvalID := id.NewApprovalID()
	principal := id.Principal("alice@example.com")
	now := time.Now().UTC()
	user := &ports.User{ID: id.NewUserID(), Email: "alice@example.com", CreatedAt: now, UpdatedAt: now}

	return map[string]func() error{
		"CreateUser": func() error { return adapter.CreateUser(ctx, user) },
		"GetUser":    func() error { _, err := adapter.GetUser(ctx, user.ID); return err },
		"UpdateUser": func() error { return adapter.UpdateUser(ctx, user) },
		"DeleteUser": func() error { return adapter.DeleteUser(ctx, user.ID) },
		"ListUsers":  func() error { _, err := adapter.ListUsers(ctx, nil); return err },
		"Agent.Get":  func() error { _, err := agents.Get(ctx, agentID); return err },
		"Agent.Delete": func() error {
			_, err := agents.Delete(ctx, agentID)
			return err
		},
		"Agent.List": func() error { _, err := agents.List(ctx); return err },
		"Agent.GetByClientID": func() error {
			_, err := agents.GetByClientID(ctx, id.ClientID("client-1"))
			return err
		},
		"Agent.GetByClientURI": func() error {
			_, err := agents.GetByClientURI(ctx, "https://agent.example.com/client.json")
			return err
		},
		"ApprovalSyncState.GetVersion": func() error { _, err := syncState.GetVersion(ctx); return err },
		"ToolApproval.Get":             func() error { _, err := approvals.Get(ctx, approvalID); return err },
		"ToolApproval.RevokePermanent": func() error {
			_, err := approvals.RevokePermanent(ctx, approvalID, now)
			return err
		},
		"ToolApproval.ListAllActive": func() error {
			_, err := approvals.ListAllActive(ctx, nil, nil)
			return err
		},
		"ToolApproval.ListPermanentByPrincipal": func() error {
			_, err := approvals.ListPermanentByPrincipal(ctx, principal)
			return err
		},
		"ToolApproval.CountPendingByPrincipalAndAgent": func() error {
			_, err := approvals.CountPendingByPrincipalAndAgent(ctx, principal, agentID)
			return err
		},
		"ToolApproval.CountPendingByAgent": func() error {
			_, err := approvals.CountPendingByAgent(ctx)
			return err
		},
	}
}

func requireStorageErrorKind(t *testing.T, err error) storage.ErrorKind {
	t.Helper()
	storageErr, ok := errors.AsType[*storage.StorageError](err)
	require.True(t, ok, "got %T: %v", err, err)
	return storageErr.Kind
}

func TestStorageErrors_WrappedDeadlineIsTimeout(t *testing.T) {
	for name, call := range storageErrorCalls(newFailingAdapter(t, pgxTimeoutError{})) {
		t.Run(name, func(t *testing.T) {
			err := call()
			assert.Equal(t, storage.ErrorKindTimeout, requireStorageErrorKind(t, err), "error: %v", err)
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		})
	}
}

func TestStorageErrors_DeadlineTextIsNotTimeout(t *testing.T) {
	for name, call := range storageErrorCalls(newFailingAdapter(t, errDeadlineText)) {
		t.Run(name, func(t *testing.T) {
			err := call()
			assert.NotEqual(t, storage.ErrorKindTimeout, requireStorageErrorKind(t, err), "error: %v", err)
			assert.ErrorIs(t, err, errDeadlineText)
		})
	}
}

func TestGetUser_WrappedNoRowsIsNotFound(t *testing.T) {
	adapter := newFailingAdapter(t, wrappedNoRows{})

	_, err := adapter.GetUser(context.Background(), id.NewUserID())

	assert.Equal(t, storage.ErrorKindNotFound, requireStorageErrorKind(t, err), "error: %v", err)
}

// wrappedNoRows wraps sql.ErrNoRows with a different text.
type wrappedNoRows struct{}

func (wrappedNoRows) Error() string { return "get user: no rows" }

func (wrappedNoRows) Unwrap() error { return sql.ErrNoRows }

func TestCreateUser_ClassifiesUniqueViolationByConstraint(t *testing.T) {
	now := time.Now().UTC()
	user := &ports.User{ID: id.NewUserID(), Email: "alice@example.com", CreatedAt: now, UpdatedAt: now}
	tests := map[string]struct {
		err  error
		want storage.ErrorKind
	}{
		"primary key": {
			&pgconn.PgError{Code: "23505", ConstraintName: "users_pkey"},
			storage.ErrorKindConflict,
		},
		"wrapped primary key": {
			wrappedError{&pgconn.PgError{Code: "23505", ConstraintName: "users_pkey"}},
			storage.ErrorKindConflict,
		},
		"other unique constraint": {
			&pgconn.PgError{Code: "23505", ConstraintName: "users_email_key"},
			storage.ErrorKindConnection,
		},
		"other error code on the primary key": {
			&pgconn.PgError{Code: "23503", ConstraintName: "users_pkey"},
			storage.ErrorKindConnection,
		},
		"duplicate key text without a PostgreSQL error": {
			errors.New(`pq: duplicate key value violates unique constraint "users_pkey"`),
			storage.ErrorKindConnection,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			adapter := newFailingAdapter(t, tt.err)

			err := adapter.CreateUser(context.Background(), user)

			assert.Equal(t, tt.want, requireStorageErrorKind(t, err), "error: %v", err)
		})
	}
}

// wrappedError wraps err with a different text.
type wrappedError struct{ err error }

func (e wrappedError) Error() string { return "create user: " + e.err.Error() }

func (e wrappedError) Unwrap() error { return e.err }
