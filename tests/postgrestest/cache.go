package postgrestest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres/v2"
	"golang.org/x/mod/modfile"
)

const (
	modulePath        = "github.com/fergusstrange/embedded-postgres/v2"
	supervisorPackage = modulePath + "/cmd/embedded-postgres"
)

// Prefetch fills the cache that Start reads. It downloads the PostgreSQL distribution, which the
// module pins by SHA-256, and builds the supervisor from the module source that go.sum pins.
// The module's own supervisor download is not used, because the module does not pin its checksum.
// A filled cache needs no network.
func Prefetch(ctx context.Context) error {
	cache, err := cacheDir()
	if err != nil {
		return err
	}
	request := embeddedpostgres.BinaryRequest{Version: distribution, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	installation, err := embeddedpostgres.DownloadProvider{CacheDir: cache}.Acquire(ctx, request)
	if err != nil {
		return fmt.Errorf("download PostgreSQL %s: %w", distribution, err)
	}
	if installation.Release != nil {
		if err := installation.Release(); err != nil {
			return fmt.Errorf("release PostgreSQL %s: %w", distribution, err)
		}
	}
	return buildSupervisor(ctx, cache)
}

func buildSupervisor(ctx context.Context, cache string) error {
	path, err := supervisorPath(cache)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	staging, err := os.MkdirTemp(cache, ".supervisor-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staging) }()

	built := filepath.Join(staging, "supervisor")
	command := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath", "-o", built, supervisorPackage) // #nosec G204 -- fixed arguments.
	command.Dir = root
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("build the supervisor from %s: %w: %s", supervisorPackage, err, output)
	}
	return os.Rename(built, path)
}

// cacheDir is the default cache directory of the embedded-postgres module.
func cacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate the embedded PostgreSQL cache: %w", err)
	}
	dir := filepath.Join(base, "embedded-postgres", "v2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create the embedded PostgreSQL cache: %w", err)
	}
	return dir, nil
}

// supervisorPath includes the module version, so a module update needs a new build.
func supervisorPath(cache string) (string, error) {
	version, err := moduleVersion()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, fmt.Sprintf("supervisor-%s-%s-%s", version, runtime.GOOS, runtime.GOARCH)), nil
}

// moduleVersion reads go.mod, because a test binary does not record the versions of its dependencies.
func moduleVersion() (string, error) {
	root, err := moduleRoot()
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(path) // #nosec G304 -- repository-owned file.
	if err != nil {
		return "", err
	}
	file, err := modfile.ParseLax(path, data, nil)
	if err != nil {
		return "", err
	}
	for _, requirement := range file.Require {
		if requirement.Mod.Path == modulePath {
			return requirement.Mod.Version, nil
		}
	}
	return "", fmt.Errorf("%s does not require %s", path, modulePath)
}

// Go starts a test binary in its package directory. Tests can change the working directory later,
// so the package records it at initialization.
var initialDir, errInitialDir = os.Getwd()

func moduleRoot() (string, error) {
	if errInitialDir != nil {
		return "", errInitialDir
	}
	for dir := initialDir; ; {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("find go.mod: run the tests inside the repository")
		}
		dir = parent
	}
}
