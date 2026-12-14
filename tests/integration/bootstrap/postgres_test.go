package bootstrap

import (
	"os"
	"os/exec"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgrestest"
	"github.com/stretchr/testify/require"
)

func TestRequireSharedPostgresFailsWithThePrefetchRecipeWhenTheCacheIsEmpty(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_EMPTY_CACHE") == "1" {
		RequireSharedPostgres(t)
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestRequireSharedPostgresFailsWithThePrefetchRecipeWhenTheCacheIsEmpty$", "-test.v")
	cmd.Env = append(os.Environ(), "TEST_POSTGRES_EMPTY_CACHE=1", "HOME="+t.TempDir(), "XDG_CACHE_HOME=")
	output, err := cmd.CombinedOutput()

	require.Error(t, err, "a test must fail when PostgreSQL cannot start: %s", output)
	require.Contains(t, string(output), "--- FAIL")
	require.NotContains(t, string(output), "--- SKIP")
	require.Contains(t, string(output), postgrestest.PrefetchRecipe)
}
