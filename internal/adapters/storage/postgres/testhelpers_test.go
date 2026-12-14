//go:build integration
// +build integration

package postgres

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgrestest"
)

var (
	sharedTestServer *postgrestest.Server

	templateDBs   = map[string]string{}
	templateDBsMu sync.Mutex
	databaseSeq   atomic.Uint64
)

func TestMain(m *testing.M) {
	flag.Parse()
	if !testing.Short() {
		server, err := postgrestest.Start(nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "PostgreSQL integration tests need embedded PostgreSQL: %v\n", err)
			os.Exit(1)
		}
		sharedTestServer = server
	}

	code := m.Run()

	if sharedTestServer != nil {
		if err := sharedTestServer.Stop(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to stop shared PostgreSQL server: %v\n", err)
		}
	}

	os.Exit(code)
}

func TestShortModeBypassesServerStartup(t *testing.T) {
	if !testing.Short() {
		t.Skip("short mode only")
	}

	require.Nil(t, sharedTestServer)
}

func requireSharedTestServer(t *testing.T) *postgrestest.Server {
	t.Helper()

	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	return sharedTestServer
}

func nextDatabaseName(prefix string) string {
	sanitized := sanitizeDatabaseName(prefix)
	seq := databaseSeq.Add(1)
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

func buildConnString(dbName string) string {
	return sharedTestServer.ConnectionURL(dbName)
}

// runTool runs a client tool of the embedded distribution on the host.
func runTool(t *testing.T, tool string, args ...string) {
	t.Helper()

	_, err := requireSharedTestServer(t).Run(context.Background(), tool, args...)
	require.NoErrorf(t, err, "%s %s failed", tool, strings.Join(args, " "))
}

func createDatabase(t *testing.T, dbName string, templateName string) {
	t.Helper()
	args := []string{"--maintenance-db=" + postgrestest.AdminDatabase}
	if templateName != "" {
		args = append(args, "-T", templateName)
	}
	args = append(args, dbName)
	runTool(t, "createdb", args...)
}

func dropDatabase(t *testing.T, dbName string) {
	t.Helper()
	terminateDatabaseConnections(t, dbName)
	runTool(t, "dropdb", "--if-exists", "--maintenance-db="+postgrestest.AdminDatabase, dbName)
}

func terminateDatabaseConnections(t *testing.T, dbName string) {
	t.Helper()
	sql := fmt.Sprintf("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '%s' AND pid <> pg_backend_pid();", dbName)
	runTool(t, "psql", "-X", "-d", postgrestest.AdminDatabase, "-c", sql)
}

func ensureTemplateDatabase(t *testing.T, templateKey string, provision func(t *testing.T, dbName string)) string {
	t.Helper()

	templateDBsMu.Lock()
	defer templateDBsMu.Unlock()

	if name, ok := templateDBs[templateKey]; ok {
		return name
	}

	name := nextDatabaseName("template_" + templateKey)
	createDatabase(t, name, "")
	provision(t, name)
	templateDBs[templateKey] = name
	return name
}

func setupDatabaseFromTemplate(t *testing.T, templateKey string, provision func(t *testing.T, dbName string)) (string, func()) {
	t.Helper()

	requireSharedTestServer(t)
	templateName := ensureTemplateDatabase(t, templateKey, provision)
	dbName := nextDatabaseName("test_" + templateKey)
	createDatabase(t, dbName, templateName)

	cleanup := func() {
		dropDatabase(t, dbName)
	}
	return buildConnString(dbName), cleanup
}

func setupMigratedConnString(t *testing.T) (string, func()) {
	t.Helper()
	return setupDatabaseFromTemplate(t, "full_migrations", func(t *testing.T, dbName string) {
		applyMigrationsToDatabase(t, dbName)
	})
}

func setupMigratedAdapter(t *testing.T) (*Adapter, func()) {
	t.Helper()

	connString, cleanup := setupMigratedConnString(t)
	config := testStorageConfig(connString)
	adapter, err := NewAdapter(config, slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	ctx := context.Background()
	require.NoError(t, adapter.Initialize(ctx))

	return adapter, func() {
		require.NoError(t, adapter.Close(ctx))
		cleanup()
	}
}

func newTestMigrationRunner(t *testing.T, dbName string) *migrate.Migrate {
	t.Helper()
	projectRoot, err := findProjectRoot()
	require.NoError(t, err)
	migrationsDir := filepath.Join(projectRoot, "migrations")
	connStr := buildConnString(dbName)
	m, err := migrate.New("file://"+migrationsDir, connStr)
	require.NoError(t, err)
	return m
}

func applyMigrationsToDatabase(t *testing.T, dbName string) {
	t.Helper()

	m := newTestMigrationRunner(t, dbName)
	defer func() { _, _ = m.Close() }()
	require.NoError(t, m.Up())
}

// applyMigrationsUpToDatabase applies migrations through the requested version.
func applyMigrationsUpToDatabase(t *testing.T, dbName string, upTo int) {
	t.Helper()

	m := newTestMigrationRunner(t, dbName)
	defer func() { _, _ = m.Close() }()
	require.NoError(t, m.Migrate(uint(upTo)))
}

func TestBoundedMigrationFixture_ReachesMigration031(t *testing.T) {
	connString, cleanup := setupDatabaseFromTemplate(t, "bounded_migration_031", func(t *testing.T, dbName string) {
		applyMigrationsUpToDatabase(t, dbName, 31)
	})
	defer cleanup()

	db, err := sql.Open("pgx", connString)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()

	var exists bool
	err = db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_name = 'thirdparty_oauth2_services' AND column_name = 'token_endpoint_auth_method'
	)`).Scan(&exists)
	require.NoError(t, err)
	require.True(t, exists, "bounded fixture must apply migration 031")
}

// findProjectRoot walks up the directory tree to find the project root.
func findProjectRoot() (string, error) {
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

// setupAgentTestDBWithCIMD creates a test database with all migrations applied.
// Use for tests that exercise CIMD features (ClientURIs, GetByClientURI).
func setupAgentTestDBWithCIMD(t *testing.T) (*Adapter, func()) {
	t.Helper()
	return setupMigratedAdapter(t)
}

// testStorageConfig creates a StorageConfig for integration testing with the given connection string.
func testStorageConfig(connString string) *ports.StorageConfig {
	return &ports.StorageConfig{
		Backend: "postgres",
		Postgres: ports.PostgresConfig{
			ConnectionURL: connString,
		},
		Timeouts: ports.StorageTimeouts{
			Read:  5 * time.Second,
			Write: 10 * time.Second,
		},
	}
}

// seedPermissionSet inserts a permission_sets row so verifyPermissionSetExistenceInTx can find it.
// Must be called before creating UserGrant rows that reference the given permission set ID.
func seedPermissionSet(t *testing.T, adapter *Adapter, psID id.PermissionSetID) {
	t.Helper()
	_, err := adapter.db.ExecContext(context.Background(),
		`INSERT INTO permission_sets (id, name, description, created_at, updated_at)
		 VALUES ($1, $2, 'test permission set', NOW(), NOW())
		 ON CONFLICT DO NOTHING`,
		psID.String(), "test-ps-"+psID.String()[:8],
	)
	require.NoError(t, err, "failed to seed permission set %s", psID)
}

// attachTestPermissionSet gives an agent the persisted permission-set reference required by repository validation.
func attachTestPermissionSet(t *testing.T, adapter *Adapter, agent *storage.Agent) {
	t.Helper()
	if len(agent.PermissionSets) > 0 {
		return
	}

	permissionSetID := id.NewPermissionSetID()
	seedPermissionSet(t, adapter, permissionSetID)
	agent.PermissionSets = []storage.AgentPermissionSetEntry{{
		PermissionSetID: permissionSetID,
		RequirementType: storage.RequirementTypeOptional,
	}}
}
