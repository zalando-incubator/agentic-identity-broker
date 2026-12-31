//go:build integration

package migrations

import (
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

const (
	ltrMigrationService = "66000000-0000-4000-8000-000000000001"
	ltrMigrationAccount = "66000000-0000-4000-8000-000000000002"
)

func lastTokenRequestMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "service_account_last_token_request_65", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 65)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery,
		 token_endpoint, authorize_endpoint, scopes, labels, annotations)
		VALUES ('`+ltrMigrationService+`', 'ltr-platform', 'Platform', 'platform-client', decode('01020304','hex'),
		 'https://platform.example.test', false, 'https://platform.example.test/token', 'https://platform.example.test/authorize',
		 '[]', '{}', '{}');
		INSERT INTO service_accounts
		(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary, credential_expires_at, version, created_at, updated_at)
		VALUES ('`+ltrMigrationAccount+`', '`+ltrMigrationService+`', 'platform-account', 'jwt_bearer', '["read"]',
		 decode('0a0b0c','hex'), '{"format":"signed_jwt","use":"access_token"}', '2099-01-01 00:00:00+00', 3,
		 '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00');`))
	return f
}

// lastTokenRequestAccountRows returns every column that existed before migration 066.
func lastTokenRequestAccountRows(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	rows, err := f.QuerySQL(t, `SELECT jsonb_agg(jsonb_build_array(id, service_id, canonical_id, kind, scopes, credential_encrypted,
		credential_summary, credential_expires_at, version, labels, annotations, created_at, updated_at) ORDER BY id)::text FROM service_accounts`)
	require.NoError(t, err)
	return rows
}

func lastTokenRequestSchema(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	schema, err := f.QuerySQL(t, `SELECT
		(SELECT jsonb_agg(jsonb_build_array(a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull, col_description(a.attrelid, a.attnum)) ORDER BY a.attname)
		 FROM pg_attribute a WHERE a.attrelid = 'service_accounts'::regclass AND a.attnum > 0 AND NOT a.attisdropped)::text
		|| (SELECT jsonb_agg(jsonb_build_array(c.conname, pg_get_constraintdef(c.oid)) ORDER BY c.conname)
		 FROM pg_constraint c WHERE c.conrelid = 'service_accounts'::regclass)::text`)
	require.NoError(t, err)
	return schema
}

func TestServiceAccountLastTokenRequestMigrationKeepsAccounts(t *testing.T) {
	f := lastTokenRequestMigrationFixture(t)
	before := lastTokenRequestAccountRows(t, f)
	require.NoError(t, f.Up(t, 66))
	assert.Equal(t, before, lastTokenRequestAccountRows(t, f))
	nulls, err := f.QuerySQL(t, `SELECT bool_and(last_token_success_at IS NULL AND last_token_failure_at IS NULL AND last_token_failure_class IS NULL)
		FROM service_accounts`)
	require.NoError(t, err)
	assert.Equal(t, "true", nulls)
	assertGrantMigrationVersion(t, f, 66)
}

func TestServiceAccountLastTokenRequestMigrationConstraint(t *testing.T) {
	f := lastTokenRequestMigrationFixture(t)
	require.NoError(t, f.Up(t, 66))
	for _, tc := range []struct{ name, set string }{
		{"failure time without a class", `last_token_failure_at = NOW()`},
		{"class without a failure time", `last_token_failure_class = 'provider_rejected'`},
		{"empty class", `last_token_failure_at = NOW(), last_token_failure_class = ''`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertSQLConstraint(t, f.ExecuteSQL(t, `UPDATE service_accounts SET `+tc.set), "23514", "chk_service_accounts_last_token_failure")
		})
	}
	require.NoError(t, f.ExecuteSQL(t, `UPDATE service_accounts
		SET last_token_success_at = NOW(), last_token_failure_at = NOW(), last_token_failure_class = 'provider_rejected'`))
}

func TestServiceAccountLastTokenRequestMigrationDown(t *testing.T) {
	f := lastTokenRequestMigrationFixture(t)
	schemaAt65, before := lastTokenRequestSchema(t, f), lastTokenRequestAccountRows(t, f)
	require.NoError(t, f.Up(t, 66))
	require.NoError(t, f.ExecuteSQL(t, `UPDATE service_accounts
		SET last_token_success_at = NOW(), last_token_failure_at = NOW(), last_token_failure_class = 'provider_unavailable'`))
	require.NoError(t, f.Down(t, 65))
	assert.Equal(t, before, lastTokenRequestAccountRows(t, f))
	assert.Equal(t, schemaAt65, lastTokenRequestSchema(t, f), "down restores the columns, constraints and comments of 065")
	assertGrantMigrationVersion(t, f, 65)
}

func TestServiceAccountLastTokenRequestMigrationRepeats(t *testing.T) {
	f := lastTokenRequestMigrationFixture(t)
	require.NoError(t, f.Up(t, 66))
	once := lastTokenRequestSchema(t, f)
	require.NoError(t, f.Down(t, 65))
	require.NoError(t, f.Up(t, 66))
	assert.Equal(t, once, lastTokenRequestSchema(t, f))
	assertGrantMigrationVersion(t, f, 66)
}

func TestServiceAccountLastTokenRequestMigrationListsItsColumns(t *testing.T) {
	wildcard := regexp.MustCompile(`(?i)(select|returning)\s+\*|\.\*`)
	for _, direction := range []string{"up", "down"} {
		content, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "066_service_account_last_token_request."+direction+".sql"))
		require.NoError(t, err)
		assert.False(t, wildcard.Match(content), direction)
		assert.NotContains(t, string(content), "migrate:no-transaction", direction)
	}
}
