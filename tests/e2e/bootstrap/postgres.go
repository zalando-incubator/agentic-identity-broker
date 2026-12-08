package bootstrap

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgresimage"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

type PostgresFixture struct {
	container     testcontainers.Container
	ConnectionURL string
}

func CanAccessContainerRuntime() error {
	if err := exec.Command("docker", "ps").Run(); err == nil {
		return nil
	}
	return fmt.Errorf("docker is not accessible")
}

// DisableReaperForRemoteDocker turns off the testcontainers reaper when DOCKER_HOST names a remote
// runtime, unless TESTCONTAINERS_RYUK_DISABLED is already set. testcontainers reads this setting
// once per process, so every container-backed scenario calls this before it starts a container;
// otherwise the reaper setting depends on which scenario the randomized order runs first.
func DisableReaperForRemoteDocker() error {
	if os.Getenv("DOCKER_HOST") == "" || os.Getenv("TESTCONTAINERS_RYUK_DISABLED") != "" {
		return nil
	}
	if err := os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true"); err != nil {
		return fmt.Errorf("set TESTCONTAINERS_RYUK_DISABLED: %w", err)
	}
	return nil
}

func NewPostgresFixture(ctx context.Context) (*PostgresFixture, error) {
	if err := DisableReaperForRemoteDocker(); err != nil {
		return nil, err
	}

	image, err := postgresimage.Reference()
	if err != nil {
		return nil, err
	}
	request := testcontainers.ContainerRequest{
		Image:        image,
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_USER":     "testuser",
			"POSTGRES_PASSWORD": "testpass",
			"POSTGRES_DB":       "testdb",
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(120 * time.Second),
	}
	containerRequest := testcontainers.GenericContainerRequest{
		ContainerRequest: request,
		Started:          true,
	}

	container, err := testcontainers.GenericContainer(ctx, containerRequest)
	if err != nil {
		return nil, err
	}
	fixture := &PostgresFixture{container: container}
	if err := fixture.initialize(ctx); err != nil {
		_ = fixture.Close(ctx)
		return nil, err
	}
	return fixture, nil
}

func (f *PostgresFixture) Close(ctx context.Context) error {
	if f == nil || f.container == nil {
		return nil
	}
	if err := f.container.Terminate(ctx); err != nil {
		return err
	}
	f.container = nil
	return nil
}

func (f *PostgresFixture) initialize(ctx context.Context) error {
	host, err := f.container.Host(ctx)
	if err != nil {
		return err
	}
	port, err := f.container.MappedPort(ctx, "5432")
	if err != nil {
		return err
	}
	f.ConnectionURL = fmt.Sprintf("postgres://testuser:testpass@%s:%s/testdb?sslmode=disable", host, port.Port())

	return f.MigrateTo(0)
}

// NewPostgresFixtureAtVersion provides an isolated historical schema for upgrade journeys.
func NewPostgresFixtureAtVersion(ctx context.Context, version uint) (*PostgresFixture, error) {
	fixture, err := NewPostgresFixture(ctx)
	if err != nil {
		return nil, err
	}
	if err := fixture.MigrateTo(version); err != nil {
		_ = fixture.Close(ctx)
		return nil, err
	}
	return fixture, nil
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
