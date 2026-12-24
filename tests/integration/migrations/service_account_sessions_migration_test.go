//go:build integration

package migrations

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

const (
	sasMigrationAgent        = "62000000-aaaa-4000-8000-000000000001"
	sasMigrationService      = "62000000-0000-4000-8000-000000000002"
	sasMigrationOtherService = "62000000-0000-4000-8000-000000000003"
	sasMigrationAccount      = "62000000-0000-4000-8000-000000000004"
	sasMigrationOtherAccount = "62000000-0000-4000-8000-000000000005"
	sasMigrationHumanSession = "62000000-0000-4000-8000-000000000201"
	sasMigrationSameText     = "62000000-0000-4000-8000-000000000202"
)

func serviceAccountSessionsMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "service_account_sessions_63", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 63)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO agents (id, display_name, description)
		VALUES ('`+sasMigrationAgent+`', 'Session owner', 'Agent with a service-account session');
		INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery,
		 token_endpoint, authorize_endpoint, scopes, labels, annotations)
		VALUES ('`+sasMigrationService+`', 'sas-platform', 'Platform', 'platform-client', decode('01020304','hex'),
		 'https://platform.example.test', false, 'https://platform.example.test/token', 'https://platform.example.test/authorize',
		 '[{"scope_value":"read","description":"Read"}]', '{}', '{}'),
		 ('`+sasMigrationOtherService+`', 'sas-other', 'Other', 'other-client', decode('0506','hex'),
		 'https://other.example.test', false, 'https://other.example.test/token', 'https://other.example.test/authorize', '[]', '{}', '{}');
		INSERT INTO service_accounts
		(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary, version)
		VALUES ('`+sasMigrationAccount+`', '`+sasMigrationService+`', 'platform-account', 'jwt_bearer', '["read"]',
		 decode('0a0b0c','hex'), '{"format":"signed_jwt","use":"access_token"}', 3),
		 ('`+sasMigrationOtherAccount+`', '`+sasMigrationOtherService+`', 'other-account', 'jwt_bearer', '["read"]',
		 decode('0d0e','hex'), '{"format":"signed_jwt","use":"access_token"}', 1);
		INSERT INTO user_sessions
		(id, principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type, scope,
		 encryption_context, access_token_expires_at, initiated_at, created_at, updated_at)
		VALUES ('`+sasMigrationHumanSession+`', 'human', 'alice@example.test', '`+sasMigrationService+`',
		 decode('11223344','hex'), decode('5566','hex'), 'Bearer', ARRAY['read'], '{"service_id":"`+sasMigrationService+`"}',
		 '2099-01-01 00:00:00+00', '2020-01-02 03:04:05+00', '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00'),
		 ('`+sasMigrationSameText+`', 'human', '`+sasMigrationAgent+`', '`+sasMigrationService+`',
		 decode('7788','hex'), NULL, 'Bearer', ARRAY['read'], '{"service_id":"`+sasMigrationService+`"}',
		 '2099-01-01 00:00:00+00', '2020-01-02 03:04:05+00', '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00');`))
	return f
}

func serviceAccountSessionsHumanRows(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_agg(jsonb_build_array(id, principal_kind, principal, service_id, encrypted_access_token,
		encrypted_refresh_token, token_type, scope, encryption_context, access_token_expires_at, initiated_at, created_at, updated_at) ORDER BY id)::text
		FROM user_sessions WHERE principal_kind = 'human'`)
	require.NoError(t, err)
	return data
}

func serviceAccountSessionInsertSQL(account, service string, version, requestedScopes, refreshToken string) string {
	return `INSERT INTO user_sessions (principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token,
		encryption_context, service_account_id, service_account_version, requested_scopes)
		VALUES ('agent', '` + sasMigrationAgent + `', '` + service + `', decode('9988','hex'), ` + refreshToken + `,
		'{"service_id":"` + service + `"}', ` + account + `, ` + version + `, ` + requestedScopes + `)`
}

func validServiceAccountSessionInsertSQL() string {
	return serviceAccountSessionInsertSQL("'"+sasMigrationAccount+"'", sasMigrationService, "3", "ARRAY['read']", "NULL")
}

func assertSQLConstraint(t *testing.T, err error, code, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, code, pgErr.Code)
	assert.Equal(t, constraint, pgErr.ConstraintName)
}

func TestServiceAccountSessionsMigrationKeepsHumanRows(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-user-rows")
	f := serviceAccountSessionsMigrationFixture(t)
	before := serviceAccountSessionsHumanRows(t, f)
	require.NoError(t, f.Up(t, 64))
	assert.Equal(t, before, serviceAccountSessionsHumanRows(t, f))
	nulls, err := f.QuerySQL(t, `SELECT bool_and(service_account_id IS NULL AND service_account_version IS NULL AND requested_scopes IS NULL)
		FROM user_sessions WHERE principal_kind = 'human'`)
	require.NoError(t, err)
	assert.Equal(t, "true", evidence.Fact(t, "user_sessions_without_account", nulls))
	constraints, err := f.QuerySQL(t, `SELECT string_agg(conname, ',' ORDER BY conname) FROM pg_constraint
		WHERE conrelid = 'user_sessions'::regclass AND conname IN ('chk_user_sessions_service_account_source',
		'chk_user_sessions_service_account_no_refresh_token', 'fk_user_sessions_service_account')`)
	require.NoError(t, err)
	assert.Equal(t, "chk_user_sessions_service_account_no_refresh_token,chk_user_sessions_service_account_source,fk_user_sessions_service_account", constraints)
	indexed, err := f.IndexExists(t, "idx_user_sessions_service_account")
	require.NoError(t, err)
	assert.True(t, indexed)
	assertGrantMigrationVersion(t, f, 64)
}

func TestServiceAccountSessionsMigrationRemovesSourcelessAgentSessions(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-earlier-agent-sessions")
	f := serviceAccountSessionsMigrationFixture(t)
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO user_sessions (principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token, encryption_context)
		VALUES ('agent', '`+sasMigrationAgent+`', '`+sasMigrationService+`', decode('99','hex'), decode('88','hex'), '{"service_id":"`+sasMigrationService+`"}')`))
	before := serviceAccountSessionsHumanRows(t, f)
	require.NoError(t, f.Up(t, 64))
	count, err := f.CountRows(t, "user_sessions", "principal_kind = 'agent'")
	require.NoError(t, err)
	assert.Zero(t, evidence.Fact(t, "agent_sessions_after_up", count))
	assert.Equal(t, before, serviceAccountSessionsHumanRows(t, f))
	assertGrantMigrationVersion(t, f, 64)
}

func TestServiceAccountSessionsMigrationConstraintMatrix(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-rules")
	f := serviceAccountSessionsMigrationFixture(t)
	require.NoError(t, f.Up(t, 64))
	const source = "chk_user_sessions_service_account_source"
	for _, tc := range []struct {
		name, insert, code, constraint string
	}{
		{"agent without account", serviceAccountSessionInsertSQL("NULL", sasMigrationService, "3", "ARRAY['read']", "NULL"), "23514", source},
		{"agent without version", serviceAccountSessionInsertSQL("'"+sasMigrationAccount+"'", sasMigrationService, "NULL", "ARRAY['read']", "NULL"), "23514", source},
		{"agent with version zero", serviceAccountSessionInsertSQL("'"+sasMigrationAccount+"'", sasMigrationService, "0", "ARRAY['read']", "NULL"), "23514", source},
		{"agent without requested scopes", serviceAccountSessionInsertSQL("'"+sasMigrationAccount+"'", sasMigrationService, "3", "NULL", "NULL"), "23514", source},
		{"agent with refresh token", serviceAccountSessionInsertSQL("'"+sasMigrationAccount+"'", sasMigrationService, "3", "ARRAY['read']", "decode('01','hex')"), "23514", "chk_user_sessions_service_account_no_refresh_token"},
		{"account of another service", serviceAccountSessionInsertSQL("'"+sasMigrationOtherAccount+"'", sasMigrationService, "1", "ARRAY['read']", "NULL"), "23503", "fk_user_sessions_service_account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertSQLConstraint(t, f.ExecuteSQL(t, tc.insert), tc.code, tc.constraint)
		})
	}
	humanInsert := `INSERT INTO user_sessions (principal_kind, principal, service_id, encrypted_access_token, encryption_context, %s)
		VALUES ('human', 'bob@example.test', '` + sasMigrationService + `', decode('01','hex'), '{"service_id":"` + sasMigrationService + `"}', %s)`
	for _, tc := range []struct{ column, value string }{
		{"service_account_id", "'" + sasMigrationAccount + "'"},
		{"service_account_version", "1"},
		{"requested_scopes", "ARRAY[]::text[]"},
	} {
		t.Run("human with "+tc.column, func(t *testing.T) {
			statement := strings.Replace(strings.Replace(humanInsert, "%s", tc.column, 1), "%s", tc.value, 1)
			assertSQLConstraint(t, f.ExecuteSQL(t, statement), "23514", source)
		})
	}
	require.NoError(t, f.ExecuteSQL(t, serviceAccountSessionInsertSQL("'"+sasMigrationAccount+"'", sasMigrationService, "3", "ARRAY[]::text[]", "NULL")))
	scopes, err := f.QuerySQL(t, `SELECT requested_scopes::text FROM user_sessions WHERE principal_kind = 'agent'`)
	require.NoError(t, err)
	assert.Equal(t, "{}", evidence.Fact(t, "empty_requested_scopes", scopes), "an empty requested scope set is stored, not NULL")
}

func TestServiceAccountSessionsCascadeWithTheirAccount(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-account-deleted")
	f := serviceAccountSessionsMigrationFixture(t)
	require.NoError(t, f.Up(t, 64))
	before := serviceAccountSessionsHumanRows(t, f)
	require.NoError(t, f.ExecuteSQL(t, validServiceAccountSessionInsertSQL()))
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM service_accounts WHERE id = '`+sasMigrationAccount+`'`))
	count, err := f.CountRows(t, "user_sessions", "principal_kind = 'agent'")
	require.NoError(t, err)
	assert.Zero(t, evidence.Fact(t, "agent_sessions_after_account_delete", count))
	assert.Equal(t, before, serviceAccountSessionsHumanRows(t, f))
}

func TestServiceAccountSessionsCascadeWithTheirAgent(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-agent-deleted")
	f := serviceAccountSessionsMigrationFixture(t)
	require.NoError(t, f.Up(t, 64))
	before := serviceAccountSessionsHumanRows(t, f)
	require.NoError(t, f.ExecuteSQL(t, validServiceAccountSessionInsertSQL()))
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM agents WHERE id = '`+sasMigrationAgent+`'`))
	count, err := f.CountRows(t, "user_sessions", "principal_kind = 'agent'")
	require.NoError(t, err)
	assert.Zero(t, evidence.Fact(t, "agent_sessions_after_agent_delete", count))
	assert.Equal(t, before, serviceAccountSessionsHumanRows(t, f), "the same-text human session survives")
}

func TestServiceAccountSessionsMigrationDown(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-rollback")
	f := serviceAccountSessionsMigrationFixture(t)
	schemaAt63 := agentGrantsOwnershipSchema(t, f)
	before := serviceAccountSessionsHumanRows(t, f)
	require.NoError(t, f.Up(t, 64))
	require.NoError(t, f.ExecuteSQL(t, validServiceAccountSessionInsertSQL()))
	require.NoError(t, f.Down(t, 63))
	count, err := f.CountRows(t, "user_sessions", "principal_kind = 'agent'")
	require.NoError(t, err)
	assert.Zero(t, evidence.Fact(t, "agent_sessions_after_down", count), "down removes service-account sessions instead of changing their kind")
	assert.Equal(t, before, serviceAccountSessionsHumanRows(t, f))
	assert.Equal(t, schemaAt63, agentGrantsOwnershipSchema(t, f))
	for _, column := range []string{"service_account_id", "service_account_version", "requested_scopes"} {
		exists, err := f.ColumnExists(t, "user_sessions", column)
		require.NoError(t, err)
		assert.False(t, exists, column)
	}
	assertGrantMigrationVersion(t, f, 63)
}

func TestServiceAccountSessionsMigrationRepeats(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.service-account-sessions-reapply")
	f := serviceAccountSessionsMigrationFixture(t)
	require.NoError(t, f.Up(t, 64))
	require.NoError(t, f.Down(t, 63))
	require.NoError(t, f.Up(t, 64))
	require.NoError(t, f.ExecuteSQL(t, validServiceAccountSessionInsertSQL()))
	assertGrantMigrationVersion(t, f, 64)
}
