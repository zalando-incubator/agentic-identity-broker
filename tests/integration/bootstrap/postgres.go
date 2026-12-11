package bootstrap

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgrestest"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/stretchr/testify/require"
)

type SharedPostgres struct {
	server *postgrestest.Server

	templateMu  sync.Mutex
	templateDBs map[string]string
	databaseSeq atomic.Uint64
}

var (
	sharedPostgresOnce sync.Once
	sharedPostgresInst *SharedPostgres
	sharedPostgresErr  error
)

// RequireSharedPostgres starts or reuses the embedded PostgreSQL server of the package.
// A server that cannot start fails the test.
func RequireSharedPostgres(t *testing.T) *SharedPostgres {
	t.Helper()

	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	sharedPostgresOnce.Do(func() {
		var server *postgrestest.Server
		server, sharedPostgresErr = postgrestest.Start(nil)
		if sharedPostgresErr == nil {
			sharedPostgresInst = &SharedPostgres{server: server, templateDBs: map[string]string{}}
		}
	})
	require.NoError(t, sharedPostgresErr, "PostgreSQL integration tests need embedded PostgreSQL")

	return sharedPostgresInst
}

func TerminateSharedPostgres() error {
	if sharedPostgresInst == nil || sharedPostgresInst.server == nil {
		return nil
	}

	err := sharedPostgresInst.server.Stop()
	sharedPostgresInst.server = nil
	sharedPostgresInst.templateDBs = nil
	return err
}

func (pg *SharedPostgres) SetupDatabaseFromTemplate(
	t *testing.T,
	templateKey string,
	provision func(t *testing.T, dbName string),
) (string, string, func()) {
	t.Helper()

	templateName := pg.ensureTemplateDatabase(t, templateKey, provision)
	return pg.cloneDatabase(t, "test_"+templateKey, templateName)
}

func (pg *SharedPostgres) cloneDatabase(t *testing.T, prefix, templateName string) (string, string, func()) {
	t.Helper()
	dbName := pg.nextDatabaseName(prefix)
	pg.createDatabase(t, dbName, templateName)

	cleanup := func() {
		pg.dropDatabase(t, dbName)
	}

	return dbName, pg.ConnectionString(dbName), cleanup
}

func (pg *SharedPostgres) SetupMigratedDatabase(t *testing.T) (string, string, func()) {
	t.Helper()

	return pg.cloneDatabase(t, "test_full_migrations", pg.MigratedTemplateName(t))
}

// MigratedTemplateName returns the shared, fully migrated template for other test fixtures.
func (pg *SharedPostgres) MigratedTemplateName(t *testing.T) string {
	t.Helper()
	return pg.ensureTemplateDatabase(t, "full_migrations", func(t *testing.T, dbName string) {
		migrationRunner := pg.newMigrationRunner(t, dbName)
		defer func() { _, _ = migrationRunner.Close() }()
		err := migrationRunner.Up()
		if err != migrate.ErrNoChange {
			require.NoError(t, err)
		}
	})
}

func (pg *SharedPostgres) ConnectionString(dbName string) string {
	return pg.server.ConnectionURL(dbName)
}

func (pg *SharedPostgres) ApplyMigrationsUpTo(t *testing.T, dbName string, upTo uint) {
	t.Helper()

	migrationRunner := pg.newMigrationRunner(t, dbName)
	defer func() { _, _ = migrationRunner.Close() }()
	err := migrationRunner.Migrate(upTo)
	if err != migrate.ErrNoChange {
		require.NoError(t, err)
	}
}

func (pg *SharedPostgres) newMigrationRunner(t *testing.T, dbName string) *migrate.Migrate {
	t.Helper()

	migrationRunner, err := migrate.New("file://"+projectMigrationsDir(t), pg.ConnectionString(dbName))
	require.NoError(t, err)
	return migrationRunner
}

func (pg *SharedPostgres) ApplyMigration(t *testing.T, dbName, filename string) {
	t.Helper()

	pg.applyMigration(t, dbName, projectMigrationsDir(t), filename)
}

func projectMigrationsDir(t *testing.T) string {
	t.Helper()
	projectRoot, err := FindProjectRoot()
	require.NoError(t, err, "Failed to find project root")
	return filepath.Join(projectRoot, "migrations")
}

func (pg *SharedPostgres) applyMigration(t *testing.T, dbName, migrationsDir, filename string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(migrationsDir, filename)) // #nosec G304 -- test helper reads repository-owned migration filenames.
	require.NoErrorf(t, err, "Failed to read migration file %s", filename)
	pg.ExecuteSQL(t, dbName, string(data))
}

func (pg *SharedPostgres) QuerySQL(t *testing.T, dbName, query string) string {
	t.Helper()
	return strings.TrimSpace(pg.execPSQL(t, dbName, "-t", "-A", "-c", query))
}

func (pg *SharedPostgres) ExecuteSQL(t *testing.T, dbName, query string) {
	t.Helper()
	_ = pg.execPSQL(t, dbName, "-c", query)
}

func (pg *SharedPostgres) execPSQL(t *testing.T, dbName string, args ...string) string {
	t.Helper()

	return pg.runTool(t, "psql", append([]string{"-X", "-d", dbName}, args...)...)
}

// runTool runs a client tool of the embedded distribution on the host.
func (pg *SharedPostgres) runTool(t *testing.T, tool string, args ...string) string {
	t.Helper()

	output, err := pg.server.Run(context.Background(), tool, args...)
	require.NoErrorf(t, err, "%s %s failed", tool, strings.Join(args, " "))
	return string(output)
}

func (pg *SharedPostgres) ensureTemplateDatabase(t *testing.T, templateKey string, provision func(t *testing.T, dbName string)) string {
	t.Helper()

	pg.templateMu.Lock()
	defer pg.templateMu.Unlock()

	if templateName, ok := pg.templateDBs[templateKey]; ok {
		return templateName
	}

	templateName := pg.nextDatabaseName("template_" + templateKey)
	pg.createDatabase(t, templateName, "")
	provision(t, templateName)
	pg.templateDBs[templateKey] = templateName
	return templateName
}

func (pg *SharedPostgres) createDatabase(t *testing.T, dbName, templateName string) {
	t.Helper()

	args := []string{"--maintenance-db=" + postgrestest.AdminDatabase}
	if templateName != "" {
		args = append(args, "-T", templateName)
	}
	args = append(args, dbName)
	pg.runTool(t, "createdb", args...)
}

func (pg *SharedPostgres) dropDatabase(t *testing.T, dbName string) {
	t.Helper()
	pg.terminateDatabaseConnections(t, dbName)
	pg.runTool(t, "dropdb", "--if-exists", "--maintenance-db="+postgrestest.AdminDatabase, dbName)
}

func (pg *SharedPostgres) terminateDatabaseConnections(t *testing.T, dbName string) {
	t.Helper()
	pg.execPSQL(t, postgrestest.AdminDatabase, "-c", fmt.Sprintf(
		"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '%s' AND pid <> pg_backend_pid();",
		dbName,
	))
}

func (pg *SharedPostgres) nextDatabaseName(prefix string) string {
	sanitized := sanitizeDatabaseName(prefix)
	seq := pg.databaseSeq.Add(1)
	name := fmt.Sprintf("%s_%d", sanitized, seq)
	if len(name) > 63 {
		name = name[:63]
	}
	return name
}

func sanitizeDatabaseName(prefix string) string {
	re := regexp.MustCompile(`[^a-zA-Z0-9_]+`)
	sanitized := re.ReplaceAllString(prefix, "_")
	sanitized = strings.Trim(sanitized, "_")
	if sanitized == "" {
		return "testdb"
	}
	return sanitized
}

func FindProjectRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not find project root")
		}
		dir = parent
	}
}
