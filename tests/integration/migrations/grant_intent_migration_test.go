//go:build integration

package migrations

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// intentSeed (migration 057 schema) holds four capabilities in two sets, six intent entries
// across five grants, and one explicit grant (...405).
const intentSeed = `
INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
	('58000000-0000-0000-0000-000000000001', 'google-workspace', 'Google', 'g', decode('0102', 'hex'), 'stored', 'standard', 'https://google.example.test', '[]'),
	('58000000-0000-0000-0000-000000000002', 'slack', 'Slack', 's', decode('0102', 'hex'), 'stored', 'standard', 'https://slack.example.test', '[]'),
	('58000000-0000-0000-0000-000000000003', 'zoom', 'Zoom', 'z', decode('0102', 'hex'), 'stored', 'standard', 'https://zoom.example.test', '[]');
INSERT INTO capability_groups (id, canonical_id, name, description) VALUES
	('58000000-0000-0000-0000-000000000100', 'workspace', 'Workspace', 'Workspace');
INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only) VALUES
	('58000000-0000-0000-0000-000000000101', '58000000-0000-0000-0000-000000000100', 0, 'google-calendar-view', 'View events', 'View', true),
	('58000000-0000-0000-0000-000000000102', '58000000-0000-0000-0000-000000000100', 1, 'google-calendar-edit', 'Create and edit events', 'Edit', false),
	('58000000-0000-0000-0000-000000000103', '58000000-0000-0000-0000-000000000100', 2, 'calendar-to-slack', 'Post events to Slack', 'Post', false),
	('58000000-0000-0000-0000-000000000104', '58000000-0000-0000-0000-000000000100', 3, 'zoom-meetings-join', 'Join meetings', 'Join', true);
INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES
	('58000000-0000-0000-0000-000000000101', '58000000-0000-0000-0000-000000000001', 0, '["calendar.readonly"]'),
	('58000000-0000-0000-0000-000000000102', '58000000-0000-0000-0000-000000000001', 0, '["calendar.events"]'),
	('58000000-0000-0000-0000-000000000103', '58000000-0000-0000-0000-000000000001', 0, '["calendar.readonly"]'),
	('58000000-0000-0000-0000-000000000103', '58000000-0000-0000-0000-000000000002', 1, '["chat:write"]'),
	('58000000-0000-0000-0000-000000000104', '58000000-0000-0000-0000-000000000003', 0, '["meeting:read"]');
INSERT INTO permission_sets (id, canonical_id, name, description) VALUES
	('58000000-0000-0000-0000-000000000200', 'google-workspace', 'Google Workspace', 'Calendar'),
	('58000000-0000-0000-0000-000000000201', 'meetings', 'Meetings', 'Zoom');
INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type) VALUES
	('58000000-0000-0000-0000-000000000200', '58000000-0000-0000-0000-000000000101', 0, 'mandatory'),
	('58000000-0000-0000-0000-000000000200', '58000000-0000-0000-0000-000000000102', 1, 'optional'),
	('58000000-0000-0000-0000-000000000200', '58000000-0000-0000-0000-000000000103', 2, 'optional'),
	('58000000-0000-0000-0000-000000000201', '58000000-0000-0000-0000-000000000104', 0, 'optional');
INSERT INTO agents (id, display_name, description, permission_sets, service_requirements) VALUES
	('58000000-0000-0000-0000-000000000301', 'Whole set', 'No list',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","requirement_type":"mandatory"}]', NULL),
	('58000000-0000-0000-0000-000000000302', 'Listed', 'Capability list',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","requirement_type":"mandatory","capabilities":[{"capability_id":"58000000-0000-0000-0000-000000000101","requirement_type":"mandatory"},{"capability_id":"58000000-0000-0000-0000-000000000103","requirement_type":"optional"}]}]', NULL),
	('58000000-0000-0000-0000-000000000303', 'Google only', 'Service requirements',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","requirement_type":"mandatory"}]',
	 '[{"service_id":"58000000-0000-0000-0000-000000000001","requirement_type":"mandatory","required_scopes":[]}]'),
	('58000000-0000-0000-0000-000000000304', 'Meetings', 'Undeclared Google set',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000201","requirement_type":"optional"}]', NULL);
INSERT INTO user_grants (id, principal, agent_id, granted_permission_sets) VALUES
	('58000000-0000-0000-0000-000000000401', 'alice@example.com', '58000000-0000-0000-0000-000000000301',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","intent":"full"}]'),
	('58000000-0000-0000-0000-000000000402', 'alice@example.com', '58000000-0000-0000-0000-000000000302',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","intent":"full"}]'),
	('58000000-0000-0000-0000-000000000403', 'alice@example.com', '58000000-0000-0000-0000-000000000303',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","intent":"full"}]'),
	('58000000-0000-0000-0000-000000000404', 'alice@example.com', '58000000-0000-0000-0000-000000000304',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","intent":"full"},{"permission_set_id":"58000000-0000-0000-0000-000000000201","intent":"full"}]'),
	('58000000-0000-0000-0000-000000000405', 'bob@example.com', '58000000-0000-0000-0000-000000000301',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","granted_capability_ids":["58000000-0000-0000-0000-000000000101"]}]'),
	('58000000-0000-0000-0000-000000000406', 'carol@example.com', '58000000-0000-0000-0000-000000000301',
	 '[{"permission_set_id":"58000000-0000-0000-0000-000000000200","intent":"read_only"}]');
`

const includedServicesView = `SELECT grant_id::text, permission_set_id::text, service_id::text FROM user_grant_included_services ORDER BY 1, 2, 3`

const viewExists = `SELECT to_regclass('user_grant_included_services') IS NOT NULL`

func seedIntents(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	require.NoError(t, f.Up(t, 57))
	require.NoError(t, f.ExecuteSQL(t, intentSeed))
}

func assertViewExists(t *testing.T, f *MigrationTestFramework, exists bool) {
	t.Helper()
	assert.Equal(t, [][]string{{strconv.FormatBool(exists)}}, queryRows(t, f, viewExists))
}

func TestMigration059DropsTheViewAndKeepsGrants(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedIntents(t, f)
	grantsBefore, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)

	require.NoError(t, f.Up(t, 59))

	grantsAfter, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, grantsBefore, grantsAfter, "no grant is rewritten")
	assertViewExists(t, f, false)
}

func TestMigration059DownRefusesIntents(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedIntents(t, f)
	require.NoError(t, f.Up(t, 59))
	grantsBefore, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)

	err = f.Down(t, 58)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "migration 059 down refused: 6 grant entr(y/ies) hold an intent")
	assert.NotContains(t, err.Error(), "alice@example.com", "the refusal names no principal")
	require.NoError(t, f.Force(t, 59))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(59), version)
	assert.False(t, dirty)
	grantsAfter, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, grantsBefore, grantsAfter)
	assertViewExists(t, f, false)
}

func TestMigration059DownUpRoundTrip(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedIntents(t, f)
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM user_grants WHERE id <> '58000000-0000-0000-0000-000000000405'`))
	definition057, err := f.QuerySQL(t, `SELECT pg_get_viewdef('user_grant_included_services')`)
	require.NoError(t, err)
	view057 := queryRows(t, f, includedServicesView)

	require.NoError(t, f.Up(t, 59))
	assertViewExists(t, f, false)
	require.NoError(t, f.Down(t, 58))

	definition, err := f.QuerySQL(t, `SELECT pg_get_viewdef('user_grant_included_services')`)
	require.NoError(t, err)
	assert.Equal(t, definition057, definition, "down restores the 057 view")
	assert.Equal(t, view057, queryRows(t, f, includedServicesView))
	require.NoError(t, f.Up(t, 59))
	assertViewExists(t, f, false)
}
