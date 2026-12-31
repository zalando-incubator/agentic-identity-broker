//go:build integration

package migrations

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

func credentialChangedAtMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "credential_changed_at_65", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 65)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, credential_source_transitioned,
		 oauth2_flavor, issuer_uri, scopes, version, created_at, updated_at)
		VALUES ('66000000-0000-0000-0000-000000000001', 'atlas', 'Atlas', 'atlas-broker', decode('01020304','hex'), 'stored', true,
		 'standard', 'https://atlas.example.test', '[]', 4, '2026-01-02 03:04:05', '2026-02-03 04:05:06');
		INSERT INTO user_sessions
		(id, principal_kind, principal, service_id, encrypted_access_token, access_token_expires_at, upstream_client_id)
		VALUES ('66000000-0000-0000-0000-000000000002', 'human', 'jane@example.test', '66000000-0000-0000-0000-000000000001',
		 decode('05','hex'), '2030-01-01 00:00:00+00', 'atlas-broker');
		INSERT INTO service_accounts
		(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary, credential_expires_at, version)
		VALUES ('66000000-0000-0000-0000-000000000003', '66000000-0000-0000-0000-000000000001', 'triage', 'jwt_bearer', '["read"]',
		 decode('0a0b0c','hex'), '{"format":"signed_jwt","use":"access_token","fingerprint":"SHA256:fhbwk8g0dDlEiuXzadc7Ytx+R1pSlxRBBNgzBxN+3UQ"}',
		 '2030-01-01 00:00:00+00', 3);`))
	return f
}

func credentialChangedAtMigrationData(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_build_object(
		'services', (SELECT jsonb_agg(jsonb_build_array(id, client_id, encode(client_secret_encrypted, 'hex'), credential_source,
			credential_source_transitioned, version, created_at, updated_at) ORDER BY id) FROM thirdparty_oauth2_services),
		'sessions', (SELECT jsonb_agg(jsonb_build_array(id, upstream_client_id, encode(encrypted_access_token, 'hex')) ORDER BY id) FROM user_sessions),
		'accounts', (SELECT jsonb_agg(jsonb_build_array(id, encode(credential_encrypted, 'hex'), credential_summary,
			credential_expires_at, version) ORDER BY id) FROM service_accounts)
	)::text`)
	require.NoError(t, err)
	require.Contains(t, data, "01020304")
	require.Contains(t, data, "0a0b0c")
	return data
}

func credentialChangedAtColumn(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	column, err := f.QuerySQL(t, `SELECT COALESCE(string_agg(data_type || ':' || is_nullable || ':' || COALESCE(column_default, ''), ','), '')
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'thirdparty_oauth2_services' AND column_name = 'credential_changed_at'`)
	require.NoError(t, err)
	return column
}

const nullableTimestampColumn = "timestamp with time zone:YES:"

func TestCredentialChangedAtMigrationUpDownUpPreservesCredentials(t *testing.T) {
	f := credentialChangedAtMigrationFixture(t)
	before := credentialChangedAtMigrationData(t, f)
	require.Empty(t, credentialChangedAtColumn(t, f))

	requireUpgraded := func() {
		require.NoError(t, f.Up(t, 66))
		assert.Equal(t, nullableTimestampColumn, credentialChangedAtColumn(t, f))
		unset, err := f.QuerySQL(t, `SELECT bool_and(credential_changed_at IS NULL) FROM thirdparty_oauth2_services`)
		require.NoError(t, err)
		assert.Equal(t, "true", unset, "a credential from before the upgrade has no change time")
		assert.Equal(t, before, credentialChangedAtMigrationData(t, f))
	}
	requireUpgraded()

	require.NoError(t, f.Down(t, 65))
	assert.Empty(t, credentialChangedAtColumn(t, f))
	assert.Equal(t, before, credentialChangedAtMigrationData(t, f))

	requireUpgraded()
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(66), version)
	assert.False(t, dirty)
}

func TestCredentialChangedAtMigrationWaitsForLiveTrafficWithoutQueueing(t *testing.T) {
	f := credentialChangedAtMigrationFixture(t)
	before := credentialChangedAtMigrationData(t, f)
	boundLockWait(f)

	t.Run("a short refresh does not fail the upgrade", func(t *testing.T) {
		release := holdReadLock(t, f, "thirdparty_oauth2_services")
		upgraded := make(chan error, 1)
		go func() { upgraded <- f.Up(t, 66) }()
		time.Sleep(time.Second)
		expectServiceReads(t, f)
		release()
		require.NoError(t, <-upgraded)
		assert.Equal(t, before, credentialChangedAtMigrationData(t, f))
	})

	t.Run("a table that stays busy refuses the rollback and keeps the column", func(t *testing.T) {
		release := holdReadLock(t, f, "thirdparty_oauth2_services")
		require.ErrorContains(t, f.Down(t, 65), "could not obtain lock on relation")
		assert.Equal(t, nullableTimestampColumn, credentialChangedAtColumn(t, f))
		release()
		require.NoError(t, f.Force(t, 66))
		require.NoError(t, f.Down(t, 65))
	})
}

func expectServiceReads(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	started := time.Now()
	count, err := f.CountRows(t, "thirdparty_oauth2_services")
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
	assert.Less(t, time.Since(started), time.Second, "the migration must not block reads while it waits")
}
