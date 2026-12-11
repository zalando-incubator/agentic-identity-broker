//go:build integration

package postgrestest

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStartRunsTheConfiguredPostgreSQL(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	// initdb takes the time zone of the machine when none is configured.
	t.Setenv("TZ", "Europe/Berlin")
	server, err := Start(map[string]string{"max_connections": "42"})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, server.Stop()) })

	query := func(sql string) string {
		output, err := server.Run(context.Background(), "psql", "-X", "-At", "-d", AdminDatabase, "-c", sql)
		require.NoError(t, err)
		return strings.TrimSpace(string(output))
	}

	version, err := strconv.Atoi(query("SHOW server_version_num"))
	require.NoError(t, err)
	require.Equal(t, MajorVersion, version/10000)
	require.Equal(t, "42", query("SHOW max_connections"))
	require.Equal(t, "UTF8|C|C", query(
		"SELECT pg_encoding_to_char(encoding), datcollate, datctype FROM pg_database WHERE datname = current_database()"))
	require.Equal(t, User, query("SELECT current_user"))
	require.Equal(t, "UTC", query("SHOW TimeZone"))

	// migrations/001_create_agents.up.sql needs this extension.
	query(`CREATE EXTENSION "uuid-ossp"`)
	require.Len(t, query("SELECT uuid_generate_v4()"), 36)
}
