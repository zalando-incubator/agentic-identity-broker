package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgrestest"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

// PostgresFixture is a PostgreSQL database that one scenario owns and addresses by URL,
// for example to run two brokers on one database or to change its schema.
type PostgresFixture struct {
	ConnectionURL string
	dbName        string
	server        *postgrestest.Server
}

// NewPostgresFixture clones the migrated template into a database on the suite's PostgreSQL server.
func NewPostgresFixture(ctx context.Context) (*PostgresFixture, error) {
	dbName, connectionURL, err := cloneMigratedDatabase(ctx)
	if err != nil {
		return nil, err
	}
	return &PostgresFixture{ConnectionURL: connectionURL, dbName: dbName}, nil
}

// NewPostgresFixtureAtVersion provides an isolated historical schema for upgrade journeys.
func NewPostgresFixtureAtVersion(ctx context.Context, version uint) (*PostgresFixture, error) {
	dbName, connectionURL, err := createEmptyDatabase(ctx)
	if err != nil {
		return nil, err
	}
	fixture := &PostgresFixture{ConnectionURL: connectionURL, dbName: dbName}
	if err := fixture.MigrateTo(version); err != nil {
		return nil, errors.Join(err, fixture.Close(ctx))
	}
	return fixture, nil
}

// NewDedicatedPostgresFixture starts a PostgreSQL server of its own with default settings.
// The suite server turns durability off, so a latency measurement that includes commits needs this.
func NewDedicatedPostgresFixture() (*PostgresFixture, error) {
	server, err := postgrestest.Start(nil)
	if err != nil {
		return nil, err
	}
	fixture := &PostgresFixture{ConnectionURL: server.ConnectionURL(postgrestest.AdminDatabase), server: server}
	if err := fixture.MigrateTo(0); err != nil {
		return nil, errors.Join(err, server.Stop())
	}
	return fixture, nil
}

// Close drops the fixture's database, or stops the fixture's dedicated server.
func (f *PostgresFixture) Close(ctx context.Context) error {
	if f == nil {
		return nil
	}
	if f.server != nil {
		err := f.server.Stop()
		f.server = nil
		return err
	}
	if f.dbName == "" {
		return nil
	}
	if err := dropClonedDatabase(ctx, f.dbName); err != nil {
		return err
	}
	f.dbName = ""
	return nil
}

func postgresMigrationsDir() (string, error) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("locate E2E bootstrap source")
	}
	return filepath.Join(filepath.Dir(sourceFile), "..", "..", "..", "migrations"), nil
}

func (f *PostgresFixture) migrationRunner() (*migrate.Migrate, error) {
	migrationsDir, err := postgresMigrationsDir()
	if err != nil {
		return nil, err
	}
	return migrate.New("file://"+migrationsDir, f.ConnectionURL)
}

// ApplyMigrationFile supplies temporary legacy-runtime prerequisites without advancing migration metadata.
func (f *PostgresFixture) ApplyMigrationFile(ctx context.Context, filename string) error {
	migrationsDir, err := postgresMigrationsDir()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(migrationsDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	statement, err := root.ReadFile(filename)
	if err != nil {
		return err
	}
	db, err := sql.Open("pgx", f.ConnectionURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.ExecContext(ctx, string(statement))
	return err
}

// MigrateTo uses zero to apply all migrations.
func (f *PostgresFixture) MigrateTo(version uint) error {
	runner, err := f.migrationRunner()
	if err != nil {
		return err
	}
	defer func() { _, _ = runner.Close() }()
	if version == 0 {
		err = runner.Up()
	} else {
		err = runner.Migrate(version)
	}
	if err == migrate.ErrNoChange {
		return nil
	}
	return err
}

func (f *PostgresFixture) MigrationVersion() (uint, bool, error) {
	runner, err := f.migrationRunner()
	if err != nil {
		return 0, false, err
	}
	defer func() { _, _ = runner.Close() }()
	return runner.Version()
}

// RecoverExternalIDMigration mirrors the runbook's schema guard before clearing dirty metadata.
func (f *PostgresFixture) RecoverExternalIDMigration(ctx context.Context) error {
	version, dirty, err := f.MigrationVersion()
	if err != nil {
		return err
	}
	if version != 47 || !dirty {
		return fmt.Errorf("expected dirty migration 47, got version %d dirty %t", version, dirty)
	}
	db, err := sql.Open("pgx", f.ConnectionURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var oldIndex, newIndex, check bool
	err = db.QueryRowContext(ctx, `SELECT to_regclass('idx_agents_external_id') IS NOT NULL,
		to_regclass('uq_agents_external_id') IS NOT NULL,
		EXISTS(SELECT 1 FROM pg_constraint WHERE conrelid = 'agents'::regclass AND conname = 'chk_agents_external_id_not_empty')`).Scan(&oldIndex, &newIndex, &check)
	if err != nil {
		return err
	}
	if !oldIndex || newIndex || check {
		return fmt.Errorf("migration 47 schema is not unchanged; refusing recovery")
	}
	return f.ForceVersion(46)
}

func (f *PostgresFixture) ForceVersion(version int) error {
	runner, err := f.migrationRunner()
	if err != nil {
		return err
	}
	defer func() { _, _ = runner.Close() }()
	return runner.Force(version)
}
