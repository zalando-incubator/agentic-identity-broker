//go:build integration

package migrations

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

// Journey 2 of specs/20261127-140720-capability-model: ops-tools with mandatory GitHub and
// optional Slack, a grant with GitHub only and a grant with both, plus a set without a
// canonical ID.
const journey2Seed = `
	INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
		('55000000-0000-0000-0000-000000000001', 'github-production', 'GitHub', 'gh', decode('0102', 'hex'), 'stored', 'standard', 'https://github.example.test', '[]'),
		('55000000-0000-0000-0000-000000000002', 'slack', 'Slack', 'sl', decode('0102', 'hex'), 'stored', 'standard', 'https://slack.example.test', '[]'),
		('55000000-0000-0000-0000-000000000003', NULL, 'Jira', 'ji', decode('0102', 'hex'), 'stored', 'standard', 'https://jira.example.test', '[]');
	INSERT INTO permission_sets (id, canonical_id, name, description) VALUES
		('55000000-0000-0000-0000-000000000010', 'ops-tools', 'Ops tools', 'GitHub and Slack'),
		('55000000-0000-0000-0000-000000000011', NULL, 'Tickets', 'Jira');
	INSERT INTO permission_set_service_scopes (permission_set_id, service_id, scopes, requirement_type) VALUES
		('55000000-0000-0000-0000-000000000010', '55000000-0000-0000-0000-000000000001', '["repo:read"]', 'mandatory'),
		('55000000-0000-0000-0000-000000000010', '55000000-0000-0000-0000-000000000002', '["chat:write","channels:read"]', 'optional'),
		('55000000-0000-0000-0000-000000000011', '55000000-0000-0000-0000-000000000003', '[]', 'optional');
	INSERT INTO agents (id, display_name, description, permission_sets) VALUES
		('55000000-0000-0000-0000-000000000020', 'Ops agent', 'Journey 2',
		 '[{"permission_set_id":"55000000-0000-0000-0000-000000000010","requirement_type":"mandatory"}]');
	INSERT INTO user_grants (id, principal, agent_id, granted_permission_sets, created_at, updated_at) VALUES
		('55000000-0000-0000-0000-000000000030', 'alice@example.com', '55000000-0000-0000-0000-000000000020',
		 '[{"permission_set_id":"55000000-0000-0000-0000-000000000010","included_service_ids":["55000000-0000-0000-0000-000000000001"]}]',
		 '2026-11-01 10:00:00', '2026-11-02 11:00:00'),
		('55000000-0000-0000-0000-000000000031', 'bob@example.com', '55000000-0000-0000-0000-000000000020',
		 '[{"permission_set_id":"55000000-0000-0000-0000-000000000010","included_service_ids":["55000000-0000-0000-0000-000000000002","55000000-0000-0000-0000-000000000001"]},{"permission_set_id":"55000000-0000-0000-0000-000000000011","included_service_ids":["55000000-0000-0000-0000-000000000003"]}]',
		 '2026-11-01 10:00:00', '2026-11-03 12:00:00');
`

// Effective scopes per grant and service, computed the way servicescope.Cover unions them
// (scopes of the set for every included service), before and after the upgrade.
const legacyGrantScopes = `
	SELECT jsonb_agg(jsonb_build_object('grant', g.id, 'service', s.service_id, 'scopes', s.scopes) ORDER BY g.id, s.service_id)::text
	FROM user_grants g
	CROSS JOIN LATERAL jsonb_array_elements(g.granted_permission_sets) AS entry
	CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'included_service_ids') AS inc(service_id)
	JOIN permission_set_service_scopes s
	  ON s.permission_set_id = (entry ->> 'permission_set_id')::uuid AND s.service_id = inc.service_id::uuid`

const capabilityGrantScopes = `
	SELECT jsonb_agg(jsonb_build_object('grant', g.id, 'service', css.service_id, 'scopes', css.scopes) ORDER BY g.id, css.service_id)::text
	FROM user_grants g
	CROSS JOIN LATERAL jsonb_array_elements(g.granted_permission_sets) AS entry
	CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
	JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid`

const grantSnapshot = `SELECT jsonb_agg(jsonb_build_object('id', id, 'sets', granted_permission_sets, 'updated_at', updated_at) ORDER BY id)::text FROM user_grants`

const legacyScopeSnapshot = `SELECT jsonb_agg(jsonb_build_object('set', permission_set_id, 'service', service_id, 'scopes', scopes, 'requirement', requirement_type) ORDER BY permission_set_id, service_id)::text FROM permission_set_service_scopes`

func seedJourney2(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	require.NoError(t, f.Up(t, 53))
	require.NoError(t, f.ExecuteSQL(t, journey2Seed))
}

func queryRows(t *testing.T, f *MigrationTestFramework, query string) [][]string {
	t.Helper()
	rows, err := f.db.QueryContext(context.Background(), query)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	require.NoError(t, err)
	var result [][]string
	for rows.Next() {
		values := make([]string, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		require.NoError(t, rows.Scan(pointers...))
		result = append(result, values)
	}
	require.NoError(t, rows.Err())
	return result
}

func TestCapabilityMigrationsConvertsSetsAndGrantsWithoutBroadening(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.capability-grant-scopes")
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	scopesBefore, err := f.QuerySQL(t, legacyGrantScopes)
	require.NoError(t, err)
	updatedBefore, err := f.QuerySQL(t, `SELECT jsonb_agg(updated_at ORDER BY id)::text FROM user_grants`)
	require.NoError(t, err)

	require.NoError(t, f.Up(t, 57))

	groups := queryRows(t, f, `SELECT coalesce(g.canonical_id, ''), g.name, g.description FROM capability_groups g ORDER BY g.name`)
	assert.Equal(t, [][]string{{"ops-tools", "Ops tools", "GitHub and Slack"}, {"", "Tickets", "Jira"}}, groups)

	capabilities := queryRows(t, f, `
		SELECT c.canonical_id, c.name, c.read_only::text, css.scopes::text, psc.requirement_type, psc.position::text
		FROM capabilities c
		JOIN capability_service_scopes css ON css.capability_id = c.id
		JOIN permission_set_capabilities psc ON psc.capability_id = c.id
		ORDER BY c.canonical_id`)
	assert.Equal(t, [][]string{
		{"55000000-0000-0000-0000-000000000011-55000000-0000-0000-0000-000000000003", "Jira", "false", "[]", "optional", "0"},
		{"ops-tools-github-production", "GitHub", "false", `["repo:read"]`, "mandatory", "0"},
		{"ops-tools-slack", "Slack", "false", `["chat:write", "channels:read"]`, "optional", "1"},
	}, evidence.Fact(t, "capabilities", capabilities))

	grantCapabilities := queryRows(t, f, `
		SELECT g.id::text, string_agg(c.canonical_id, ',' ORDER BY cap.ordinality)
		FROM user_grants g
		CROSS JOIN LATERAL jsonb_array_elements(g.granted_permission_sets) AS entry
		CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') WITH ORDINALITY AS cap(capability_id, ordinality)
		JOIN capabilities c ON c.id = cap.capability_id::uuid
		WHERE entry ->> 'permission_set_id' = '55000000-0000-0000-0000-000000000010'
		GROUP BY g.id ORDER BY g.id`)
	assert.Equal(t, [][]string{
		{"55000000-0000-0000-0000-000000000030", "ops-tools-github-production"},
		{"55000000-0000-0000-0000-000000000031", "ops-tools-slack,ops-tools-github-production"},
	}, evidence.Fact(t, "grant_capabilities", grantCapabilities))

	legacyKeys, err := f.QuerySQL(t, `SELECT COUNT(*) FROM user_grants, jsonb_array_elements(granted_permission_sets) e WHERE e ? 'included_service_ids'`)
	require.NoError(t, err)
	assert.Equal(t, "0", evidence.Fact(t, "legacy_grant_entries", legacyKeys))

	updatedAfter, err := f.QuerySQL(t, `SELECT jsonb_agg(updated_at ORDER BY id)::text FROM user_grants`)
	require.NoError(t, err)
	assert.Equal(t, updatedBefore, updatedAfter, "grant updated_at feeds ExchangeResultBinding and must not change")

	scopesAfter, err := f.QuerySQL(t, capabilityGrantScopes)
	require.NoError(t, err)
	assert.JSONEq(t, scopesBefore, scopesAfter, "no grant may gain or lose effective scopes")

	viewRows := queryRows(t, f, `SELECT grant_id::text, service_id::text FROM user_grant_included_services ORDER BY grant_id, service_id`)
	assert.Equal(t, [][]string{
		{"55000000-0000-0000-0000-000000000030", "55000000-0000-0000-0000-000000000001"},
		{"55000000-0000-0000-0000-000000000031", "55000000-0000-0000-0000-000000000001"},
		{"55000000-0000-0000-0000-000000000031", "55000000-0000-0000-0000-000000000002"},
		{"55000000-0000-0000-0000-000000000031", "55000000-0000-0000-0000-000000000003"},
	}, viewRows)

	agents, err := f.QuerySQL(t, `SELECT permission_sets::text FROM agents WHERE id = '55000000-0000-0000-0000-000000000020'`)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"permission_set_id":"55000000-0000-0000-0000-000000000010","requirement_type":"mandatory"}]`, agents)

	exists, err := f.TableExists(t, "permission_set_service_scopes")
	require.NoError(t, err)
	assert.False(t, evidence.Fact(t, "old_table_exists", exists))
}

func TestCapabilityMigrationsGeneratedCanonicalIDsAreValidAndUnique(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 53))
	long := strings.Repeat("l", 125)
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
			('56000000-0000-0000-0000-000000000001', 'c', 'C', 'c', decode('0102', 'hex'), 'stored', 'standard', 'https://c.example.test', '[]'),
			('56000000-0000-0000-0000-000000000002', 'b-c', 'BC', 'bc', decode('0102', 'hex'), 'stored', 'standard', 'https://bc.example.test', '[]'),
			('56000000-0000-0000-0000-000000000003', '`+long+`', 'Long', 'l', decode('0102', 'hex'), 'stored', 'standard', 'https://l.example.test', '[]'),
			('56000000-0000-0000-0000-000000000004', NULL, 'No canonical', 'n', decode('0102', 'hex'), 'stored', 'standard', 'https://n.example.test', '[]');
		INSERT INTO permission_sets (id, canonical_id, name, description) VALUES
			('56000000-0000-0000-0000-000000000010', 'a-b', 'AB', 'collides with a + b-c'),
			('56000000-0000-0000-0000-000000000011', 'a', 'A', 'collides with a-b + c'),
			('56000000-0000-0000-0000-000000000012', 'long-set', 'Long set', 'candidate over 128 characters');
		INSERT INTO permission_set_service_scopes (permission_set_id, service_id, scopes, requirement_type) VALUES
			('56000000-0000-0000-0000-000000000010', '56000000-0000-0000-0000-000000000001', '["x"]', 'optional'),
			('56000000-0000-0000-0000-000000000011', '56000000-0000-0000-0000-000000000002', '["x"]', 'optional'),
			('56000000-0000-0000-0000-000000000012', '56000000-0000-0000-0000-000000000003', '["x"]', 'optional'),
			('56000000-0000-0000-0000-000000000012', '56000000-0000-0000-0000-000000000004', '["x"]', 'optional');
	`))
	require.NoError(t, f.Up(t, 57))

	rows := queryRows(t, f, `
		SELECT psc.permission_set_id::text || '/' || css.service_id::text, c.canonical_id
		FROM capabilities c
		JOIN permission_set_capabilities psc ON psc.capability_id = c.id
		JOIN capability_service_scopes css ON css.capability_id = c.id`)
	generated := map[string]string{}
	for _, row := range rows {
		generated[row[0]] = row[1]
		value := row[1]
		require.NoError(t, storage.ValidateCanonicalID(&value), value)
	}
	md5 := func(set, service string) string {
		value, err := f.QuerySQL(t, `SELECT 'cap-' || md5('`+set+`:`+service+`')`)
		require.NoError(t, err)
		return value
	}
	assert.Equal(t, md5("56000000-0000-0000-0000-000000000010", "56000000-0000-0000-0000-000000000001"), generated["56000000-0000-0000-0000-000000000010/56000000-0000-0000-0000-000000000001"])
	assert.Equal(t, md5("56000000-0000-0000-0000-000000000011", "56000000-0000-0000-0000-000000000002"), generated["56000000-0000-0000-0000-000000000011/56000000-0000-0000-0000-000000000002"])
	assert.Equal(t, md5("56000000-0000-0000-0000-000000000012", "56000000-0000-0000-0000-000000000003"), generated["56000000-0000-0000-0000-000000000012/56000000-0000-0000-0000-000000000003"])
	assert.Equal(t, "long-set-56000000-0000-0000-0000-000000000004", generated["56000000-0000-0000-0000-000000000012/56000000-0000-0000-0000-000000000004"])
	assert.Len(t, generated, 4)
}

func TestCapabilityMigrationsAvoidCanonicalIDsOfAnExistingCatalogue(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 55))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
			('56100000-0000-0000-0000-000000000001', 'svc', 'Svc', 'svc', decode('0102', 'hex'), 'stored', 'standard', 'https://svc.example.test', '[]');
		INSERT INTO capability_groups (id, canonical_id, name, description, created_at, updated_at) VALUES
			('56100000-0000-0000-0000-000000000020', 'ops', 'Existing', 'Created through the Admin API', NOW(), NOW());
		INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, created_at, updated_at) VALUES
			('56100000-0000-0000-0000-000000000021', '56100000-0000-0000-0000-000000000020', 0, 'ops-svc', 'Existing', 'Created through the Admin API', TRUE, NOW(), NOW());
		INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES
			('56100000-0000-0000-0000-000000000021', '56100000-0000-0000-0000-000000000001', 0, '[]');
		INSERT INTO permission_sets (id, canonical_id, name, description) VALUES
			('56100000-0000-0000-0000-000000000010', 'ops', 'Ops', 'shares its canonical ID with an existing group');
		INSERT INTO permission_set_service_scopes (permission_set_id, service_id, scopes, requirement_type) VALUES
			('56100000-0000-0000-0000-000000000010', '56100000-0000-0000-0000-000000000001', '["x"]', 'optional');
	`))
	require.NoError(t, f.Up(t, 56))

	groups := queryRows(t, f, `SELECT name, coalesce(canonical_id, '') FROM capability_groups ORDER BY name`)
	assert.Equal(t, [][]string{{"Existing", "ops"}, {"Ops", ""}}, groups, "the migrated group leaves the taken canonical ID to the existing group")
	migrated, err := f.QuerySQL(t, `SELECT c.canonical_id FROM capabilities c
		JOIN permission_set_capabilities psc ON psc.capability_id = c.id
		WHERE psc.permission_set_id = '56100000-0000-0000-0000-000000000010'`)
	require.NoError(t, err)
	fallback, err := f.QuerySQL(t, `SELECT 'cap-' || md5('56100000-0000-0000-0000-000000000010:56100000-0000-0000-0000-000000000001')`)
	require.NoError(t, err)
	assert.Equal(t, fallback, migrated, "a candidate an existing capability uses falls back to the hash form")
}

func TestCapabilityMigrationsAvoidTakenFallbackIDs(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 55))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
			('56200000-0000-0000-0000-000000000001', 'svc', 'Svc', 'svc', decode('0102', 'hex'), 'stored', 'standard', 'https://svc.example.test', '[]'),
			('56200000-0000-0000-0000-000000000002', md5('56200000-0000-0000-0000-000000000010:56200000-0000-0000-0000-000000000001'), 'Hashed', 'hashed', decode('0102', 'hex'), 'stored', 'standard', 'https://hashed.example.test', '[]');
		INSERT INTO capability_groups (id, canonical_id, name, description, created_at, updated_at) VALUES
			('56200000-0000-0000-0000-000000000020', 'existing', 'Existing', 'Created through the Admin API', NOW(), NOW());
		INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, created_at, updated_at) VALUES
			('56200000-0000-0000-0000-000000000021', '56200000-0000-0000-0000-000000000020', 0, 'ops-svc', 'Ops', 'Created through the Admin API', TRUE, NOW(), NOW()),
			('56200000-0000-0000-0000-000000000022', '56200000-0000-0000-0000-000000000020', 1, 'tools-svc', 'Tools', 'Created through the Admin API', TRUE, NOW(), NOW()),
			('56200000-0000-0000-0000-000000000023', '56200000-0000-0000-0000-000000000020', 2, 'cap-' || md5('56200000-0000-0000-0000-000000000012:56200000-0000-0000-0000-000000000001'), 'Hashed', 'Created through the Admin API', TRUE, NOW(), NOW());
		INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES
			('56200000-0000-0000-0000-000000000021', '56200000-0000-0000-0000-000000000001', 0, '[]'),
			('56200000-0000-0000-0000-000000000022', '56200000-0000-0000-0000-000000000001', 0, '[]'),
			('56200000-0000-0000-0000-000000000023', '56200000-0000-0000-0000-000000000001', 0, '[]');
		INSERT INTO permission_sets (id, canonical_id, name, description) VALUES
			('56200000-0000-0000-0000-000000000010', 'ops', 'Ops', 'its fallback equals the candidate of the cap set'),
			('56200000-0000-0000-0000-000000000011', 'cap', 'Cap', 'its candidate equals the fallback of the ops set'),
			('56200000-0000-0000-0000-000000000012', 'tools', 'Tools', 'an existing capability uses its fallback');
		INSERT INTO permission_set_service_scopes (permission_set_id, service_id, scopes, requirement_type) VALUES
			('56200000-0000-0000-0000-000000000010', '56200000-0000-0000-0000-000000000001', '["x"]', 'optional'),
			('56200000-0000-0000-0000-000000000011', '56200000-0000-0000-0000-000000000002', '["x"]', 'optional'),
			('56200000-0000-0000-0000-000000000012', '56200000-0000-0000-0000-000000000001', '["x"]', 'optional');
	`))
	require.NoError(t, f.Up(t, 56))

	migrated := queryRows(t, f, `SELECT ps.canonical_id, c.canonical_id, 'cap-' || replace(c.id::text, '-', '')
		FROM capabilities c
		JOIN permission_set_capabilities psc ON psc.capability_id = c.id
		JOIN permission_sets ps ON ps.id = psc.permission_set_id
		ORDER BY ps.canonical_id`)
	require.Len(t, migrated, 3)
	hashed, err := f.QuerySQL(t, `SELECT 'cap-' || md5('56200000-0000-0000-0000-000000000010:56200000-0000-0000-0000-000000000001')`)
	require.NoError(t, err)
	assert.Equal(t, []string{"cap", hashed}, migrated[0][:2], "a candidate keeps its value when it is free")
	assert.Equal(t, migrated[1][2], migrated[1][1], "a fallback that another candidate uses gives way to the capability UUID")
	assert.Equal(t, migrated[2][2], migrated[2][1], "a fallback that an existing capability uses gives way to the capability UUID")
	for _, row := range migrated {
		value := row[1]
		assert.NoError(t, storage.ValidateCanonicalID(&value), value)
	}
}

func TestCapabilityMigrationsAbortsOnGrantServiceWithoutDefinition(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.capability-up-blocked")
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO user_grants (id, principal, agent_id, granted_permission_sets) VALUES
			('55000000-0000-0000-0000-000000000032', 'carol@example.com', '55000000-0000-0000-0000-000000000020',
			 '[{"permission_set_id":"55000000-0000-0000-0000-000000000010","included_service_ids":["55000000-0000-0000-0000-000000000003"]}]')`))
	before, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)

	err = f.Up(t, 57)
	require.Error(t, err)
	assert.Contains(t, evidence.Fact(t, "error_message", err.Error()), "revoke those grants")
	assert.NotContains(t, err.Error(), "carol@example.com")

	assertDirtyAt(t, f, 56)
	assertRunbookCheck(t, f, runbook056Unchanged)
	require.NoError(t, f.Force(t, 55))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(55), evidence.Fact(t, "schema_version_after_reset", version), "migration 056 aborts before converting any permission set")
	assert.False(t, dirty)
	after, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	exists, err := f.TableExists(t, "permission_set_capabilities")
	require.NoError(t, err)
	assert.False(t, evidence.Fact(t, "new_table_exists", exists))
	exists, err = f.TableExists(t, "permission_set_service_scopes")
	require.NoError(t, err)
	assert.True(t, evidence.Fact(t, "old_table_exists", exists))
}

func TestCapabilityMigrationsAbortsOnPartlyCoveredGrantService(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	require.NoError(t, f.Up(t, 56))
	// GitHub's capability also needs Slack, so Alice's GitHub-only grant has no capability to hold.
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
		VALUES ((SELECT id FROM capabilities WHERE canonical_id = 'ops-tools-github-production'), '55000000-0000-0000-0000-000000000002', 1, '["chat:write"]')`))
	before, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)

	err = f.Up(t, 57)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "revoke those grants")
	assert.NotContains(t, err.Error(), "alice@example.com")

	assertDirtyAt(t, f, 57)
	assertRunbookCheck(t, f, runbook057Unchanged)
	require.NoError(t, f.Force(t, 56))
	after, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, before, after, "migration 057 aborts before converting any grant")
}

func TestCapabilityMigrationsDownAllowsCapabilitiesTheAgentEntryExcludes(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	require.NoError(t, f.Up(t, 57))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only)
			VALUES ('57100000-0000-0000-0000-000000000002', (SELECT id FROM capability_groups WHERE canonical_id = 'ops-tools'), 9, 'github-admin', 'Admin', 'Admin', false);
		INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
			VALUES ('57100000-0000-0000-0000-000000000002', '55000000-0000-0000-0000-000000000001', 0, '["admin"]');
		INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type)
			VALUES ('55000000-0000-0000-0000-000000000010', '57100000-0000-0000-0000-000000000002', 9, 'optional');
		UPDATE agents SET permission_sets = jsonb_build_array(jsonb_build_object(
			'permission_set_id', '55000000-0000-0000-0000-000000000010', 'requirement_type', 'mandatory',
			'capabilities', jsonb_build_array(
				jsonb_build_object('capability_id', (SELECT id FROM capabilities WHERE canonical_id = 'ops-tools-github-production'), 'requirement_type', 'mandatory'),
				jsonb_build_object('capability_id', (SELECT id FROM capabilities WHERE canonical_id = 'ops-tools-slack'), 'requirement_type', 'optional'))))`))

	require.NoError(t, f.Down(t, 56), "the agent entry excludes the admin capability, so rolling back gains nothing")
}

// upHeldByOldPod runs f.Up to version while another transaction, standing in for an old broker
// pod, holds the locks that hold takes. It returns the migration error, or fails the test when
// the migration still waits after 15 seconds instead of giving up on the lock.
func upHeldByOldPod(t *testing.T, f *MigrationTestFramework, version uint, hold string) error {
	t.Helper()
	oldPod, err := f.db.Begin()
	require.NoError(t, err)
	defer func() { _ = oldPod.Rollback() }()
	_, err = oldPod.Exec(hold)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() { done <- f.Up(t, version) }()
	select {
	case err = <-done:
		return err
	case <-time.After(15 * time.Second):
		require.NoError(t, oldPod.Rollback())
		t.Fatalf("migration %03d waited for the old pod's lock instead of giving up (result after release: %v)", version, <-done)
		return nil
	}
}

// The checks in docs/operations/capability-model-upgrade.md that a failed migration changed
// nothing before the operator forces a version: runbook056Unchanged after 056 up fails, and
// runbook056DownUnchanged after 056 down refuses.
const (
	runbook056Unchanged     = `SELECT to_regclass('permission_set_service_scopes') IS NOT NULL`
	runbook056DownUnchanged = `SELECT to_regclass('permission_set_capabilities') IS NOT NULL`
	runbook057DownUnchanged = `SELECT to_regclass('user_grant_included_services') IS NOT NULL`
)

// runbookDownUnchanged maps a refused down migration to the runbook's check.
var runbookDownUnchanged = map[uint]string{56: runbook056DownUnchanged, 57: runbook057DownUnchanged}

// assertDirtyAt checks the version and dirty flag that a failed migration leaves, as the
// runbook tells the operator to.
func assertDirtyAt(t *testing.T, f *MigrationTestFramework, version uint) {
	t.Helper()
	got, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, version, evidence.Fact(t, "schema_version", got))
	assert.True(t, evidence.Fact(t, "schema_dirty", dirty))
}

func assertRunbookCheck(t *testing.T, f *MigrationTestFramework, query string) {
	t.Helper()
	result, err := f.QuerySQL(t, query)
	require.NoError(t, err)
	assert.Equal(t, "true", result)
}

func TestCapabilityMigration056GivesUpOnOldPodLock(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	require.NoError(t, f.Up(t, 55))

	err := upHeldByOldPod(t, f, 56, `SELECT 1 FROM permission_set_service_scopes LIMIT 1`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lock timeout")

	// The upgrade runbook's recovery: the version is dirty, a plain retry fails, and the
	// runbook's check confirms that 056 changed nothing before the operator forces 55.
	assertDirtyAt(t, f, 56)
	require.ErrorContains(t, f.Up(t, 56), "Dirty database version 56")
	assertRunbookCheck(t, f, runbook056Unchanged)
	exists, err := f.TableExists(t, "permission_set_capabilities")
	require.NoError(t, err)
	assert.False(t, exists, "migration 056 changes nothing when it gives up")

	require.NoError(t, f.Force(t, 55))
	require.NoError(t, f.Up(t, 56))
	exists, err = f.TableExists(t, "permission_set_service_scopes")
	require.NoError(t, err)
	assert.False(t, exists)
}

// runbook057Unchanged is the check in docs/operations/capability-model-upgrade.md that 057
// changed nothing before the operator forces version 56.
const runbook057Unchanged = `SELECT to_regclass('user_grant_included_services') IS NULL`

func TestCapabilityMigration057GivesUpOnOldPodLock(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	require.NoError(t, f.Up(t, 56))
	before, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)

	err = upHeldByOldPod(t, f, 57, `SELECT id FROM user_grants WHERE id = '55000000-0000-0000-0000-000000000030' FOR UPDATE`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "lock timeout")

	assertDirtyAt(t, f, 57)
	require.ErrorContains(t, f.Up(t, 57), "Dirty database version 57")
	assertRunbookCheck(t, f, runbook057Unchanged)
	after, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.Equal(t, before, after, "migration 057 changes nothing when it gives up")

	require.NoError(t, f.Force(t, 56))
	require.NoError(t, f.Up(t, 57))
}

// TestCapabilityMigration057ViewLetsPrincipalFilterPushDown checks that the planner inlines
// user_grant_included_services, so a lookup by principal reads only that principal's grants.
// A view that PostgreSQL must materialise shows up as a Subquery Scan over every grant.
func TestCapabilityMigration057ViewLetsPrincipalFilterPushDown(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	require.NoError(t, f.Up(t, 57))

	plan, err := f.QuerySQL(t, `EXPLAIN (FORMAT JSON)
		SELECT ugis.service_id FROM user_grants ug
		JOIN user_grant_included_services ugis ON ugis.grant_id = ug.id
		WHERE ug.principal = 'alice@example.com'`)
	require.NoError(t, err)
	assert.NotContains(t, plan, `"Subquery Scan"`, plan)
	assert.NotContains(t, plan, `"Unique"`, plan)
	assert.NotContains(t, plan, `"Aggregate"`, plan)

	rows := queryRows(t, f, `SELECT DISTINCT ugis.service_id::text FROM user_grants ug
		JOIN user_grant_included_services ugis ON ugis.grant_id = ug.id
		WHERE ug.principal = 'bob@example.com' ORDER BY 1`)
	assert.Equal(t, [][]string{{"55000000-0000-0000-0000-000000000001"}, {"55000000-0000-0000-0000-000000000002"}, {"55000000-0000-0000-0000-000000000003"}}, rows)
}

func TestCapabilityMigrationsDownRestoresPreUpgradeShape(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	seedJourney2(t, f)
	scopesBefore, err := f.QuerySQL(t, legacyScopeSnapshot)
	require.NoError(t, err)
	grantsBefore, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)

	require.NoError(t, f.Up(t, 57))
	canonicalSnapshot := `SELECT jsonb_agg(jsonb_build_object('set', psc.permission_set_id, 'canonical', c.canonical_id) ORDER BY c.canonical_id)::text
		FROM capabilities c JOIN permission_set_capabilities psc ON psc.capability_id = c.id`
	firstUp, err := f.QuerySQL(t, canonicalSnapshot)
	require.NoError(t, err)

	require.NoError(t, f.Down(t, 53))
	scopesAfter, err := f.QuerySQL(t, legacyScopeSnapshot)
	require.NoError(t, err)
	assert.JSONEq(t, scopesBefore, scopesAfter)
	grantsAfter, err := f.QuerySQL(t, grantSnapshot)
	require.NoError(t, err)
	assert.JSONEq(t, grantsBefore, grantsAfter)
	for _, table := range []string{"capability_groups", "capabilities", "capability_service_scopes", "permission_set_capabilities"} {
		exists, err := f.TableExists(t, table)
		require.NoError(t, err)
		assert.False(t, exists, table)
	}

	require.NoError(t, f.Up(t, 57))
	secondUp, err := f.QuerySQL(t, canonicalSnapshot)
	require.NoError(t, err)
	assert.JSONEq(t, firstUp, secondUp)
}

func TestCapabilityMigrationsDownRefusesUnrepresentableData(t *testing.T) {
	const service = `INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
		('57000000-0000-0000-0000-000000000001', 'extra', 'Extra', 'ex', decode('0102', 'hex'), 'stored', 'standard', 'https://extra.example.test', '[]');`
	const opsSet = `'55000000-0000-0000-0000-000000000010'`
	githubCapability := `(SELECT id FROM capabilities WHERE canonical_id = 'ops-tools-github-production')`
	slackCapability := `(SELECT id FROM capabilities WHERE canonical_id = 'ops-tools-slack')`
	groupID := `(SELECT id FROM capability_groups WHERE canonical_id = 'ops-tools')`
	tests := []struct {
		name    string
		mutate  string
		message string
		refused uint
	}{
		{"capability with two services", service + `INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES (` + githubCapability + `, '57000000-0000-0000-0000-000000000001', 1, '["x"]')`, "more or fewer than one service", 56},
		{"capability in two sets", `INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type) VALUES ('55000000-0000-0000-0000-000000000011', ` + githubCapability + `, 5, 'optional')`, "other than one", 56},
		{"two capabilities for one service in a set", `
			INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only) VALUES ('57000000-0000-0000-0000-000000000002', ` + groupID + `, 9, 'github-admin', 'Admin', 'Admin', false);
			INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES ('57000000-0000-0000-0000-000000000002', '55000000-0000-0000-0000-000000000001', 0, '["admin"]');
			INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type) VALUES (` + opsSet + `, '57000000-0000-0000-0000-000000000002', 9, 'optional')`, "would be gained by rolling back", 57},
		{"agent entry with capabilities", `UPDATE agents SET permission_sets = jsonb_build_array(jsonb_build_object('permission_set_id', '55000000-0000-0000-0000-000000000010', 'requirement_type', 'mandatory', 'capabilities', jsonb_build_array(jsonb_build_object('capability_id', ` + githubCapability + `, 'requirement_type', 'mandatory'))))`, "list capabilities", 56},
		{"set without capabilities", `
			INSERT INTO permission_sets (id, canonical_id, name, description) VALUES ('57000000-0000-0000-0000-000000000010', 'empty', 'Empty', 'No entries')`, "no capability entries", 56},
		{"grant capability outside its set", `
			DELETE FROM permission_set_capabilities WHERE capability_id = ` + slackCapability + `;
			INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type) VALUES ('55000000-0000-0000-0000-000000000011', ` + slackCapability + `, 7, 'optional')`, "missing from their permission set", 57},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evidence.ForTest(t, "storage-and-encryption.migrations.capability-down-refused")
			f := NewMigrationTestFramework(t)
			defer f.Cleanup(t)
			seedJourney2(t, f)
			require.NoError(t, f.Up(t, 57))
			require.NoError(t, f.ExecuteSQL(t, tt.mutate))
			// A grant guard refuses 057 down; a permission-set guard refuses 056 down after 057
			// down has restored the grants.
			refused := tt.refused
			if refused == 56 {
				require.NoError(t, f.Down(t, 56))
			}
			before, err := f.QuerySQL(t, grantSnapshot)
			require.NoError(t, err)

			err = f.Down(t, refused-1)
			require.Error(t, err)
			assert.Contains(t, evidence.Fact(t, "error_message", err.Error()), tt.message)

			// The refused down migration leaves the version below it dirty.
			assertDirtyAt(t, f, refused-1)
			assertRunbookCheck(t, f, runbookDownUnchanged[refused])
			require.NoError(t, f.Force(t, refused))
			after, err := f.QuerySQL(t, grantSnapshot)
			require.NoError(t, err)
			assert.Equal(t, before, after)
			exists, err := f.TableExists(t, "capabilities")
			require.NoError(t, err)
			assert.True(t, evidence.Fact(t, "capabilities_table_exists", exists))
			exists, err = f.TableExists(t, "permission_set_service_scopes")
			require.NoError(t, err)
			assert.False(t, exists)
		})
	}
}
