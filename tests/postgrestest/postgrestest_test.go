package postgrestest

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestMajorVersionMatchesDockerfileAndHelmChart(t *testing.T) {
	major := strconv.Itoa(MajorVersion)
	require.True(t, strings.HasPrefix(string(distribution), major+"."),
		"embedded distribution %s must be PostgreSQL %s", distribution, major)

	dockerfile, err := os.ReadFile("../../build/docker/Dockerfile.postgres")
	require.NoError(t, err)
	image := regexp.MustCompile(`(?m)^FROM postgres:(\d+)-alpine@sha256:[0-9a-f]{64}$`).FindSubmatch(dockerfile)
	require.NotNil(t, image, "build/docker/Dockerfile.postgres must name an alpine tag pinned by digest")
	require.Equal(t, major, string(image[1]),
		"Go tests must run the PostgreSQL major version of build/docker/Dockerfile.postgres")

	data, err := os.ReadFile("../../charts/agentic-identity-broker/values.yaml")
	require.NoError(t, err)
	var values struct {
		PostgreSQL struct {
			Operator struct {
				Version string `yaml:"version"`
			} `yaml:"operator"`
		} `yaml:"postgresql"`
		Migration struct {
			Grants struct {
				Image string `yaml:"image"`
			} `yaml:"grants"`
		} `yaml:"migration"`
	}
	require.NoError(t, yaml.Unmarshal(data, &values))
	require.Equal(t, major, values.PostgreSQL.Operator.Version,
		"Go tests must run the PostgreSQL major version that the Helm chart deploys")
	require.True(t, strings.HasPrefix(values.Migration.Grants.Image, "postgres:"+major+"-"),
		"the Helm grants client image %q must match PostgreSQL %s", values.Migration.Grants.Image, major)
}

func TestStartNamesThePrefetchRecipeWhenTheCacheIsEmpty(t *testing.T) {
	_, err := start(t.TempDir(), nil)

	require.ErrorIs(t, err, errNotPrefetched)
	require.ErrorContains(t, err, PrefetchRecipe)
}

func TestStartNamesThePrefetchRecipeWhenOnlyTheDistributionIsMissing(t *testing.T) {
	if os.Geteuid() == 0 && os.Getenv(RunAsEnv) == "" {
		t.Setenv(RunAsEnv, "nobody")
	}
	cache := t.TempDir()
	supervisor, err := supervisorPath(cache)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(supervisor, nil, 0o600))

	_, err = start(cache, nil)

	require.ErrorIs(t, err, errNotPrefetched)
	require.ErrorContains(t, err, PrefetchRecipe)
}

func TestSupervisorPathFollowsTheModuleVersionInGoMod(t *testing.T) {
	version, err := moduleVersion()
	require.NoError(t, err)
	require.Regexp(t, `^v2\.\d+\.\d+`, version)

	path, err := supervisorPath("cache")
	require.NoError(t, err)
	require.Equal(t, "cache", filepath.Dir(path))
	require.Contains(t, filepath.Base(path), version)
}

func TestResolveRunAs(t *testing.T) {
	t.Run("a caller that is not root runs PostgreSQL as itself", func(t *testing.T) {
		identity, err := resolveRunAs(1000, "ignored")
		require.NoError(t, err)
		require.Nil(t, identity)
	})

	t.Run("a root caller without an account fails and names the variable", func(t *testing.T) {
		_, err := resolveRunAs(0, "")
		require.ErrorContains(t, err, RunAsEnv)
	})

	t.Run("a root caller cannot select an unknown account", func(t *testing.T) {
		_, err := resolveRunAs(0, "postgrestest-account-that-does-not-exist")
		require.ErrorContains(t, err, RunAsEnv)
	})

	t.Run("a root caller cannot select root", func(t *testing.T) {
		root, err := user.LookupId("0")
		require.NoError(t, err)
		_, err = resolveRunAs(0, root.Username)
		require.ErrorContains(t, err, "must not have user ID 0")
	})

	t.Run("a root caller cannot select an account with user ID 0", func(t *testing.T) {
		_, err := resolveRunAsWithLookup(0, "zero-uid", func(string) (*user.User, error) {
			return &user.User{Uid: "0", Gid: "1000"}, nil
		})
		require.ErrorContains(t, err, "must not have user ID 0 or group ID 0")
	})

	t.Run("a root caller cannot select an account with group ID 0", func(t *testing.T) {
		_, err := resolveRunAsWithLookup(0, "zero-gid", func(string) (*user.User, error) {
			return &user.User{Uid: "1000", Gid: "0"}, nil
		})
		require.ErrorContains(t, err, "must not have user ID 0 or group ID 0")
	})

	t.Run("a root caller rejects a non-numeric user ID", func(t *testing.T) {
		_, err := resolveRunAsWithLookup(0, "bad-uid", func(string) (*user.User, error) {
			return &user.User{Uid: "not-a-uid", Gid: "1000"}, nil
		})
		require.ErrorContains(t, err, "user ID")
	})

	t.Run("a root caller rejects a non-numeric group ID", func(t *testing.T) {
		_, err := resolveRunAsWithLookup(0, "bad-gid", func(string) (*user.User, error) {
			return &user.User{Uid: "1000", Gid: "not-a-gid"}, nil
		})
		require.ErrorContains(t, err, "group ID")
	})

	t.Run("a root caller runs PostgreSQL as the named account", func(t *testing.T) {
		account, err := user.Current()
		require.NoError(t, err)
		if account.Uid == "0" || account.Gid == "0" {
			account, err = user.Lookup("nobody")
			require.NoError(t, err)
		}
		identity, err := resolveRunAs(0, account.Username)
		require.NoError(t, err)
		require.Equal(t, account.Uid, strconv.FormatUint(uint64(identity.UID), 10))
		require.Equal(t, account.Gid, strconv.FormatUint(uint64(identity.GID), 10))
	})
}

func TestCheckMajorVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake psql uses a POSIX shell script")
	}

	writeFakePSQL := func(t *testing.T, script string) *Server {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "psql")
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700))
		return &Server{port: "5432", toolsDir: dir}
	}

	t.Run("accepts the required major version", func(t *testing.T) {
		server := writeFakePSQL(t, "printf '170011\\n'")
		require.NoError(t, server.checkMajorVersion())
	})

	t.Run("rejects a mismatched major version", func(t *testing.T) {
		server := writeFakePSQL(t, "printf '160004\\n'")
		err := server.checkMajorVersion()
		require.ErrorContains(t, err, "major version 16")
		require.ErrorContains(t, err, "require 17")
	})

	t.Run("rejects unparseable server_version_num output", func(t *testing.T) {
		server := writeFakePSQL(t, "printf 'not-a-number\\n'")
		err := server.checkMajorVersion()
		require.ErrorContains(t, err, "parse server_version_num")
	})

	t.Run("reports psql command failures", func(t *testing.T) {
		server := writeFakePSQL(t, "echo 'connection refused' >&2; exit 2")
		err := server.checkMajorVersion()
		require.ErrorContains(t, err, "read server_version_num")
		require.ErrorContains(t, err, "connection refused")
	})
}
