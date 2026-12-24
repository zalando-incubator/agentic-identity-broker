//go:build integration

package migrations

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4/source"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	e2ebootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

const (
	grantMigrationAgent        = "59000000-aaaa-4000-8000-000000000001"
	grantMigrationService      = "59000000-0000-4000-8000-000000000002"
	grantMigrationOtherService = "59000000-0000-4000-8000-000000000003"
	grantMigrationAccount      = "59000000-0000-4000-8000-000000000004"
	grantMigrationSet          = "59000000-0000-4000-8000-000000000005"
	grantMigrationCapability   = "59000000-0000-4000-8000-000000000006"
	grantMigrationHumanGrant   = "59000000-0000-4000-8000-000000000101"
)

func agentGrantsMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "agent_grants_58", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 58)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO agents (id, display_name, description)
		VALUES ('`+grantMigrationAgent+`', 'Migration owner', 'Historical agent');
		INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery,
		 token_endpoint, authorize_endpoint, scopes, labels, annotations)
		VALUES ('`+grantMigrationService+`', 'migration-calendar', 'Calendar', 'calendar-client', decode('01020304','hex'),
		 'https://calendar.example.test', false, 'https://calendar.example.test/token', 'https://calendar.example.test/authorize',
		 '[{"scope_value":"read","description":"Read"}]', '{"tier":"gold"}', '{"note":"keep"}'),
		 ('`+grantMigrationOtherService+`', 'migration-other', 'Other', 'other-client', decode('0506','hex'),
		 'https://other.example.test', false, 'https://other.example.test/token', 'https://other.example.test/authorize', '[]', '{}', '{}');
		INSERT INTO service_accounts
		(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary, version)
		VALUES ('`+grantMigrationAccount+`', '`+grantMigrationService+`', 'calendar-account', 'jwt_bearer', '["read"]',
		 decode('0a0b0c','hex'), '{"format":"signed_jwt","use":"access_token"}', 7);
		INSERT INTO capability_groups (id, canonical_id, name, description, labels, annotations)
		VALUES ('59000000-0000-4000-8000-000000000007', 'migration-calendar', 'Calendar', 'Historical group', '{"tier":"gold"}', '{"note":"group"}');
		INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, labels, annotations)
		VALUES ('`+grantMigrationCapability+`', '59000000-0000-4000-8000-000000000007', 0, 'migration-read', 'Read', 'Historical capability', true,
		 '{"tier":"gold"}', '{"note":"capability"}');
		INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
		VALUES ('`+grantMigrationCapability+`', '`+grantMigrationService+`', 0, '["read"]');
		INSERT INTO permission_sets (id, name, description) VALUES ('`+grantMigrationSet+`', 'Calendar access', 'Historical set');
		INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type)
		VALUES ('`+grantMigrationSet+`', '`+grantMigrationCapability+`', 0, 'mandatory');
		INSERT INTO user_grants (id, principal, agent_id, granted_permission_sets, valid_until, created_at, updated_at)
		VALUES ('`+grantMigrationHumanGrant+`', '`+grantMigrationAgent+`', '`+grantMigrationAgent+`',
		 '[{"permission_set_id":"`+grantMigrationSet+`","granted_capability_ids":["`+grantMigrationCapability+`"]}]',
		 '2099-01-02 03:04:05', '2020-01-02 03:04:05', '2021-02-03 04:05:06'),
		 ('59000000-0000-4000-8000-000000000102', 'alice@example.test', '`+grantMigrationAgent+`', '[]', NULL,
		 '2020-01-02 03:04:05', '2021-02-03 04:05:06');
		INSERT INTO user_sessions
		(id, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type, scope, encryption_context,
		 access_token_expires_at, refresh_token_expires_at, initiated_at, created_at, updated_at, callback_id, upstream_client_id)
		VALUES ('59000000-0000-4000-8000-000000000201', '`+grantMigrationAgent+`', '`+grantMigrationService+`',
		 decode('11223344','hex'), decode('55667788','hex'), 'Bearer', ARRAY['read'], '{"service_id":"`+grantMigrationService+`"}',
		 '2099-01-01 00:00:00+00', NULL, '2020-01-02 03:04:05+00', '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00',
		 'historical-callback', 'calendar-client'),
		 ('59000000-0000-4000-8000-000000000202', 'alice@example.test', '`+grantMigrationService+`',
		 decode('aabbccdd','hex'), decode('eeff','hex'), 'Bearer', ARRAY['read'], '{"service_id":"`+grantMigrationService+`"}',
		 '2099-01-01 00:00:00+00', '2026-01-01 00:00:00+00', '2020-01-02 03:04:05+00', '2020-01-02 03:04:05+00',
		 '2021-02-03 04:05:06+00', 'historical-rejected-callback', NULL);`))
	return f
}

func agentGrantsHistoricalData(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_build_object(
		'grants', (SELECT jsonb_agg(jsonb_build_array(id, principal, agent_id, granted_permission_sets, valid_until, created_at, updated_at) ORDER BY id)
		 FROM user_grants WHERE id IN ('`+grantMigrationHumanGrant+`', '59000000-0000-4000-8000-000000000102')),
		'sessions', (SELECT jsonb_agg(jsonb_build_array(id, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type, scope,
		 encryption_context, access_token_expires_at, refresh_token_expires_at, initiated_at, created_at, updated_at, callback_id, upstream_client_id) ORDER BY id)
		 FROM user_sessions WHERE id IN ('59000000-0000-4000-8000-000000000201', '59000000-0000-4000-8000-000000000202')),
		'services', (SELECT jsonb_agg(jsonb_build_array(id, canonical_id, display_name, client_id, client_secret_encrypted, issuer_uri,
		 token_endpoint, authorize_endpoint, scopes, version, created_at, updated_at, labels, annotations) ORDER BY id) FROM thirdparty_oauth2_services),
		'accounts', (SELECT jsonb_agg(jsonb_build_array(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary,
		 credential_expires_at, version, created_at, updated_at, labels, annotations) ORDER BY id) FROM service_accounts),
		'groups', (SELECT jsonb_agg(jsonb_build_array(id, canonical_id, name, description, labels, annotations, created_at, updated_at) ORDER BY id) FROM capability_groups),
		'capabilities', (SELECT jsonb_agg(jsonb_build_array(id, group_id, position, canonical_id, name, description, read_only, labels, annotations, created_at, updated_at) ORDER BY id) FROM capabilities)
	)::text`)
	require.NoError(t, err)
	return data
}

func agentGrantsOwnershipSchema(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_build_object(
		'columns', (SELECT jsonb_agg(jsonb_build_array(table_name, column_name, data_type, is_nullable, column_default, is_generated, generation_expression) ORDER BY table_name, ordinal_position)
		 FROM information_schema.columns WHERE table_schema = 'public' AND table_name IN ('user_grants', 'user_sessions')),
		'constraints', (SELECT jsonb_agg(jsonb_build_array(conrelid::regclass::text, conname, pg_get_constraintdef(oid)) ORDER BY conrelid::regclass::text, conname)
		 FROM pg_constraint WHERE conrelid IN ('user_grants'::regclass, 'user_sessions'::regclass)),
		'indexes', (SELECT jsonb_agg(jsonb_build_array(tablename, indexname, indexdef) ORDER BY tablename, indexname)
		 FROM pg_indexes WHERE schemaname = 'public' AND tablename IN ('user_grants', 'user_sessions'))
	)::text`)
	require.NoError(t, err)
	return data
}

func migrationSQLState(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, code, pgErr.Code)
}

func agentGrantInsertSQL() string {
	return `INSERT INTO user_grants (id, principal_kind, principal, agent_id, granted_permission_sets)
		VALUES ('` + uuid.NewString() + `', 'agent', '` + grantMigrationAgent + `', '` + grantMigrationAgent + `', '[]')`
}

func agentSessionInsertSQL(principal string) string {
	return `INSERT INTO user_sessions (principal_kind, principal, service_id, encrypted_access_token, encryption_context)
		VALUES ('agent', '` + principal + `', '` + grantMigrationService + `', decode('9988','hex'), '{"service_id":"` + grantMigrationService + `"}')`
}

// Migration 064 requires every agent-kind session to name its service account.
func serviceAccountSessionSQL() string {
	return `INSERT INTO user_sessions (principal_kind, principal, service_id, encrypted_access_token, encryption_context,
		service_account_id, service_account_version, requested_scopes)
		VALUES ('agent', '` + grantMigrationAgent + `', '` + grantMigrationService + `', decode('9988','hex'),
		'{"service_id":"` + grantMigrationService + `"}', '` + grantMigrationAccount + `', 7, ARRAY['read'])`
}

func assertGrantMigrationVersion(t *testing.T, f *MigrationTestFramework, want uint) {
	t.Helper()
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, want, version)
	assert.False(t, dirty)
}

func TestPrincipalKindMigrationClassifiesExistingRowsAsHuman(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.principal-kind-existing-rows")
	f := agentGrantsMigrationFixture(t)
	before := agentGrantsHistoricalData(t, f)
	require.NoError(t, f.Up(t, 59))
	assert.Equal(t, before, agentGrantsHistoricalData(t, f))
	for _, table := range []string{"user_grants", "user_sessions"} {
		value, err := f.QuerySQL(t, `SELECT bool_and(principal_kind = 'human') FROM `+table)
		require.NoError(t, err)
		assert.Equal(t, "true", evidence.Fact(t, "all_rows_human", value), table)
		shape, err := f.QuerySQL(t, `SELECT is_nullable = 'NO' AND column_default IS NULL AND character_maximum_length = 16
			FROM information_schema.columns WHERE table_schema = 'public' AND table_name = '`+table+`' AND column_name = 'principal_kind'`)
		require.NoError(t, err)
		assert.Equal(t, "true", shape, table+" requires explicit owner kind")
	}
	owners, err := f.QuerySQL(t, `SELECT bool_and(principal_agent_id IS NULL) FROM user_sessions`)
	require.NoError(t, err)
	assert.Equal(t, "true", owners)
	assertGrantMigrationVersion(t, f, 59)
}

func TestPrincipalKindAllowsSameTextHumanAndAgentRows(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.principal-kind-same-text")
	f := agentGrantsMigrationFixture(t)
	require.NoError(t, f.Up(t, 59))
	require.NoError(t, f.ExecuteSQL(t, agentGrantInsertSQL()))
	require.NoError(t, f.ExecuteSQL(t, agentSessionInsertSQL(grantMigrationAgent)))
	for _, table := range []string{"user_grants", "user_sessions"} {
		kinds, err := f.QuerySQL(t, `SELECT string_agg(principal_kind, ',' ORDER BY principal_kind) FROM `+table+` WHERE principal = '`+grantMigrationAgent+`'`)
		require.NoError(t, err)
		assert.Equal(t, "agent,human", evidence.Fact(t, "kinds_of_same_text", kinds))
	}
	migrationSQLState(t, f.ExecuteSQL(t, agentGrantInsertSQL()), "23505")
	migrationSQLState(t, f.ExecuteSQL(t, agentSessionInsertSQL(grantMigrationAgent)), "23505")
	migrationSQLState(t, f.ExecuteSQL(t, strings.Replace(agentGrantInsertSQL(), "'agent'", "'human'", 1)), "23505")
	migrationSQLState(t, f.ExecuteSQL(t, strings.Replace(agentSessionInsertSQL(grantMigrationAgent), "'agent'", "'human'", 1)), "23505")
}

func TestAgentSessionOwnerIntegrity(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.principal-kind-agent-deleted")
	f := agentGrantsMigrationFixture(t)
	require.NoError(t, f.Up(t, 59))
	for _, tc := range []struct{ name, principal, code string }{
		{"malformed", "not-a-uuid", "22P02"},
		{"uppercase", strings.ToUpper(grantMigrationAgent), "23514"},
		{"unhyphenated", strings.ReplaceAll(grantMigrationAgent, "-", ""), "23514"},
		{"braced", "{" + grantMigrationAgent + "}", "23514"},
		{"missing owner", "59000000-0000-4000-8000-000000000099", "23503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			migrationSQLState(t, f.ExecuteSQL(t, agentSessionInsertSQL(tc.principal)), tc.code)
		})
	}
	migrationSQLState(t, f.ExecuteSQL(t, `INSERT INTO user_sessions (principal_kind, principal, service_id, encrypted_access_token, principal_agent_id)
		VALUES ('agent', '`+grantMigrationAgent+`', '`+grantMigrationService+`', decode('01','hex'), '`+grantMigrationAgent+`')`), "428C9")
	require.NoError(t, f.ExecuteSQL(t, strings.Replace(agentSessionInsertSQL("59000000-0000-4000-8000-000000000099"), "'agent'", "'human'", 1)))
	require.NoError(t, f.ExecuteSQL(t, agentSessionInsertSQL(grantMigrationAgent)))
	owner, err := f.QuerySQL(t, `SELECT principal_agent_id::text FROM user_sessions WHERE principal_kind = 'agent'`)
	require.NoError(t, err)
	assert.Equal(t, grantMigrationAgent, owner)
	generated, err := f.QuerySQL(t, `SELECT is_generated FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'user_sessions' AND column_name = 'principal_agent_id'`)
	require.NoError(t, err)
	assert.Equal(t, "ALWAYS", generated)
	indexed, err := f.IndexExists(t, "idx_user_sessions_agent_owner")
	require.NoError(t, err)
	assert.True(t, indexed)
	migrationSQLState(t, f.ExecuteSQL(t, `UPDATE user_sessions SET principal_agent_id = NULL WHERE principal_kind = 'agent'`), "428C9")
	migrationSQLState(t, f.ExecuteSQL(t, `UPDATE user_sessions SET principal = '59000000-0000-4000-8000-000000000099' WHERE principal_kind = 'agent'`), "23503")
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM agents WHERE id = '`+grantMigrationAgent+`'`))
	count, err := f.CountRows(t, "user_sessions", "principal_kind = 'agent'")
	require.NoError(t, err)
	assert.Zero(t, evidence.Fact(t, "agent_sessions_after_delete", count))
	count, err = f.CountRows(t, "user_sessions", "principal_kind = 'human' AND principal = '"+grantMigrationAgent+"'")
	require.NoError(t, err)
	assert.Equal(t, int64(1), evidence.Fact(t, "user_sessions_after_delete", count), "same-text human sessions do not belong to the deleted Agent")
}

func TestPrincipalKindRejectsAgentGrantForAnotherAgent(t *testing.T) {
	f := agentGrantsMigrationFixture(t)
	require.NoError(t, f.Up(t, 59))
	statement := strings.Replace(agentGrantInsertSQL(), "'"+grantMigrationAgent+"'", "'someone-else'", 1)
	err := f.ExecuteSQL(t, statement)
	migrationSQLState(t, err, "23514")
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, "chk_user_grants_agent_self_grant", pgErr.ConstraintName)
	for _, tc := range []struct{ table, insert string }{
		{"user_grants", agentGrantInsertSQL()},
		{"user_sessions", agentSessionInsertSQL(grantMigrationAgent)},
	} {
		t.Run(tc.table, func(t *testing.T) {
			migrationSQLState(t, f.ExecuteSQL(t, strings.ReplaceAll(tc.insert, "'agent'", "'unknown'")), "23514")
			migrationSQLState(t, f.ExecuteSQL(t, strings.ReplaceAll(tc.insert, "'agent'", "NULL")), "23502")
			withoutKind := strings.Replace(tc.insert, "principal_kind, ", "", 1)
			withoutKind = strings.Replace(withoutKind, "'agent', ", "", 1)
			migrationSQLState(t, f.ExecuteSQL(t, withoutKind), "23502")
		})
	}
}

// Read through the production migration source, not a copied migration or a private filename list.
func principalKindDownSQL(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	s, err := source.Open("file://" + f.migrationsDir)
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Close()) }()
	r, _, err := s.ReadDown(59)
	require.NoError(t, err)
	defer func() { require.NoError(t, r.Close()) }()
	body, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(body)
}

// Guard failures are tested inside a transaction without changing the runner's dirty marker.
// Successful version transitions below still use the framework's production migration runner.
func principalKindGuardAttempt(ctx context.Context, conn *sql.Conn, body string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, body); err != nil {
		return err
	}
	return tx.Commit()
}

func grantMigrationConnection(t *testing.T, f *MigrationTestFramework) (*sql.Conn, int) {
	t.Helper()
	conn, err := f.db.Conn(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	var pid int
	require.NoError(t, conn.QueryRowContext(context.Background(), `SELECT pg_backend_pid()`).Scan(&pid))
	return conn, pid
}

func TestPrincipalKindDownRefusesAgentRows(t *testing.T) {
	for _, table := range []string{"user_grants", "user_sessions"} {
		t.Run(table, func(t *testing.T) {
			evidence.ForTest(t, "storage-and-encryption.migrations.principal-kind-down-refused")
			f := agentGrantsMigrationFixture(t)
			before := agentGrantsHistoricalData(t, f)
			oldSchema := agentGrantsOwnershipSchema(t, f)
			require.NoError(t, f.Up(t, 59))
			newSchema := agentGrantsOwnershipSchema(t, f)
			insert := agentGrantInsertSQL()
			if table == "user_sessions" {
				insert = agentSessionInsertSQL(grantMigrationAgent)
			}
			require.NoError(t, f.ExecuteSQL(t, insert))
			conn, _ := grantMigrationConnection(t, f)
			err := principalKindGuardAttempt(context.Background(), conn, principalKindDownSQL(t, f))
			require.Error(t, err)
			require.Contains(t, evidence.Fact(t, "error_message", err.Error()), "migration 059 down aborted")
			if table == "user_grants" {
				assert.ErrorContains(t, err, "1 agent grant(s) and 0 agent session(s)")
			} else {
				assert.ErrorContains(t, err, "0 agent grant(s) and 1 agent session(s)")
			}
			assertGrantMigrationVersion(t, f, 59)
			assert.Equal(t, newSchema, agentGrantsOwnershipSchema(t, f))
			assert.Equal(t, before, agentGrantsHistoricalData(t, f))
			require.NoError(t, f.ExecuteSQL(t, `DELETE FROM `+table+` WHERE principal_kind = 'agent'`))
			for range 2 {
				require.NoError(t, f.Down(t, 58))
				assert.Equal(t, oldSchema, agentGrantsOwnershipSchema(t, f), "restore old columns, constraints and index definitions")
				assert.Equal(t, before, agentGrantsHistoricalData(t, f))
				require.NoError(t, f.Up(t, 59))
				assert.Equal(t, newSchema, agentGrantsOwnershipSchema(t, f))
				assert.Equal(t, before, agentGrantsHistoricalData(t, f))
			}
		})
	}
}

func TestUserGrantVersionMigration(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.grant-version")
	f := agentGrantsMigrationFixture(t)
	require.NoError(t, f.Up(t, 59))
	before := agentGrantsHistoricalData(t, f)
	for range 2 {
		require.NoError(t, f.Up(t, 60))
		versions, err := f.QuerySQL(t, `SELECT bool_and(version = 1) FROM user_grants`)
		require.NoError(t, err)
		assert.Equal(t, "true", evidence.Fact(t, "existing_grants_at_version_1", versions))
		for _, tc := range []struct{ value, code string }{{"0", "23514"}, {"-1", "23514"}, {"NULL", "23502"}} {
			migrationSQLState(t, f.ExecuteSQL(t, `UPDATE user_grants SET version = `+tc.value), tc.code)
		}
		require.NoError(t, f.ExecuteSQL(t, `UPDATE user_grants SET version = 9223372036854775807 WHERE id = '`+grantMigrationHumanGrant+`'`))
		migrationSQLState(t, f.ExecuteSQL(t, `UPDATE user_grants SET version = version + 1 WHERE id = '`+grantMigrationHumanGrant+`'`), "22003")
		require.NoError(t, f.Down(t, 59))
		exists, err := f.ColumnExists(t, "user_grants", "version")
		require.NoError(t, err)
		assert.False(t, exists)
		assert.Equal(t, before, agentGrantsHistoricalData(t, f))
	}
	require.NoError(t, f.Up(t, 60))
	require.NoError(t, f.ExecuteSQL(t, agentGrantInsertSQL()))
	value, err := f.QuerySQL(t, `SELECT version FROM user_grants WHERE principal_kind = 'agent'`)
	require.NoError(t, err)
	assert.Equal(t, "1", evidence.Fact(t, "new_grant_version", value), "new grants start at version 1")
	assertGrantMigrationVersion(t, f, 60)
}

func TestAgentServiceAccountLinksMigration(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.account-links-rollback")
	f := agentGrantsMigrationFixture(t)
	before := agentGrantsHistoricalData(t, f)
	require.NoError(t, f.Up(t, 61))
	link := `INSERT INTO agent_service_account_links (agent_id, service_id, service_account_id)
		VALUES ('` + grantMigrationAgent + `', '` + grantMigrationService + `', '` + grantMigrationAccount + `')`
	migrationSQLState(t, f.ExecuteSQL(t, strings.Replace(link, grantMigrationService, grantMigrationOtherService, 1)), "23503")
	require.NoError(t, f.ExecuteSQL(t, link))
	migrationSQLState(t, f.ExecuteSQL(t, link), "23505")
	migrationSQLState(t, f.ExecuteSQL(t, strings.Replace(link, grantMigrationAgent, "59000000-0000-4000-8000-000000000099", 1)), "23503")
	migrationSQLState(t, f.ExecuteSQL(t, `UPDATE service_accounts SET service_id = '`+grantMigrationOtherService+`' WHERE id = '`+grantMigrationAccount+`'`), "23503")
	migrationSQLState(t, f.ExecuteSQL(t, `UPDATE agent_service_account_links SET service_id = '`+grantMigrationOtherService+`'`), "23503")
	migrationSQLState(t, f.ExecuteSQL(t, `DELETE FROM service_accounts WHERE id = '`+grantMigrationAccount+`'`), "23503")
	require.NoError(t, f.ExecuteSQL(t, agentGrantInsertSQL()))
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM user_grants WHERE principal_kind = 'agent'`))
	count, err := f.CountRows(t, "agent_service_account_links", "agent_id = '"+grantMigrationAgent+"'")
	require.NoError(t, err)
	assert.Equal(t, int64(1), count, "links belong to the Agent, not its grant")
	require.NoError(t, f.Down(t, 60))
	exists, err := f.TableExists(t, "agent_service_account_links")
	require.NoError(t, err)
	assert.False(t, evidence.Fact(t, "links_table_after_down", exists))
	constraint, err := f.QuerySQL(t, `SELECT COUNT(*) FROM pg_constraint WHERE conrelid = 'service_accounts'::regclass AND conname = 'uq_service_accounts_id_service'`)
	require.NoError(t, err)
	assert.Equal(t, "0", constraint)
	assert.Equal(t, before, agentGrantsHistoricalData(t, f))
	require.NoError(t, f.Up(t, 61))
	count, err = f.CountRows(t, "agent_service_account_links")
	require.NoError(t, err)
	assert.Zero(t, evidence.Fact(t, "links_after_second_up", count), "re-up does not recover the discarded account choices")
	require.NoError(t, f.ExecuteSQL(t, link))
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM agents WHERE id = '`+grantMigrationAgent+`'`))
	count, err = f.CountRows(t, "agent_service_account_links")
	require.NoError(t, err)
	assert.Zero(t, count)
	count, err = f.CountRows(t, "user_grants", "agent_id = '"+grantMigrationAgent+"'")
	require.NoError(t, err)
	assert.Zero(t, count, "target Agent deletion also cascades its grants")
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM service_accounts WHERE id = '`+grantMigrationAccount+`'`))
	assertGrantMigrationVersion(t, f, 61)
}

func TestPrincipalKindDownSerializesAgentGrantInsert(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.principal-kind-down-locks")
	principalKindRollbackRace(t, "user_grants", agentGrantInsertSQL)
}

func TestPrincipalKindDownSerializesAgentSessionInsert(t *testing.T) {
	principalKindRollbackRace(t, "user_sessions", func() string { return agentSessionInsertSQL(grantMigrationAgent) })
}

func principalKindRollbackRace(t *testing.T, table string, insert func() string) {
	t.Helper()
	t.Run("writer commits before guard", func(t *testing.T) {
		f := agentGrantsMigrationFixture(t)
		require.NoError(t, f.Up(t, 59))
		before := agentGrantsHistoricalData(t, f)
		schema := agentGrantsOwnershipSchema(t, f)
		writer, _ := grantMigrationConnection(t, f)
		tx, err := writer.BeginTx(context.Background(), nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(context.Background(), insert())
		require.NoError(t, err)
		down, pid := grantMigrationConnection(t, f)
		body := principalKindDownSQL(t, f)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- principalKindGuardAttempt(ctx, down, body) }()
		waitForMigrationLock(t, f, pid, table, "AccessExclusiveLock", false)
		require.NoError(t, tx.Commit())
		require.ErrorContains(t, <-result, "migration 059 down aborted")
		assert.Equal(t, schema, agentGrantsOwnershipSchema(t, f))
		assert.Equal(t, before, agentGrantsHistoricalData(t, f))
		assertGrantMigrationVersion(t, f, 59)
		count, err := f.CountRows(t, table, "principal_kind = 'agent'")
		require.NoError(t, err)
		assert.Equal(t, int64(1), count)
	})
	t.Run("down holds both locks through column removal", func(t *testing.T) {
		f := agentGrantsMigrationFixture(t)
		before := agentGrantsHistoricalData(t, f)
		oldSchema := agentGrantsOwnershipSchema(t, f)
		require.NoError(t, f.Up(t, 59))
		gate, _ := grantMigrationConnection(t, f)
		_, err := gate.ExecContext(context.Background(), `SELECT pg_advisory_lock(590061)`)
		require.NoError(t, err)
		defer func() { _, _ = gate.ExecContext(context.Background(), `SELECT pg_advisory_unlock(590061)`) }()
		// The event trigger pauses the real down transaction after both kind columns are gone,
		// before commit. No production hook or replacement migration is used.
		require.NoError(t, f.ExecuteSQL(t, `CREATE FUNCTION pause_principal_kind_down() RETURNS event_trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid IN ('user_grants'::regclass, 'user_sessions'::regclass)
				AND attname = 'principal_kind' AND NOT attisdropped) THEN
				PERFORM pg_advisory_xact_lock(590061);
			END IF;
		END $$;
		CREATE EVENT TRIGGER pause_principal_kind_down ON ddl_command_end WHEN TAG IN ('ALTER TABLE')
		EXECUTE FUNCTION pause_principal_kind_down();`))
		m, err := f.newMigrationRunner(t)
		require.NoError(t, err)
		defer func() {
			_, _ = gate.ExecContext(context.Background(), `SELECT pg_advisory_unlock(590061)`)
			_, _ = m.Close()
		}()
		result := make(chan error, 1)
		go func() { result <- m.Steps(-1) }()
		var downPID int
		require.Eventually(t, func() bool {
			err := f.db.QueryRowContext(context.Background(), `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND objid = 590061 AND NOT granted`).Scan(&downPID)
			return err == nil
		}, 3*time.Second, 10*time.Millisecond, "down must reach the post-DDL gate")
		for _, locked := range []string{"user_grants", "user_sessions"} {
			waitForMigrationLock(t, f, downPID, locked, "AccessExclusiveLock", true)
		}
		writer, writerPID := grantMigrationConnection(t, f)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		written := make(chan error, 1)
		statement := insert()
		go func() { _, err := writer.ExecContext(ctx, statement); written <- err }()
		require.Eventually(t, func() bool {
			var blocked bool
			err := f.db.QueryRowContext(context.Background(), `SELECT $1 = ANY(pg_blocking_pids($2))`, downPID, writerPID).Scan(&blocked)
			return err == nil && blocked
		}, time.Second, 10*time.Millisecond)
		select {
		case err := <-written:
			t.Fatalf("agent writer finished before down committed: %v", err)
		default:
		}
		_, err = gate.ExecContext(context.Background(), `SELECT pg_advisory_unlock(590061)`)
		require.NoError(t, err)
		require.NoError(t, <-result)
		migrationSQLState(t, <-written, "42703")
		require.NoError(t, f.ExecuteSQL(t, `DROP EVENT TRIGGER pause_principal_kind_down; DROP FUNCTION pause_principal_kind_down()`))
		assertGrantMigrationVersion(t, f, 58)
		assert.Equal(t, oldSchema, agentGrantsOwnershipSchema(t, f))
		assert.Equal(t, before, agentGrantsHistoricalData(t, f), "no agent insert can turn into a human row")
		count, err := f.CountRows(t, table)
		require.NoError(t, err)
		assert.Equal(t, int64(2), count)
	})
	t.Run("lock timeout is atomic", func(t *testing.T) {
		f := agentGrantsMigrationFixture(t)
		require.NoError(t, f.Up(t, 59))
		before := agentGrantsHistoricalData(t, f)
		schema := agentGrantsOwnershipSchema(t, f)
		writer, _ := grantMigrationConnection(t, f)
		tx, err := writer.BeginTx(context.Background(), nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(context.Background(), `LOCK TABLE `+table+` IN ROW EXCLUSIVE MODE`)
		require.NoError(t, err)
		down, _ := grantMigrationConnection(t, f)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		migrationSQLState(t, principalKindGuardAttempt(ctx, down, principalKindDownSQL(t, f)), "55P03")
		require.NoError(t, tx.Rollback())
		assert.Equal(t, schema, agentGrantsOwnershipSchema(t, f))
		assert.Equal(t, before, agentGrantsHistoricalData(t, f))
		assertGrantMigrationVersion(t, f, 59)
	})
}

func waitForMigrationLock(t *testing.T, f *MigrationTestFramework, pid int, table, mode string, granted bool) {
	t.Helper()
	require.Eventually(t, func() bool {
		var found bool
		err := f.db.QueryRowContext(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_locks
			WHERE pid = $1 AND relation = $2::regclass AND mode = $3 AND granted = $4)`, pid, table, mode, granted).Scan(&found)
		return err == nil && found
	}, 3*time.Second, 10*time.Millisecond, "%s on %s (granted=%t)", mode, table, granted)
}

// This SQL-only historical fixture models 058 reads, not a legacy binary running at 061.
// Closing it drains its listener and connection pool before any schema transition.
func startHistoricalGrantFixture(t *testing.T, f *MigrationTestFramework) (string, func()) {
	t.Helper()
	assertGrantMigrationVersion(t, f, 58)
	db, err := sql.Open("pgx", f.connStr)
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var grant string
		err := db.QueryRowContext(r.Context(), `SELECT jsonb_build_object('id', id, 'principal', principal)::text
			FROM user_grants WHERE id = $1`, grantMigrationHumanGrant).Scan(&grant)
		if err != nil {
			http.Error(w, "historical grant read failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, grant)
	}))
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		srv.Close()
		require.NoError(t, db.Close())
		stopped = true
		assert.ErrorContains(t, db.PingContext(context.Background()), "database is closed", "closed fixture must not retain a usable connection pool")
	}
	t.Cleanup(stop)
	return srv.URL, stop
}

func assertHistoricalGrantFixture(t *testing.T, url string) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get(url)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var grant struct{ ID, Principal string }
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&grant))
	assert.Equal(t, grantMigrationHumanGrant, grant.ID)
	assert.Equal(t, grantMigrationAgent, grant.Principal)
}

func assertGrantFixtureStopped(t *testing.T, url string) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	resp, err := client.Get(url)
	if resp != nil {
		require.NoError(t, resp.Body.Close())
	}
	require.Error(t, err, "all historical listeners must stop before migration or Builder startup")
}

func startKindAwareGrantBroker(t *testing.T, f *MigrationTestFramework) (*e2ebootstrap.TestServer, func()) {
	t.Helper()
	assertGrantMigrationVersion(t, f, 65)
	cfg := fixtures.LocalConfig()
	cfg.Storage.Postgres.ConnectionURL = f.connStr
	logger := e2ebootstrap.TestLogger(slog.LevelError)
	store, err := storageadapter.NewAdapter(&cfg.Storage, logger)
	require.NoError(t, err)
	// Register storage cleanup even if Builder startup fails.
	t.Cleanup(func() { require.NoError(t, store.Close(context.Background())) })
	builder, err := e2ebootstrap.NewTestServerBuilder(cfg, store, e2ebootstrap.NewServerFactory(cfg, logger), logger)
	require.NoError(t, err)
	enduser, err := builder.Build()
	require.NoError(t, err)
	t.Cleanup(enduser.CloseListener)
	admin, err := e2ebootstrap.NewAdminTestServer(enduser.App(), logger)
	require.NoError(t, err)
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		admin.CloseListener()
		enduser.CloseListener()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, enduser.App().Shutdown(ctx), "background jobs must finish before schema changes")
		require.NoError(t, store.Close(ctx))
		stopped = true
	}
	t.Cleanup(stop)
	return enduser, stop
}

func assertKindAwareHumanGrant(t *testing.T, broker *e2ebootstrap.TestServer) {
	t.Helper()
	resp, err := broker.AuthenticatedGET("/api/consent/agents/"+grantMigrationAgent+"/grants", grantMigrationAgent)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body struct {
		Data struct {
			ID                    string              `json:"id"`
			Principal             string              `json:"principal"`
			GrantedPermissionSets map[string][]string `json:"granted_permission_sets"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, grantMigrationHumanGrant, body.Data.ID, "authenticated human reads never return the colliding agent grant")
	assert.Equal(t, grantMigrationAgent, body.Data.Principal)
	assert.Equal(t, map[string][]string{grantMigrationSet: {grantMigrationService}}, body.Data.GrantedPermissionSets)
}

func TestPrincipalKindStoppedBrokerTransition(t *testing.T) {
	f := agentGrantsMigrationFixture(t)
	before := agentGrantsHistoricalData(t, f)
	legacyURL, stopLegacy := startHistoricalGrantFixture(t, f)
	assertHistoricalGrantFixture(t, legacyURL)
	stopLegacy()
	assertGrantFixtureStopped(t, legacyURL)

	// The operator owns this drain: migration SQL cannot stop old brokers or their jobs.
	require.NoError(t, f.Up(t, 65))
	broker, stop := startKindAwareGrantBroker(t, f)
	assertKindAwareHumanGrant(t, broker)
	require.NoError(t, f.ExecuteSQL(t, agentGrantInsertSQL()))
	require.NoError(t, f.ExecuteSQL(t, serviceAccountSessionSQL()))
	assertKindAwareHumanGrant(t, broker)
	assert.Equal(t, before, agentGrantsHistoricalData(t, f))
	stop()
	assertGrantFixtureStopped(t, broker.BaseURL())
}

func TestPrincipalKindRollbackTransition(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.principal-kind-rollback")
	f := agentGrantsMigrationFixture(t)
	before := agentGrantsHistoricalData(t, f)
	oldSchema := agentGrantsOwnershipSchema(t, f)
	legacyURL, stopLegacy := startHistoricalGrantFixture(t, f)
	assertHistoricalGrantFixture(t, legacyURL)
	stopLegacy()
	assertGrantFixtureStopped(t, legacyURL)
	require.NoError(t, f.Up(t, 65))
	broker, stop := startKindAwareGrantBroker(t, f)
	require.NoError(t, f.ExecuteSQL(t, agentGrantInsertSQL()))
	require.NoError(t, f.ExecuteSQL(t, serviceAccountSessionSQL()))
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO agent_service_account_links (agent_id, service_id, service_account_id)
		VALUES ('`+grantMigrationAgent+`', '`+grantMigrationService+`', '`+grantMigrationAccount+`')`))
	assertKindAwareHumanGrant(t, broker)
	stop()
	assertGrantFixtureStopped(t, broker.BaseURL())

	compatible, stopCompatible := startKindAwareGrantBroker(t, f)
	assertKindAwareHumanGrant(t, compatible)
	for _, table := range []string{"user_grants", "user_sessions"} {
		kinds, err := f.QuerySQL(t, `SELECT string_agg(principal_kind, ',' ORDER BY principal_kind) FROM `+table+` WHERE principal = '`+grantMigrationAgent+`'`)
		require.NoError(t, err)
		assert.Equal(t, "agent,human", kinds, "compatible restart retains both namespaces")
	}
	stopCompatible()
	assertGrantFixtureStopped(t, compatible.BaseURL())

	preflight, err := f.QuerySQL(t, `SELECT NOT EXISTS (SELECT 1 FROM user_grants WHERE principal_kind = 'agent')
		AND NOT EXISTS (SELECT 1 FROM user_sessions WHERE principal_kind = 'agent')`)
	require.NoError(t, err)
	require.Equal(t, "false", preflight, "preflight refuses before any down migration, including link loss")
	conn, _ := grantMigrationConnection(t, f)
	require.ErrorContains(t, principalKindGuardAttempt(context.Background(), conn, principalKindDownSQL(t, f)), "migration 059 down aborted")
	assertGrantMigrationVersion(t, f, 65)
	count, err := f.CountRows(t, "agent_service_account_links")
	require.NoError(t, err)
	assert.Equal(t, int64(1), evidence.Fact(t, "links_after_refusal", count), "preflight refusal must not discard account choices")
	assert.Equal(t, before, agentGrantsHistoricalData(t, f))

	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM user_grants WHERE principal_kind = 'agent'; DELETE FROM user_sessions WHERE principal_kind = 'agent'`))
	preflight, err = f.QuerySQL(t, `SELECT NOT EXISTS (SELECT 1 FROM user_grants WHERE principal_kind = 'agent')
		AND NOT EXISTS (SELECT 1 FROM user_sessions WHERE principal_kind = 'agent')`)
	require.NoError(t, err)
	require.Equal(t, "true", preflight)
	for _, version := range []uint{64, 63, 62, 61, 60, 59, 58} {
		require.NoError(t, f.Down(t, version))
		assertGrantMigrationVersion(t, f, version)
	}
	assert.Equal(t, oldSchema, agentGrantsOwnershipSchema(t, f))
	assert.Equal(t, before, agentGrantsHistoricalData(t, f))
	// Historical reads resume only at 058, never during the partial-down interval.
	restartedURL, stopRestarted := startHistoricalGrantFixture(t, f)
	assertHistoricalGrantFixture(t, restartedURL)
	stopRestarted()
}
