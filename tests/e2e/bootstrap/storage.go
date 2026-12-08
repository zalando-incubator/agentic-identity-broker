// Package bootstrap provides test infrastructure for E2E testing.
package bootstrap

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"
	"time"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type clonedDBEntry struct {
	dbName  string
	connURL string
}

var (
	clonedDBMu sync.Mutex
	clonedDBs  = make(map[*storageadapter.Adapter]clonedDBEntry)
)

// StorageFactory creates isolated PostgreSQL-backed storage instances for E2E tests.
// Each call to NewTestStorage clones a fresh database from the suite's migrated template
// database and wires the production storage.Adapter against PostgreSQL.
type StorageFactory struct {
	logger *slog.Logger
}

// NewStorageFactory creates a new StorageFactory.
func NewStorageFactory(logger *slog.Logger) *StorageFactory {
	return &StorageFactory{
		logger: logger,
	}
}

// NewTestStorage creates a fresh PostgreSQL storage adapter backed by an isolated cloned
// database for a single test.
func (f *StorageFactory) NewTestStorage() (*storageadapter.Adapter, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	dbName, connURL, err := cloneMigratedDatabase(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to clone test database: %w", err)
	}

	config := &ports.StorageConfig{
		Backend: "postgres",
		Postgres: ports.PostgresConfig{
			ConnectionURL: connURL,
		},
		Timeouts: ports.StorageTimeouts{
			Read:  5 * time.Second,
			Write: 10 * time.Second,
		},
	}

	logger := f.logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	adapter, err := storageadapter.NewAdapter(config, logger)
	if err != nil {
		_ = dropClonedDatabase(ctx, dbName)
		return nil, fmt.Errorf("failed to create test storage: %w", err)
	}

	clonedDBMu.Lock()
	clonedDBs[adapter] = clonedDBEntry{dbName: dbName, connURL: connURL}
	clonedDBMu.Unlock()

	return adapter, nil
}

// ConnectionURLForStorage returns the PostgreSQL connection URL for an adapter created by
// NewTestStorage, or an empty string if the adapter was not registered by StorageFactory.
func ConnectionURLForStorage(storage *storageadapter.Adapter) string {
	clonedDBMu.Lock()
	defer clonedDBMu.Unlock()
	return clonedDBs[storage].connURL
}

// ExecSQL executes a SQL statement directly against an adapter's cloned PostgreSQL database.
// Intended only for test setup that intentionally bypasses domain validation or referential guards.
func ExecSQL(ctx context.Context, storage *storageadapter.Adapter, query string, args ...any) error {
	connURL := ConnectionURLForStorage(storage)
	if connURL == "" {
		return fmt.Errorf("no PostgreSQL connection URL registered for storage adapter")
	}
	db, err := sql.Open("pgx", connURL)
	if err != nil {
		return fmt.Errorf("open test database: %w", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("exec SQL: %w", err)
	}
	return nil
}

// SetGrantValidUntil updates valid_until directly in PostgreSQL so E2E tests can seed
// expired or backdated grants while bypassing domain creation validation.
func SetGrantValidUntil(ctx context.Context, storage *storageadapter.Adapter, grantID id.GrantID, validUntil time.Time) error {
	connURL := ConnectionURLForStorage(storage)
	if connURL == "" {
		return fmt.Errorf("no PostgreSQL connection URL registered for storage adapter")
	}
	db, err := sql.Open("pgx", connURL)
	if err != nil {
		return fmt.Errorf("open test database: %w", err)
	}
	defer func() { _ = db.Close() }()

	result, err := db.ExecContext(ctx, "UPDATE user_grants SET valid_until = $1 WHERE id = $2", validUntil.UTC(), grantID.String())
	if err != nil {
		return fmt.Errorf("update user_grants.valid_until: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated user_grants rows: %w", err)
	}
	if rows != 1 {
		return fmt.Errorf("expected 1 updated grant row for %s, got %d", grantID, rows)
	}
	return nil
}

// HealthCheck verifies storage is operational.
func (f *StorageFactory) HealthCheck(storage *storageadapter.Adapter) error {
	if storage == nil {
		return fmt.Errorf("storage is nil")
	}

	ctx := context.Background()
	if err := storage.HealthCheck(ctx); err != nil {
		return fmt.Errorf("storage health check failed: %w", err)
	}

	return nil
}

// CloseStorage gracefully closes a storage adapter and drops its cloned test database.
func (f *StorageFactory) CloseStorage(storage *storageadapter.Adapter) error {
	if storage == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	closeErr := storage.Close(ctx)

	clonedDBMu.Lock()
	entry, ok := clonedDBs[storage]
	delete(clonedDBs, storage)
	clonedDBMu.Unlock()

	var dropErr error
	if ok && entry.dbName != "" {
		dropErr = dropClonedDatabase(ctx, entry.dbName)
	}

	if closeErr != nil {
		return fmt.Errorf("failed to close storage: %w", closeErr)
	}
	if dropErr != nil {
		return fmt.Errorf("failed to drop cloned test database %s: %w", entry.dbName, dropErr)
	}
	return nil
}
