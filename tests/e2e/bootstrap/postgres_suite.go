package bootstrap

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgresimage"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	sharedPostgresEnvVar     = "E2E_SHARED_POSTGRES_JSON"
	sharedPostgresTemplateDB = "e2e_template"
	templateCloneLockID      = int64(738291045)
)

// SharedPostgresInfo carries connection metadata for the suite-scoped PostgreSQL container
// across Ginkgo parallel worker processes and helper child processes.
type SharedPostgresInfo struct {
	Host       string `json:"host"`
	Port       string `json:"port"`
	User       string `json:"user"`
	Password   string `json:"password"`
	AdminDB    string `json:"admin_db"`
	TemplateDB string `json:"template_db"`
}

func (i *SharedPostgresInfo) dsn(dbName string) string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", i.User, i.Password, i.Host, i.Port, dbName)
}

// SharedPostgresSuite owns a PostgreSQL container started once per E2E suite.
type SharedPostgresSuite struct {
	container testcontainers.Container
	Info      SharedPostgresInfo
}

// Close terminates the suite-owned PostgreSQL container.
func (s *SharedPostgresSuite) Close(ctx context.Context) error {
	if s == nil || s.container == nil {
		return nil
	}
	err := s.container.Terminate(ctx)
	s.container = nil
	return err
}

// StartSharedPostgresSuite starts one PostgreSQL container, prepares a fully migrated template
// database once, and returns the suite handle plus serialized SharedPostgresInfo bytes for
// distribution via Ginkgo SynchronizedBeforeSuite.
func StartSharedPostgresSuite(ctx context.Context) (*SharedPostgresSuite, []byte, error) {
	if os.Getenv("TESTCONTAINERS_RYUK_DISABLED") == "" {
		if err := os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true"); err != nil {
			return nil, nil, fmt.Errorf("set TESTCONTAINERS_RYUK_DISABLED: %w", err)
		}
	}

	image, err := postgresimage.Reference()
	if err != nil {
		return nil, nil, err
	}
	req := testcontainers.ContainerRequest{
		Image:        image,
		ExposedPorts: []string{"5432/tcp"},
		Cmd: []string{
			"postgres",
			"-c", "max_connections=400",
			"-c", "fsync=off",
			"-c", "synchronous_commit=off",
			"-c", "full_page_writes=off",
		},
		Env: map[string]string{
			"POSTGRES_USER":     "testuser",
			"POSTGRES_PASSWORD": "testpass",
			"POSTGRES_DB":       "postgres",
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(120 * time.Second),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		if container != nil {
			termCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if termErr := container.Terminate(termCtx); termErr != nil {
				return nil, nil, errors.Join(
					fmt.Errorf("start shared postgres container: %w", err),
					fmt.Errorf("terminate failed container: %w", termErr),
				)
			}
		}
		return nil, nil, fmt.Errorf("start shared postgres container: %w", err)
	}

	suite := &SharedPostgresSuite{container: container}
	host, err := container.Host(ctx)
	if err != nil {
		_ = suite.Close(ctx)
		return nil, nil, fmt.Errorf("get postgres host: %w", err)
	}
	mappedPort, err := container.MappedPort(ctx, "5432")
	if err != nil {
		_ = suite.Close(ctx)
		return nil, nil, fmt.Errorf("get postgres port: %w", err)
	}

	suite.Info = SharedPostgresInfo{
		Host:       host,
		Port:       mappedPort.Port(),
		User:       "testuser",
		Password:   "testpass",
		AdminDB:    "postgres",
		TemplateDB: sharedPostgresTemplateDB,
	}

	if err := prepareMigratedTemplate(ctx, &suite.Info); err != nil {
		_ = suite.Close(ctx)
		return nil, nil, err
	}

	data, err := json.Marshal(suite.Info) // #nosec G117 -- disposable local test-container password that Ginkgo worker processes need to connect.
	if err != nil {
		_ = suite.Close(ctx)
		return nil, nil, fmt.Errorf("marshal shared postgres info: %w", err)
	}
	return suite, data, nil
}

func prepareMigratedTemplate(ctx context.Context, info *SharedPostgresInfo) error {
	adminDB, err := sql.Open("pgx", info.dsn(info.AdminDB))
	if err != nil {
		return fmt.Errorf("open postgres admin connection: %w", err)
	}
	defer func() { _ = adminDB.Close() }()

	if _, err := adminDB.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE %s", info.TemplateDB)); err != nil {
		return fmt.Errorf("create template database %s: %w", info.TemplateDB, err)
	}

	migrationsDir, err := postgresMigrationsDir()
	if err != nil {
		return err
	}
	m, err := migrate.New("file://"+migrationsDir, info.dsn(info.TemplateDB))
	if err != nil {
		return fmt.Errorf("create migrator for template database: %w", err)
	}
	upErr := m.Up()
	srcErr, dbErr := m.Close()
	if upErr != nil && !errors.Is(upErr, migrate.ErrNoChange) {
		return fmt.Errorf("migrate template database: %w", upErr)
	}
	if srcErr != nil {
		return fmt.Errorf("close migration source: %w", srcErr)
	}
	if dbErr != nil {
		return fmt.Errorf("close migration db: %w", dbErr)
	}

	// Ensure no lingering sessions remain on the template database before cloning.
	_, _ = adminDB.ExecContext(ctx,
		"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()",
		info.TemplateDB,
	)
	if _, err := adminDB.ExecContext(ctx, fmt.Sprintf("ALTER DATABASE %s WITH is_template = true", info.TemplateDB)); err != nil {
		return fmt.Errorf("mark %s as template: %w", info.TemplateDB, err)
	}
	return nil
}

type sharedPGClient struct {
	info    SharedPostgresInfo
	adminDB *sql.DB
	owned   *SharedPostgresSuite
}

var (
	sharedPGMu  sync.Mutex
	sharedPG    *sharedPGClient
	clonedDBSeq atomic.Uint64
)

// ConfigureSharedPostgresFromBytes configures this worker process to clone databases from
// a suite-level PostgreSQL container started on process 1. It also exports E2E_SHARED_POSTGRES_JSON
// so child test processes inherit the same container.
func ConfigureSharedPostgresFromBytes(data []byte) error {
	var info SharedPostgresInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return fmt.Errorf("unmarshal shared postgres info: %w", err)
	}
	if err := os.Setenv(sharedPostgresEnvVar, string(data)); err != nil {
		return fmt.Errorf("set %s: %w", sharedPostgresEnvVar, err)
	}

	sharedPGMu.Lock()
	defer sharedPGMu.Unlock()
	if sharedPG != nil && sharedPG.adminDB != nil {
		_ = sharedPG.adminDB.Close()
	}
	adminDB, err := openAdminPool(&info)
	if err != nil {
		return err
	}
	sharedPG = &sharedPGClient{info: info, adminDB: adminDB}
	return nil
}

// ClearSharedPostgres closes the process-local PostgreSQL admin pool and clears the env var.
func ClearSharedPostgres() {
	sharedPGMu.Lock()
	client := sharedPG
	sharedPG = nil
	sharedPGMu.Unlock()

	_ = os.Unsetenv(sharedPostgresEnvVar)
	if client == nil {
		return
	}
	if client.adminDB != nil {
		_ = client.adminDB.Close()
	}
	if client.owned != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = client.owned.Close(ctx)
	}
}

func openAdminPool(info *SharedPostgresInfo) (*sql.DB, error) {
	db, err := sql.Open("pgx", info.dsn(info.AdminDB))
	if err != nil {
		return nil, fmt.Errorf("open shared postgres admin pool: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	return db, nil
}

func ensureSharedPGClient(ctx context.Context) (*sharedPGClient, error) {
	sharedPGMu.Lock()
	defer sharedPGMu.Unlock()

	if sharedPG != nil {
		return sharedPG, nil
	}

	if raw := os.Getenv(sharedPostgresEnvVar); raw != "" {
		var info SharedPostgresInfo
		if err := json.Unmarshal([]byte(raw), &info); err != nil {
			return nil, fmt.Errorf("parse %s: %w", sharedPostgresEnvVar, err)
		}
		adminDB, err := openAdminPool(&info)
		if err != nil {
			return nil, err
		}
		sharedPG = &sharedPGClient{info: info, adminDB: adminDB}
		return sharedPG, nil
	}

	suite, raw, err := StartSharedPostgresSuite(ctx)
	if err != nil {
		return nil, err
	}
	_ = os.Setenv(sharedPostgresEnvVar, string(raw))
	adminDB, err := openAdminPool(&suite.Info)
	if err != nil {
		_ = suite.Close(ctx)
		return nil, err
	}
	sharedPG = &sharedPGClient{info: suite.Info, adminDB: adminDB, owned: suite}
	return sharedPG, nil
}

// cloneMigratedDatabase uses SQL over an admin pool plus a PostgreSQL advisory lock rather
// than sharing tests/integration/bootstrap/postgres.go, because parallel Ginkgo workers and
// child processes receive only SharedPostgresInfo JSON and do not hold a container handle.
func cloneMigratedDatabase(ctx context.Context) (string, string, error) {
	client, err := ensureSharedPGClient(ctx)
	if err != nil {
		return "", "", err
	}
	dbName := fmt.Sprintf("e2e_%d_%d", os.Getpid(), clonedDBSeq.Add(1))

	conn, err := client.adminDB.Conn(ctx)
	if err != nil {
		return "", "", fmt.Errorf("acquire admin connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", templateCloneLockID); err != nil {
		return "", "", fmt.Errorf("acquire template clone lock: %w", err)
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", templateCloneLockID)
	}()

	if _, err := conn.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE %s WITH TEMPLATE %s", dbName, client.info.TemplateDB)); err != nil {
		return "", "", fmt.Errorf("clone template database %s to %s: %w", client.info.TemplateDB, dbName, err)
	}
	return dbName, client.info.dsn(dbName), nil
}

func dropClonedDatabase(ctx context.Context, dbName string) error {
	sharedPGMu.Lock()
	client := sharedPG
	sharedPGMu.Unlock()
	if client == nil || client.adminDB == nil || dbName == "" {
		return nil
	}
	_, _ = client.adminDB.ExecContext(ctx,
		"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()",
		dbName,
	)
	_, err := client.adminDB.ExecContext(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS %s", dbName))
	return err
}
