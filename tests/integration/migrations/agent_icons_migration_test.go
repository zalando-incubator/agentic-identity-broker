//go:build integration

package migrations

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func agentIconMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "agent_icons_64", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 64)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO agents
        (id, canonical_id, client_id, external_id, display_name, description, governance_url,
         user_documentation_url, agent_interface_url, service_requirements, permission_sets,
         redirect_uris, allowed_scopes, labels, annotations, created_at, updated_at)
        VALUES ('58000000-0000-0000-0000-000000000001', 'atlas-agent', 'atlas-client', 'atlas-registry',
         'Atlas Agent', 'Research assistant', 'https://atlas.example.test/governance',
         'https://atlas.example.test/docs', 'https://atlas.example.test/ui', '[]', '[]',
         ARRAY['https://atlas.example.test/callback'], ARRAY['read'], '{"team":"atlas"}', '{"note":"keep"}',
         '2020-01-02 03:04:05', '2021-02-03 04:05:06');
        INSERT INTO agent_client_uris (agent_id, client_uri)
        VALUES ('58000000-0000-0000-0000-000000000001', 'https://atlas.example.test/client.json');`))
	return f
}

func agentIconMigrationData(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_build_object(
        'agents', (SELECT jsonb_agg(jsonb_build_array(id, canonical_id, client_id, external_id,
         display_name, description, governance_url, user_documentation_url, agent_interface_url,
         service_requirements, permission_sets, redirect_uris, allowed_scopes, labels, annotations,
         created_at, updated_at) ORDER BY id) FROM agents),
        'client_uris', (SELECT jsonb_agg(jsonb_build_array(agent_id, client_uri) ORDER BY client_uri)
         FROM agent_client_uris)
        )::text`)
	require.NoError(t, err)
	return data
}

func TestAgentIconsMigrationUpDownUpPreservesExistingData(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.agent-icon-column")
	f := agentIconMigrationFixture(t)
	before := agentIconMigrationData(t, f)
	require.NoError(t, f.Up(t, 65))
	assert.Equal(t, before, agentIconMigrationData(t, f))
	columnType, err := f.GetColumnType(t, "agents", "icon_svg")
	require.NoError(t, err)
	assert.Equal(t, "text", columnType)
	shape, err := f.QuerySQL(t, `SELECT is_nullable = 'YES' AND column_default IS NULL
		FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'agents' AND column_name = 'icon_svg'`)
	require.NoError(t, err)
	assert.Equal(t, "true", shape)
	absent, err := f.QuerySQL(t, `SELECT icon_svg IS NULL FROM agents`)
	require.NoError(t, err)
	assert.Equal(t, "true", absent, "old rows must remain absent without a backfill")

	const source = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\r\n<svg xmlns=\"http://www.w3.org/2000/svg\"><text>Ä &amp; 東京 🗺</text></svg>\n"
	_, err = f.db.ExecContext(context.Background(), `UPDATE agents SET icon_svg=$1`, source)
	require.NoError(t, err)
	stored, err := f.QuerySQL(t, `SELECT icon_svg FROM agents`)
	require.NoError(t, err)
	assert.Equal(t, []byte(source), []byte(stored))
	assert.Equal(t, before, agentIconMigrationData(t, f))
	require.NoError(t, f.Down(t, 64))
	exists, err := f.ColumnExists(t, "agents", "icon_svg")
	require.NoError(t, err)
	assert.False(t, evidence.Fact(t, "column_after_down", exists))
	assert.Equal(t, before, agentIconMigrationData(t, f), "rollback loses only icon metadata")
	require.NoError(t, f.Up(t, 65))
	assert.Equal(t, before, agentIconMigrationData(t, f))
	absent, err = f.QuerySQL(t, `SELECT icon_svg IS NULL FROM agents`)
	require.NoError(t, err)
	assert.Equal(t, "true", absent)
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(65), evidence.Fact(t, "schema_version", version))
	assert.False(t, evidence.Fact(t, "schema_dirty", dirty))
}

func TestAgentIconsMigrationEnforcesDecodedByteShapeOnly(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.agent-icon-size")
	f := agentIconMigrationFixture(t)
	require.NoError(t, f.Up(t, 65))
	for _, tc := range []struct {
		name  string
		value any
		valid bool
	}{
		{name: "null", value: nil, valid: true},
		{name: "one byte", value: "x", valid: true},
		{name: "ASCII boundary", value: strings.Repeat("x", 65536), valid: true},
		{name: "UTF8 boundary", value: strings.Repeat("界", 21845) + "x", valid: true},
		{name: "not XML is application concern", value: "not an SVG document", valid: true},
		{name: "empty", value: ""},
		{name: "ASCII over limit", value: strings.Repeat("x", 65537)},
		{name: "UTF8 over limit", value: strings.Repeat("界", 21845) + "xx"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := f.QuerySQL(t, `SELECT COALESCE(icon_svg, '<absent>') FROM agents`)
			require.NoError(t, err)
			_, err = f.db.ExecContext(context.Background(), `UPDATE agents SET icon_svg=$1`, tc.value)
			if tc.valid {
				require.NoError(t, err)
				var value sql.NullString
				require.NoError(t, f.db.QueryRowContext(context.Background(), `SELECT icon_svg FROM agents`).Scan(&value))
				if tc.value == nil {
					assert.False(t, value.Valid)
				} else {
					assert.True(t, value.Valid)
					assert.Equal(t, []byte(tc.value.(string)), []byte(value.String))
				}
				return
			}
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			assert.Equal(t, "23514", pgErr.Code)
			assert.Equal(t, "chk_agents_icon_svg", pgErr.ConstraintName)
			after, err := f.QuerySQL(t, `SELECT COALESCE(icon_svg, '<absent>') FROM agents`)
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}

func TestAgentIconsMigrationDDLFailureIsAtomic(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.agent-icon-atomic")
	f := agentIconMigrationFixture(t)
	before := agentIconMigrationData(t, f)
	require.NoError(t, f.ExecuteSQL(t, `ALTER TABLE agents ADD CONSTRAINT chk_agents_icon_svg CHECK (true)`))
	require.Error(t, f.Up(t, 65), "a conflicting constraint must roll back the added column")
	exists, err := f.ColumnExists(t, "agents", "icon_svg")
	require.NoError(t, err)
	assert.False(t, exists)
	assert.Equal(t, before, agentIconMigrationData(t, f))
	require.NoError(t, f.Force(t, 64))
	require.NoError(t, f.ExecuteSQL(t, `ALTER TABLE agents DROP CONSTRAINT chk_agents_icon_svg`))
	require.NoError(t, f.Up(t, 65))
	require.NoError(t, f.ExecuteSQL(t, `CREATE VIEW icon_migration_dependency AS SELECT icon_svg FROM agents`))
	require.Error(t, f.Down(t, 64), "a dependent view must roll back constraint removal with the column drop")
	exists, err = f.ColumnExists(t, "agents", "icon_svg")
	require.NoError(t, err)
	assert.True(t, exists)
	constraint, err := f.QuerySQL(t, `SELECT EXISTS (SELECT 1 FROM pg_constraint
		WHERE conrelid = 'agents'::regclass AND conname = 'chk_agents_icon_svg')`)
	require.NoError(t, err)
	assert.Equal(t, "true", constraint)
	assert.Equal(t, before, agentIconMigrationData(t, f))
	require.NoError(t, f.Force(t, 65))
	require.NoError(t, f.ExecuteSQL(t, `DROP VIEW icon_migration_dependency`))
	require.NoError(t, f.Down(t, 64))
	require.NoError(t, f.Up(t, 65))
	assert.Equal(t, before, agentIconMigrationData(t, f))
}
