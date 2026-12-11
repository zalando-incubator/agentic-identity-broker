//go:build integration

package migrations

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// consentGranularitySeed (migration 059 schema) holds an agent without capability lists, one
// with a list in one entry, one without permission sets, and one whose capabilities array was
// written empty directly.
const consentGranularitySeed = `
	INSERT INTO agents (id, display_name, description, permission_sets) VALUES
		('59000000-0000-0000-0000-000000000001', 'Docs Helper', 'No lists',
		 '[{"permission_set_id":"59000000-0000-0000-0000-000000000010","requirement_type":"mandatory"}]'),
		('59000000-0000-0000-0000-000000000002', 'Workspace Assistant', 'One list',
		 '[{"permission_set_id":"59000000-0000-0000-0000-000000000010","requirement_type":"mandatory"},{"permission_set_id":"59000000-0000-0000-0000-000000000011","requirement_type":"optional","capabilities":[{"capability_id":"59000000-0000-0000-0000-000000000020","requirement_type":"mandatory"}]}]'),
		('59000000-0000-0000-0000-000000000003', 'Bare', 'No permission sets', NULL),
		('59000000-0000-0000-0000-000000000004', 'Empty list', 'Empty capabilities array',
		 '[{"permission_set_id":"59000000-0000-0000-0000-000000000010","requirement_type":"mandatory","capabilities":[]}]');`

const consentGranularities = `SELECT id::text, consent_granularity FROM agents ORDER BY id`

func TestMigration060DerivesExistingAgents(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 59))
	require.NoError(t, f.ExecuteSQL(t, consentGranularitySeed))

	require.NoError(t, f.Up(t, 60))

	rows := queryRows(t, f, consentGranularities)
	assert.Equal(t, [][]string{
		{"59000000-0000-0000-0000-000000000001", "services"},
		{"59000000-0000-0000-0000-000000000002", "capabilities"},
		{"59000000-0000-0000-0000-000000000003", "services"},
		{"59000000-0000-0000-0000-000000000004", "services"},
	}, rows)
	for _, row := range queryRows(t, f, `SELECT consent_granularity, COALESCE(permission_sets, '[]'::jsonb)::text FROM agents ORDER BY id`) {
		var entries []storage.AgentPermissionSetEntry
		require.NoError(t, json.Unmarshal([]byte(row[1]), &entries))
		assert.Equal(t, string(agents.DeriveConsentGranularity(entries)), row[0], "SQL backfill and Go derivation agree")
	}
}

func TestMigration060RejectsUnknownValues(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 59))
	require.NoError(t, f.ExecuteSQL(t, consentGranularitySeed))
	require.NoError(t, f.Up(t, 60))

	err := f.ExecuteSQL(t, `UPDATE agents SET consent_granularity = 'other' WHERE id = '59000000-0000-0000-0000-000000000001'`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agents_consent_granularity_check")

	err = f.ExecuteSQL(t, `UPDATE agents SET consent_granularity = NULL WHERE id = '59000000-0000-0000-0000-000000000001'`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "consent_granularity")
}

func TestMigration060DownUpRoundTrip(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 59))
	require.NoError(t, f.ExecuteSQL(t, consentGranularitySeed))
	require.NoError(t, f.Up(t, 60))
	derived := queryRows(t, f, consentGranularities)
	agentsBefore, err := f.QuerySQL(t, `SELECT jsonb_agg(jsonb_build_object('id', id, 'sets', permission_sets) ORDER BY id)::text FROM agents`)
	require.NoError(t, err)

	require.NoError(t, f.Down(t, 59))

	exists, err := f.ColumnExists(t, "agents", "consent_granularity")
	require.NoError(t, err)
	assert.False(t, exists)
	agentsAfter, err := f.QuerySQL(t, `SELECT jsonb_agg(jsonb_build_object('id', id, 'sets', permission_sets) ORDER BY id)::text FROM agents`)
	require.NoError(t, err)
	assert.Equal(t, agentsBefore, agentsAfter)

	require.NoError(t, f.Up(t, 60))
	assert.Equal(t, derived, queryRows(t, f, consentGranularities))
}
