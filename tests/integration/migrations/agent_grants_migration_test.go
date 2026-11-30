//go:build integration

package migrations

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

const (
	agentGrantsMigrationAgentID         = "53000000-0000-0000-0000-00000000000a"
	agentGrantsMigrationServiceID       = "53000000-0000-0000-0000-000000000001"
	agentGrantsMigrationOtherServiceID  = "53000000-0000-0000-0000-000000000002"
	agentGrantsMigrationAccountID       = "53000000-0000-0000-0000-000000000003"
	agentGrantsMigrationOtherAccountID  = "53000000-0000-0000-0000-000000000004"
	agentGrantsMigrationHumanGrantID    = "53000000-0000-0000-0000-000000000005"
	agentGrantsMigrationUUIDPrincipalID = "53000000-0000-0000-0000-000000000006"
	agentGrantsMigrationSessionID       = "53000000-0000-0000-0000-000000000007"
)

func agentGrantsMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "agent_grants_52", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 52)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO agents (id, display_name, description)
		VALUES ('`+agentGrantsMigrationAgentID+`', 'Triage Bot', 'Triages tickets');
		INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery,
		 token_endpoint, authorize_endpoint, scopes, authorization_params, version, created_at, updated_at)
		VALUES ('`+agentGrantsMigrationServiceID+`', 'company-platform', 'Company Platform', 'platform-client', decode('01020304','hex'),
		 'https://idp.example.test', false, 'https://idp.example.test/token', 'https://idp.example.test/authorize',
		 '[{"scope_value":"read","description":"Read"}]', '{}', 3, '2020-01-02 03:04:05', '2021-02-03 04:05:06'),
		('`+agentGrantsMigrationOtherServiceID+`', 'other-platform', 'Other Platform', 'other-client', decode('05060708','hex'),
		 'https://other.example.test', false, 'https://other.example.test/token', 'https://other.example.test/authorize',
		 '[{"scope_value":"read","description":"Read"}]', '{}', 1, '2020-01-02 03:04:05', '2021-02-03 04:05:06');
		INSERT INTO service_accounts
		(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary, version, created_at, updated_at)
		VALUES ('`+agentGrantsMigrationAccountID+`', '`+agentGrantsMigrationServiceID+`', 'platform-triage-bot', 'jwt_bearer',
		 '["read"]', decode('0a0b0c','hex'), '{"format":"signed_jwt"}', 2, '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00'),
		('`+agentGrantsMigrationOtherAccountID+`', '`+agentGrantsMigrationOtherServiceID+`', 'other-triage-bot', 'jwt_bearer',
		 '["read"]', decode('0d0e0f','hex'), '{"format":"signed_jwt"}', 1, '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00');
		INSERT INTO user_grants (id, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
		VALUES ('`+agentGrantsMigrationHumanGrantID+`', 'alice@example.test', '`+agentGrantsMigrationAgentID+`',
		 '2030-01-01 00:00:00', '["53000000-0000-0000-0000-0000000000f1"]', '2020-01-02 03:04:05', '2021-02-03 04:05:06'),
		('`+agentGrantsMigrationUUIDPrincipalID+`', '`+agentGrantsMigrationAgentID+`', '`+agentGrantsMigrationAgentID+`',
		 NULL, '[]', '2020-01-02 03:04:05', '2021-02-03 04:05:06');
		INSERT INTO user_sessions
		(id, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type, scope, encryption_context,
		 initiated_at, created_at, updated_at, callback_id)
		VALUES ('`+agentGrantsMigrationSessionID+`', 'alice@example.test', '`+agentGrantsMigrationServiceID+`',
		 decode('11223344','hex'), decode('55667788','hex'), 'Bearer', ARRAY['read'],
		 '{"service_id":"`+agentGrantsMigrationServiceID+`"}', '2020-01-02 03:04:05+00',
		 '2020-01-02 03:04:05+00', '2021-02-03 04:05:06+00', 'original-callback');`))
	return f
}

func agentGrantsMigrationData(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_build_object(
		'grants', (SELECT jsonb_agg(jsonb_build_array(id, principal, agent_id, valid_until, granted_permission_sets,
		 created_at, updated_at) ORDER BY id) FROM user_grants),
		'sessions', (SELECT jsonb_agg(jsonb_build_array(id, principal, service_id, encrypted_access_token,
		 encrypted_refresh_token, token_type, access_token_expires_at, refresh_token_expires_at, scope,
		 encryption_context, initiated_at, created_at, updated_at, callback_id) ORDER BY id) FROM user_sessions),
		'accounts', (SELECT jsonb_agg(jsonb_build_array(id, service_id, canonical_id, kind, scopes, credential_encrypted,
		 credential_summary, credential_expires_at, version, created_at, updated_at) ORDER BY id) FROM service_accounts)
	)::text`)
	require.NoError(t, err)
	return data
}

// agentGrantsMigrationSchema lists, by name, the constraints and indexes that
// migration 053 adds or replaces and the tables and columns it creates.
func agentGrantsMigrationSchema(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	schema, err := f.QuerySQL(t, `SELECT jsonb_build_object(
		'constraints', (SELECT COALESCE(jsonb_agg(conrelid::regclass::text || '.' || conname ORDER BY conrelid::regclass::text, conname), '[]')
		 FROM pg_constraint WHERE conname IN ('uq_principal_agent', 'user_sessions_principal_service_unique',
		  'uq_user_grants_kind_principal_agent', 'uq_user_sessions_kind_principal_service', 'chk_user_grants_principal_kind',
		  'chk_user_grants_agent_principal', 'chk_user_sessions_principal_kind', 'uq_service_accounts_id_service',
		  'fk_agent_grant_bindings_account')),
		'indexes', (SELECT COALESCE(jsonb_agg(indexname ORDER BY indexname), '[]') FROM pg_indexes
		 WHERE schemaname = 'public' AND indexname IN ('idx_user_sessions_principal_service', 'idx_agent_grant_bindings_account')),
		'tables', (SELECT COALESCE(jsonb_agg(table_name::text ORDER BY table_name), '[]') FROM information_schema.tables
		 WHERE table_schema = 'public' AND table_name IN ('agent_grants', 'agent_grant_service_account_bindings')),
		'columns', (SELECT COALESCE(jsonb_agg(table_name || '.' || column_name ORDER BY table_name), '[]') FROM information_schema.columns
		 WHERE table_schema = 'public' AND column_name = 'principal_kind')
	)::text`)
	require.NoError(t, err)
	return schema
}

const agentGrantsMigrationSchemaAt52 = `{"columns": [], "indexes": ["idx_user_sessions_principal_service"], "tables": [], ` +
	`"constraints": ["user_grants.uq_principal_agent", "user_sessions.user_sessions_principal_service_unique"]}`

const agentGrantsMigrationSchemaAt53 = `{"columns": ["user_grants.principal_kind", "user_sessions.principal_kind"], ` +
	`"indexes": ["idx_agent_grant_bindings_account"], ` +
	`"tables": ["agent_grant_service_account_bindings", "agent_grants"], ` +
	`"constraints": ["agent_grant_service_account_bindings.fk_agent_grant_bindings_account", ` +
	`"service_accounts.uq_service_accounts_id_service", "user_grants.chk_user_grants_agent_principal", ` +
	`"user_grants.chk_user_grants_principal_kind", "user_grants.uq_user_grants_kind_principal_agent", ` +
	`"user_sessions.chk_user_sessions_principal_kind", "user_sessions.uq_user_sessions_kind_principal_service"]}`

func insertAgentGrantsMigrationAgent(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	agentID := uuid.NewString()
	_, err := f.db.ExecContext(context.Background(), `INSERT INTO agents (id, display_name, description) VALUES ($1, 'Agent', 'Definition')`, agentID)
	require.NoError(t, err)
	return agentID
}

func insertAgentGrantsMigrationGrant(f *MigrationTestFramework, kind, principal, agentID string) (string, error) {
	grantID := uuid.NewString()
	_, err := f.db.ExecContext(context.Background(), `INSERT INTO user_grants (id, principal_kind, principal, agent_id, granted_permission_sets)
		VALUES ($1, $2, $3, $4, '[]')`, grantID, kind, principal, agentID)
	return grantID, err
}

func insertAgentGrantsMigrationAgentGrant(t *testing.T, f *MigrationTestFramework, agentID string) string {
	t.Helper()
	grantID, err := insertAgentGrantsMigrationGrant(f, "agent", agentID, agentID)
	require.NoError(t, err)
	_, err = f.db.ExecContext(context.Background(), `INSERT INTO agent_grants (grant_id) VALUES ($1)`, grantID)
	require.NoError(t, err)
	return grantID
}

func insertAgentGrantsMigrationBinding(f *MigrationTestFramework, grantID, serviceID, accountID string) error {
	_, err := f.db.ExecContext(context.Background(), `INSERT INTO agent_grant_service_account_bindings (grant_id, service_id, service_account_id)
		VALUES ($1, $2, $3)`, grantID, serviceID, accountID)
	return err
}

func requireAgentGrantsMigrationPgError(t *testing.T, err error, code, constraint string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, code, pgErr.Code)
	assert.Equal(t, constraint, pgErr.ConstraintName)
}

func TestAgentGrantsMigrationUpDownUpPreservesExistingData(t *testing.T) {
	f := agentGrantsMigrationFixture(t)
	before := agentGrantsMigrationData(t, f)
	assert.JSONEq(t, agentGrantsMigrationSchemaAt52, agentGrantsMigrationSchema(t, f))

	for cycle := range 2 {
		require.NoError(t, f.Up(t, 53), "cycle %d", cycle)
		assert.JSONEq(t, agentGrantsMigrationSchemaAt53, agentGrantsMigrationSchema(t, f), "cycle %d", cycle)
		assert.Equal(t, before, agentGrantsMigrationData(t, f), "cycle %d: existing rows keep every column", cycle)
		kinds, err := f.QuerySQL(t, `SELECT (SELECT string_agg(DISTINCT principal_kind, ',') FROM user_grants) || '|' ||
			(SELECT string_agg(DISTINCT principal_kind, ',') FROM user_sessions)`)
		require.NoError(t, err)
		assert.Equal(t, "human|human", kinds, "cycle %d: rows from before 053 read as human", cycle)

		grantID := insertAgentGrantsMigrationAgentGrant(t, f, agentGrantsMigrationAgentID)
		require.NoError(t, insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationServiceID, agentGrantsMigrationAccountID))

		require.NoError(t, f.Down(t, 52), "cycle %d", cycle)
		assert.JSONEq(t, agentGrantsMigrationSchemaAt52, agentGrantsMigrationSchema(t, f),
			"cycle %d: rollback drops the new tables and restores the original constraints and index", cycle)
		assert.Equal(t, before, agentGrantsMigrationData(t, f),
			"cycle %d: rollback removes only the agent grant, keeping the human grant whose principal is the agent's UUID", cycle)
	}

	require.NoError(t, f.Up(t, 53))
	count, err := f.CountRows(t, "agent_grants")
	require.NoError(t, err)
	assert.Zero(t, count)
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(53), version)
	assert.False(t, dirty)
}

func TestAgentGrantsMigrationRestoresOriginalUniqueness(t *testing.T) {
	f := agentGrantsMigrationFixture(t)
	require.NoError(t, f.Up(t, 53))
	require.NoError(t, f.Down(t, 52))

	_, err := f.db.ExecContext(context.Background(), `INSERT INTO user_grants (id, principal, agent_id, granted_permission_sets)
		VALUES ($1, 'alice@example.test', $2, '[]')`, uuid.NewString(), agentGrantsMigrationAgentID)
	requireAgentGrantsMigrationPgError(t, err, "23505", "uq_principal_agent")

	_, err = f.db.ExecContext(context.Background(), `INSERT INTO user_sessions
		(id, principal, service_id, encrypted_access_token, scope, encryption_context)
		VALUES ($1, 'alice@example.test', $2, decode('01','hex'), ARRAY['read'], '{}')`, uuid.NewString(), agentGrantsMigrationServiceID)
	requireAgentGrantsMigrationPgError(t, err, "23505", "user_sessions_principal_service_unique")
}

func TestAgentGrantsMigrationEnforcesConstraints(t *testing.T) {
	f := agentGrantsMigrationFixture(t)
	require.NoError(t, f.Up(t, 53))
	ctx := context.Background()

	t.Run("a second human grant for the same principal and agent is refused", func(t *testing.T) {
		_, err := insertAgentGrantsMigrationGrant(f, "human", "alice@example.test", agentGrantsMigrationAgentID)
		requireAgentGrantsMigrationPgError(t, err, "23505", "uq_user_grants_kind_principal_agent")
	})

	t.Run("a human grant and an agent grant with equal principal text coexist", func(t *testing.T) {
		agentID := insertAgentGrantsMigrationAgent(t, f)
		_, err := insertAgentGrantsMigrationGrant(f, "human", agentID, agentID)
		require.NoError(t, err)
		_, err = insertAgentGrantsMigrationGrant(f, "agent", agentID, agentID)
		require.NoError(t, err)
	})

	t.Run("a second agent grant for the same agent is refused", func(t *testing.T) {
		agentID := insertAgentGrantsMigrationAgent(t, f)
		_, err := insertAgentGrantsMigrationGrant(f, "agent", agentID, agentID)
		require.NoError(t, err)
		_, err = insertAgentGrantsMigrationGrant(f, "agent", agentID, agentID)
		requireAgentGrantsMigrationPgError(t, err, "23505", "uq_user_grants_kind_principal_agent")
	})

	t.Run("an unknown grant principal kind is refused", func(t *testing.T) {
		_, err := insertAgentGrantsMigrationGrant(f, "robot", "bob@example.test", agentGrantsMigrationAgentID)
		requireAgentGrantsMigrationPgError(t, err, "23514", "chk_user_grants_principal_kind")
	})

	t.Run("an agent grant whose principal is not the agent's UUID is refused", func(t *testing.T) {
		agentID := insertAgentGrantsMigrationAgent(t, f)
		_, err := insertAgentGrantsMigrationGrant(f, "agent", agentGrantsMigrationAgentID, agentID)
		requireAgentGrantsMigrationPgError(t, err, "23514", "chk_user_grants_agent_principal")
		_, err = insertAgentGrantsMigrationGrant(f, "agent", "bob@example.test", agentID)
		requireAgentGrantsMigrationPgError(t, err, "23514", "chk_user_grants_agent_principal")
	})

	t.Run("sessions are unique per kind, principal and service", func(t *testing.T) {
		insertSession := func(kind, principal string) error {
			_, err := f.db.ExecContext(ctx, `INSERT INTO user_sessions
				(id, principal_kind, principal, service_id, encrypted_access_token, scope, encryption_context)
				VALUES ($1, $2, $3, $4, decode('01','hex'), ARRAY['read'], '{}')`, uuid.NewString(), kind, principal, agentGrantsMigrationServiceID)
			return err
		}
		requireAgentGrantsMigrationPgError(t, insertSession("human", "alice@example.test"), "23505", "uq_user_sessions_kind_principal_service")
		require.NoError(t, insertSession("agent", "alice@example.test"))
		requireAgentGrantsMigrationPgError(t, insertSession("robot", "carol@example.test"), "23514", "chk_user_sessions_principal_kind")
	})

	t.Run("an agent grant version below one is refused", func(t *testing.T) {
		agentID := insertAgentGrantsMigrationAgent(t, f)
		grantID, err := insertAgentGrantsMigrationGrant(f, "agent", agentID, agentID)
		require.NoError(t, err)
		_, err = f.db.ExecContext(ctx, `INSERT INTO agent_grants (grant_id, version) VALUES ($1, 0)`, grantID)
		requireAgentGrantsMigrationPgError(t, err, "23514", "chk_agent_grants_version")
	})

	t.Run("a binding to an account of another service is refused", func(t *testing.T) {
		grantID := insertAgentGrantsMigrationAgentGrant(t, f, insertAgentGrantsMigrationAgent(t, f))
		err := insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationOtherServiceID, agentGrantsMigrationAccountID)
		requireAgentGrantsMigrationPgError(t, err, "23503", "fk_agent_grant_bindings_account")
	})

	t.Run("a grant binds at most one account per service", func(t *testing.T) {
		grantID := insertAgentGrantsMigrationAgentGrant(t, f, insertAgentGrantsMigrationAgent(t, f))
		require.NoError(t, insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationServiceID, agentGrantsMigrationAccountID))
		require.NoError(t, insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationOtherServiceID, agentGrantsMigrationOtherAccountID))
		err := insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationServiceID, agentGrantsMigrationAccountID)
		requireAgentGrantsMigrationPgError(t, err, "23505", "agent_grant_service_account_bindings_pkey")
	})

	t.Run("a bound service account cannot be deleted", func(t *testing.T) {
		accountID := uuid.NewString()
		require.NoError(t, insertAgentGrantsMigrationServiceAccount(f, accountID, agentGrantsMigrationServiceID, "bound-"+accountID[:8]))
		grantID := insertAgentGrantsMigrationAgentGrant(t, f, insertAgentGrantsMigrationAgent(t, f))
		require.NoError(t, insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationServiceID, accountID))

		_, err := f.db.ExecContext(ctx, `DELETE FROM service_accounts WHERE id = $1`, accountID)
		requireAgentGrantsMigrationPgError(t, err, "23503", "fk_agent_grant_bindings_account")
		count, err := f.CountRows(t, "service_accounts", "id = '"+accountID+"'")
		require.NoError(t, err)
		assert.Equal(t, int64(1), count)
	})

	t.Run("deleting the agent removes its grant, version and bindings", func(t *testing.T) {
		agentID := insertAgentGrantsMigrationAgent(t, f)
		grantID := insertAgentGrantsMigrationAgentGrant(t, f, agentID)
		require.NoError(t, insertAgentGrantsMigrationBinding(f, grantID, agentGrantsMigrationServiceID, agentGrantsMigrationAccountID))

		_, err := f.db.ExecContext(ctx, `DELETE FROM agents WHERE id = $1`, agentID)
		require.NoError(t, err)
		for table, where := range map[string]string{
			"user_grants":                          "id = '" + grantID + "'",
			"agent_grants":                         "grant_id = '" + grantID + "'",
			"agent_grant_service_account_bindings": "grant_id = '" + grantID + "'",
		} {
			count, err := f.CountRows(t, table, where)
			require.NoError(t, err)
			assert.Zero(t, count, "%s keeps a row of the deleted agent", table)
		}
		count, err := f.CountRows(t, "service_accounts", "id = '"+agentGrantsMigrationAccountID+"'")
		require.NoError(t, err)
		assert.Equal(t, int64(1), count, "the bound account outlives the agent")
	})
}

func insertAgentGrantsMigrationServiceAccount(f *MigrationTestFramework, accountID, serviceID, canonicalID string) error {
	_, err := f.db.ExecContext(context.Background(), `INSERT INTO service_accounts
		(id, service_id, canonical_id, kind, scopes, credential_encrypted, credential_summary)
		VALUES ($1, $2, $3, 'jwt_bearer', '["read"]', decode('01','hex'), '{}')`, accountID, serviceID, canonicalID)
	return err
}
