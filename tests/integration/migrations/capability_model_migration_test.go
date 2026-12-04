//go:build integration

package migrations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var capabilityCatalogueTables = []string{"capability_groups", "capabilities", "capability_service_scopes"}

func TestCapabilityMigrationsCatalogueUpAndDown(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 53))

	require.NoError(t, f.Up(t, 55))
	for _, table := range capabilityCatalogueTables {
		exists, err := f.TableExists(t, table)
		require.NoError(t, err)
		assert.True(t, exists, table)
	}
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes) VALUES
			('55000000-0000-0000-0000-000000000001', 'github-production', 'GitHub', 'gh', decode('0102', 'hex'), 'stored', 'standard', 'https://github.example.test', '[]');
		INSERT INTO capability_groups (id, canonical_id, name, description) VALUES
			('55000000-0000-0000-0000-000000000040', 'repositories', 'Repositories', 'Repository access');
		INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only) VALUES
			('55000000-0000-0000-0000-000000000041', '55000000-0000-0000-0000-000000000040', 0, 'repo-read', 'Read', 'Read repositories', true);
		INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES
			('55000000-0000-0000-0000-000000000041', '55000000-0000-0000-0000-000000000001', 0, '["repo:read"]')`))

	err := f.ExecuteSQL(t, `DELETE FROM thirdparty_oauth2_services WHERE id = '55000000-0000-0000-0000-000000000001'`)
	require.Error(t, err, "a service that a capability needs cannot be deleted")
	err = f.ExecuteSQL(t, `INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only) VALUES
		('55000000-0000-0000-0000-000000000042', '55000000-0000-0000-0000-000000000040', 1, 'repo-read', 'Again', 'Duplicate', true)`)
	require.Error(t, err, "capability canonical IDs are unique")

	require.NoError(t, f.Down(t, 53))
	for _, table := range capabilityCatalogueTables {
		exists, err := f.TableExists(t, table)
		require.NoError(t, err)
		assert.False(t, exists, table)
	}
}
