//go:build integration

package migrations

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// intentSeed (migration 057 schema) holds four capabilities in two sets and Full intent
// grants for: an agent entry without a capability list, one with a list, an agent whose
// service requirements exclude one capability's service, and an agent that no longer declares
// the set. Grant ...405 is explicit and grant ...406 holds Read-only intent.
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

// usCapabilityAddition adds Join meetings (Zoom) to Google Workspace, which the agent entry of
// ...301 does not narrow with a capability list (US5.5).
const usCapabilityAddition = `
	INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type) VALUES
		('58000000-0000-0000-0000-000000000200', '58000000-0000-0000-0000-000000000104', 3, 'optional')`

const includedServicesView = `SELECT grant_id::text, permission_set_id::text, service_id::text FROM user_grant_included_services ORDER BY 1, 2, 3`

func seedIntents(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	require.NoError(t, f.Up(t, 57))
	require.NoError(t, f.ExecuteSQL(t, intentSeed))
}

// goIncludedServices computes the view rows with the Go rule from the rows the database holds.
func goIncludedServices(t *testing.T, f *MigrationTestFramework) [][]string {
	t.Helper()
	agents := map[string]*storage.Agent{}
	for _, row := range queryRows(t, f, `SELECT id::text, COALESCE(permission_sets, '[]'::jsonb)::text, COALESCE(service_requirements, '[]'::jsonb)::text FROM agents`) {
		agent := &storage.Agent{}
		require.NoError(t, json.Unmarshal([]byte(row[1]), &agent.PermissionSets))
		require.NoError(t, json.Unmarshal([]byte(row[2]), &agent.ServiceRequirements))
		agents[row[0]] = agent
	}

	sets := map[id.PermissionSetID]*storage.PermissionSet{}
	for _, row := range queryRows(t, f, `SELECT permission_set_id::text, capability_id::text, requirement_type FROM permission_set_capabilities ORDER BY permission_set_id, position`) {
		setID := id.MustParsePermissionSetID(row[0])
		if sets[setID] == nil {
			sets[setID] = &storage.PermissionSet{ID: setID}
		}
		sets[setID].Capabilities = append(sets[setID].Capabilities, storage.CapabilityEntry{
			CapabilityID: id.MustParseCapabilityID(row[1]), RequirementType: storage.RequirementType(row[2])})
	}

	byCapability := map[id.CapabilityID]*storage.Capability{}
	readOnly := map[string]bool{}
	for _, row := range queryRows(t, f, `SELECT id::text, read_only::text FROM capabilities`) {
		readOnly[row[0]] = row[1] == "true"
	}
	for _, row := range queryRows(t, f, `SELECT capability_id::text, service_id::text FROM capability_service_scopes ORDER BY capability_id, position`) {
		capabilityID := id.MustParseCapabilityID(row[0])
		if byCapability[capabilityID] == nil {
			byCapability[capabilityID] = &storage.Capability{ID: capabilityID, ReadOnly: readOnly[row[0]]}
		}
		byCapability[capabilityID].ServiceScopes = append(byCapability[capabilityID].ServiceScopes,
			storage.CapabilityServiceScope{ServiceID: id.MustParseServiceID(row[1])})
	}
	defs := capability.Definitions{}
	for capabilityID, definition := range byCapability {
		defs[capabilityID] = *definition
	}

	var rows [][]string
	for _, row := range queryRows(t, f, `SELECT id::text, agent_id::text, granted_permission_sets::text FROM user_grants`) {
		var entries []storage.GrantedPermissionSetEntry
		require.NoError(t, json.Unmarshal([]byte(row[2]), &entries))
		seen := map[[2]string]bool{}
		for _, entry := range servicescope.NewResolvedGrant(agents[row[1]], entries, sets, defs).Entries() {
			for _, serviceID := range capability.IncludedServices(entry.GrantedCapabilityIDs, defs) {
				key := [2]string{entry.PermissionSetID.String(), serviceID.String()}
				if !seen[key] {
					seen[key] = true
					rows = append(rows, []string{row[0], key[0], key[1]})
				}
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		for k := range rows[i] {
			if rows[i][k] != rows[j][k] {
				return rows[i][k] < rows[j][k]
			}
		}
		return false
	})
	return rows
}

func TestMigration058KeepsExplicitGrants(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 57))
	require.NoError(t, f.ExecuteSQL(t, intentSeed))
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM user_grants WHERE id <> '58000000-0000-0000-0000-000000000405'`))
	grantsBefore, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	viewBefore := queryRows(t, f, includedServicesView)

	require.NoError(t, f.Up(t, 58))

	grantsAfter, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, grantsBefore, grantsAfter, "no grant is rewritten")
	assert.Equal(t, viewBefore, queryRows(t, f, includedServicesView))
}

func TestMigration058ViewResolvesIntents(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedIntents(t, f)
	require.NoError(t, f.Up(t, 58))

	view := queryRows(t, f, includedServicesView)
	assert.Equal(t, [][]string{
		{"58000000-0000-0000-0000-000000000401", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000001"},
		{"58000000-0000-0000-0000-000000000401", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000002"},
		{"58000000-0000-0000-0000-000000000402", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000001"},
		{"58000000-0000-0000-0000-000000000402", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000002"},
		{"58000000-0000-0000-0000-000000000403", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000001"},
		{"58000000-0000-0000-0000-000000000404", "58000000-0000-0000-0000-000000000201", "58000000-0000-0000-0000-000000000003"},
		{"58000000-0000-0000-0000-000000000405", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000001"},
		{"58000000-0000-0000-0000-000000000406", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000001"},
	}, view)
	assert.Equal(t, goIncludedServices(t, f), view, "the view and servicescope.ResolveGrant agree")

	require.NoError(t, f.ExecuteSQL(t, usCapabilityAddition))
	widened := queryRows(t, f, includedServicesView)
	assert.Contains(t, widened, []string{"58000000-0000-0000-0000-000000000401", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000003"},
		"a Full grant widens when a capability is added to a set its agent entry does not list")
	assert.NotContains(t, widened, []string{"58000000-0000-0000-0000-000000000405", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000003"},
		"an explicit grant does not widen")
	assert.Contains(t, widened, []string{"58000000-0000-0000-0000-000000000406", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000003"},
		"a Read-only grant widens to an added read-only capability")
	assert.NotContains(t, widened, []string{"58000000-0000-0000-0000-000000000406", "58000000-0000-0000-0000-000000000200", "58000000-0000-0000-0000-000000000002"},
		"a Read-only grant never resolves to a write capability")
	assert.Equal(t, goIncludedServices(t, f), widened)
}

func TestMigration058DownRefusesIntents(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedIntents(t, f)
	require.NoError(t, f.Up(t, 58))
	grantsBefore, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	viewBefore := queryRows(t, f, includedServicesView)

	err = f.Down(t, 57)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "migration 058 down refused: 6 grant entr(y/ies) hold an intent")
	assert.NotContains(t, err.Error(), "alice@example.com", "the refusal names no principal")
	require.NoError(t, f.Force(t, 58))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(58), version)
	assert.False(t, dirty)
	grantsAfter, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, grantsBefore, grantsAfter)
	assert.Equal(t, viewBefore, queryRows(t, f, includedServicesView), "the refused down leaves the 058 view in place")
}

func TestMigration058DownUpRoundTrip(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedIntents(t, f)
	require.NoError(t, f.ExecuteSQL(t, `DELETE FROM user_grants WHERE id <> '58000000-0000-0000-0000-000000000405'`))
	require.NoError(t, f.Up(t, 58))
	definition058, err := f.QuerySQL(t, `SELECT pg_get_viewdef('user_grant_included_services')`)
	require.NoError(t, err)
	view058 := queryRows(t, f, includedServicesView)

	require.NoError(t, f.Down(t, 57))
	assert.Equal(t, view058, queryRows(t, f, includedServicesView))
	require.NoError(t, f.Up(t, 58))

	definition, err := f.QuerySQL(t, `SELECT pg_get_viewdef('user_grant_included_services')`)
	require.NoError(t, err)
	assert.Equal(t, definition058, definition)
	assert.Equal(t, view058, queryRows(t, f, includedServicesView))
}
