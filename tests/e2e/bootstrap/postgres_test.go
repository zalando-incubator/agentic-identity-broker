package bootstrap

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPostgresFixtureCloseKeepsDatabaseForRetryWhenDropFails(t *testing.T) {
	adminDB, err := sql.Open("pgx", "postgres://testuser:testpass@127.0.0.1:1/postgres?sslmode=disable")
	require.NoError(t, err)
	sharedPGMu.Lock()
	previous := sharedPG
	sharedPG = &sharedPGClient{adminDB: adminDB}
	sharedPGMu.Unlock()
	t.Cleanup(func() {
		sharedPGMu.Lock()
		sharedPG = previous
		sharedPGMu.Unlock()
		require.NoError(t, adminDB.Close())
	})
	fixture := &PostgresFixture{dbName: "e2e_clone"}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	require.ErrorIs(t, fixture.Close(cancelled), context.Canceled)
	require.ErrorIs(t, fixture.Close(cancelled), context.Canceled)
}
