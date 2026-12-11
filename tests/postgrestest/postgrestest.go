// Package postgrestest starts the embedded PostgreSQL server that every PostgreSQL-backed Go test uses.
//
// A test run never uses the network. `just postgres-prefetch` downloads the PostgreSQL distribution
// and builds the supervisor before the first run. A start without them fails and names that recipe.
package postgrestest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres/v2"
)

const (
	// MajorVersion is the PostgreSQL major version that Go tests run. It matches the image in
	// build/docker/Dockerfile.postgres and the Helm chart.
	MajorVersion = 17
	// Host is the loopback address that the server listens on.
	Host = "127.0.0.1"
	// User is the superuser of the server.
	User = "testuser"
	// Password is the password of User.
	Password = "testpass"
	// AdminDatabase exists on every server.
	AdminDatabase = "postgres"
	// RunAsEnv names the existing account that PostgreSQL runs as when the test process is root.
	RunAsEnv = "TEST_POSTGRES_RUN_AS"
	// PrefetchRecipe fills the cache that Start reads.
	PrefetchRecipe = "just postgres-prefetch"

	distribution = embeddedpostgres.V17
)

var errNotPrefetched = errors.New("embedded PostgreSQL is not in the local cache")

// Server is a running embedded PostgreSQL server.
type Server struct {
	database *embeddedpostgres.EmbeddedPostgres
	port     string
	toolsDir string
}

// Start starts a PostgreSQL server on a free loopback port. The settings are server parameters,
// such as max_connections.
func Start(settings map[string]string) (*Server, error) {
	cache, err := cacheDir()
	if err != nil {
		return nil, err
	}
	return start(cache, settings)
}

func start(cache string, settings map[string]string) (*Server, error) {
	supervisor, err := supervisorPath(cache)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(supervisor); err != nil {
		return nil, notPrefetched(err)
	}
	identity, err := resolveRunAs(os.Geteuid(), os.Getenv(RunAsEnv))
	if err != nil {
		return nil, err
	}

	// initdb takes the time zone of the machine; tests run in UTC like the PostgreSQL image.
	parameters := map[string]string{"TimeZone": "UTC"}
	maps.Copy(parameters, settings)

	config := embeddedpostgres.DefaultConfig().
		Version(distribution).
		Port(0).
		Username(User).
		Password(Password).
		Database(AdminDatabase).
		Locale("C").
		Encoding("UTF8").
		Provider(cachedDistribution{cacheDir: cache}).
		Supervisor(supervisor).
		StartParameters(parameters)
	if identity != nil {
		config = config.RunAs(*identity)
	}

	database := embeddedpostgres.NewDatabase(config)
	if err := database.Start(); err != nil {
		if errors.Is(err, errNotPrefetched) {
			return nil, notPrefetched(err)
		}
		return nil, fmt.Errorf("start embedded PostgreSQL: %w", err)
	}
	info := database.Info()
	server := &Server{
		database: database,
		port:     strconv.FormatUint(uint64(info.Port), 10),
		toolsDir: filepath.Join(info.BinariesDir, "bin"),
	}
	if err := server.checkMajorVersion(); err != nil {
		return nil, errors.Join(err, server.Stop())
	}
	return server, nil
}

func notPrefetched(cause error) error {
	return fmt.Errorf("%w: run `%s` once with network access: %w", errNotPrefetched, PrefetchRecipe, cause)
}

func (s *Server) checkMajorVersion() error {
	output, err := s.Run(context.Background(), "psql", "-X", "-At", "-d", AdminDatabase, "-c", "SHOW server_version_num")
	if err != nil {
		return fmt.Errorf("read server_version_num: %w", err)
	}
	number, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		return fmt.Errorf("parse server_version_num %q: %w", output, err)
	}
	if major := number / 10000; major != MajorVersion {
		return fmt.Errorf("embedded PostgreSQL has major version %d, tests require %d", major, MajorVersion)
	}
	return nil
}

// Stop stops the server and removes its data directory.
func (s *Server) Stop() error {
	return s.database.Close()
}

// Port returns the TCP port that the server listens on.
func (s *Server) Port() string {
	return s.port
}

// ConnectionURL returns the connection URL of one database on the server.
func (s *Server) ConnectionURL(database string) string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", User, Password, Host, s.port, database)
}

// Run executes a client tool of the embedded distribution, such as psql, createdb, or dropdb,
// against the server. It returns the combined output of the tool.
func (s *Server) Run(ctx context.Context, tool string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, filepath.Join(s.toolsDir, tool), args...) // #nosec G204 -- test helper runs a tool of the pinned distribution.
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if !strings.HasPrefix(strings.ToUpper(name), "PG") {
			command.Env = append(command.Env, variable)
		}
	}
	command.Env = append(command.Env,
		"PGHOST="+Host,
		"PGPORT="+s.port,
		"PGUSER="+User,
		"PGPASSWORD="+Password,
		"PGCLIENTENCODING=UTF8",
		"LC_ALL=C",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s: %w: %s", tool, err, output)
	}
	return output, nil
}

// cachedDistribution reads the PostgreSQL distribution from the cache and never downloads it.
type cachedDistribution struct {
	cacheDir string
}

func (p cachedDistribution) Acquire(ctx context.Context, request embeddedpostgres.BinaryRequest) (*embeddedpostgres.Installation, error) {
	installation, err := embeddedpostgres.DownloadProvider{CacheDir: p.cacheDir, Offline: true}.Acquire(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNotPrefetched, err)
	}
	return installation, nil
}
