//go:build integration

package migrations

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

var capabilityMetadataTables = []string{"capability_groups", "capabilities"}

func capabilityMetadataMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "capability_metadata_57", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 57)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes)
		VALUES ('58000000-0000-0000-0000-000000000001', 'calendar', 'Calendar', 'cal', decode('0102','hex'), 'stored', 'standard',
		 'https://calendar.example.test', '[{"scope_value":"read","description":"Read"}]');
		INSERT INTO capability_groups (id, canonical_id, name, description, created_at, updated_at)
		VALUES ('58000000-0000-0000-0000-000000000010', 'calendar', 'Calendar', 'Calendar access', '2026-11-01 10:00:00', '2026-11-02 11:00:00');
		INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, created_at, updated_at)
		VALUES ('58000000-0000-0000-0000-000000000020', '58000000-0000-0000-0000-000000000010', 0, 'calendar-view', 'View',
		 'View events', true, '2026-11-01 10:00:00', '2026-11-02 11:00:00');
		INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
		VALUES ('58000000-0000-0000-0000-000000000020', '58000000-0000-0000-0000-000000000001', 0, '["read"]');`))
	return f
}

func capabilityMetadataMigrationData(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	data, err := f.QuerySQL(t, `SELECT jsonb_build_object(
		'groups', (SELECT jsonb_agg(jsonb_build_array(id, canonical_id, name, description, created_at, updated_at) ORDER BY id) FROM capability_groups),
		'capabilities', (SELECT jsonb_agg(jsonb_build_array(id, group_id, position, canonical_id, name, description, read_only, created_at, updated_at) ORDER BY id) FROM capabilities),
		'scopes', (SELECT jsonb_agg(jsonb_build_array(capability_id, service_id, position, scopes) ORDER BY capability_id, service_id) FROM capability_service_scopes)
	)::text`)
	require.NoError(t, err)
	return data
}

func capabilityMetadataColumns(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	columns, err := f.QuerySQL(t, `SELECT COALESCE(string_agg(table_name || '.' || column_name, ',' ORDER BY table_name, column_name), '')
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name IN ('capability_groups', 'capabilities') AND column_name IN ('labels', 'annotations')`)
	require.NoError(t, err)
	return columns
}

const allCapabilityMetadataColumns = "capabilities.annotations,capabilities.labels,capability_groups.annotations,capability_groups.labels"

func TestCapabilityMetadataMigrationUpDownUpPreservesExistingData(t *testing.T) {
	f := capabilityMetadataMigrationFixture(t)
	before := capabilityMetadataMigrationData(t, f)
	require.NoError(t, f.Up(t, 58))
	assert.Equal(t, before, capabilityMetadataMigrationData(t, f))
	assert.Equal(t, allCapabilityMetadataColumns, capabilityMetadataColumns(t, f))
	for _, table := range capabilityMetadataTables {
		for _, column := range []string{"labels", "annotations"} {
			shape, err := f.QuerySQL(t, `SELECT data_type = 'jsonb' AND is_nullable = 'NO' AND column_default = '''{}''::jsonb'
				FROM information_schema.columns WHERE table_schema = 'public' AND table_name = '`+table+`' AND column_name = '`+column+`'`)
			require.NoError(t, err)
			assert.Equal(t, "true", shape, "%s.%s must be JSONB NOT NULL DEFAULT '{}'", table, column)
			empty, err := f.QuerySQL(t, `SELECT bool_and(`+column+` = '{}'::jsonb) FROM `+table)
			require.NoError(t, err)
			assert.Equal(t, "true", empty, "pre-migration %s read as empty %s", table, column)
		}
	}
	require.NoError(t, f.Down(t, 57))
	assert.Empty(t, capabilityMetadataColumns(t, f))
	assert.Equal(t, before, capabilityMetadataMigrationData(t, f), "rollback loses only capability metadata")
	require.NoError(t, f.Up(t, 58))
	assert.Equal(t, before, capabilityMetadataMigrationData(t, f))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(58), version)
	assert.False(t, dirty)
}

func TestCapabilityMetadataMigrationRejectsNonObjectValues(t *testing.T) {
	f := capabilityMetadataMigrationFixture(t)
	require.NoError(t, f.Up(t, 58))
	for _, table := range capabilityMetadataTables {
		for _, column := range []string{"labels", "annotations"} {
			constraint := "chk_" + table + "_" + column + "_object"
			for _, value := range []string{"null", "[]", `"text"`, "1"} {
				t.Run(table+"."+column+"="+value, func(t *testing.T) {
					_, err := f.db.ExecContext(context.Background(), `UPDATE `+table+` SET `+column+` = $1::jsonb`, value)
					var pgErr *pgconn.PgError
					require.ErrorAs(t, err, &pgErr)
					assert.Equal(t, "23514", pgErr.Code)
					assert.Equal(t, constraint, pgErr.ConstraintName)
				})
			}
			t.Run(table+"."+column+" accepts an object", func(t *testing.T) {
				_, err := f.db.ExecContext(context.Background(), `UPDATE `+table+` SET `+column+` = $1::jsonb`, `{"tier":"gold"}`)
				require.NoError(t, err)
			})
		}
	}
}

func TestCapabilityMetadataMigrationBusyTableFailsWithoutQueueing(t *testing.T) {
	for _, table := range capabilityMetadataTables {
		t.Run("up with busy "+table, func(t *testing.T) {
			f := capabilityMetadataMigrationFixture(t)
			before := capabilityMetadataMigrationData(t, f)
			boundLockWait(f)
			release := holdReadLock(t, f, table)
			started := time.Now()
			err := f.Up(t, 58)
			require.ErrorContains(t, err, "could not obtain lock on relation", "a busy table must fail NOWAIT instead of queueing an exclusive lock")
			assert.Less(t, time.Since(started), 5*time.Second)
			assert.Empty(t, capabilityMetadataColumns(t, f), "contention must roll back every added column")
			assert.Equal(t, before, capabilityMetadataMigrationData(t, f))
			release()
			require.NoError(t, f.Force(t, 57))
			require.NoError(t, f.Up(t, 58))
		})
		t.Run("down with busy "+table, func(t *testing.T) {
			f := capabilityMetadataMigrationFixture(t)
			require.NoError(t, f.Up(t, 58))
			boundLockWait(f)
			release := holdReadLock(t, f, table)
			err := f.Down(t, 57)
			require.ErrorContains(t, err, "could not obtain lock on relation")
			assert.Equal(t, allCapabilityMetadataColumns, capabilityMetadataColumns(t, f), "contention must keep every column")
			release()
			require.NoError(t, f.Force(t, 58))
			require.NoError(t, f.Down(t, 57))
			assert.Empty(t, capabilityMetadataColumns(t, f))
		})
	}
}
