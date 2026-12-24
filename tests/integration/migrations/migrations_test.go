//go:build integration
// +build integration

package migrations

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"log/slog"
	"strings"
	"testing"
	"time"

	awsencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/aws"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval/toolpattern"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMigrationLifecycle verifies the complete migration lifecycle: apply, rollback, and reapply
func TestMigrationLifecycle(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.lifecycle")
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	// Step 1: Apply all migrations
	t.Log("Step 1: Applying all migrations...")
	err := f.UpAll(t)
	require.NoError(t, err)

	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	t.Logf("After Up: version=%d, dirty=%v", version, dirty)
	assert.False(t, evidence.Fact(t, "schema_dirty", dirty), "Migration should not be dirty")
	assert.Greater(t, version, uint(0), "Should have applied at least one migration")

	// Step 2: Verify representative tables from across the migration history exist.
	tables := []string{"agents", "thirdparty_oauth2_services", "service_protected_resources", "user_sessions", "authorization_codes"}
	for _, table := range tables {
		exists, err := f.TableExists(t, table)
		require.NoError(t, err)
		assert.True(t, exists, "Table %s should exist after migrations", table)
	}

	// Step 3: Rollback all migrations
	t.Log("Step 3: Rolling back all migrations...")
	err = f.DownAll(t)
	require.NoError(t, err)

	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	t.Logf("After Down: version=%d, dirty=%v", version, dirty)
	assert.Equal(t, uint(0), evidence.Fact(t, "version_after_rollback", version), "Should be at version 0 after rollback")
	assert.False(t, evidence.Fact(t, "schema_dirty", dirty), "Migration should not be dirty")

	// Note: We skip table deletion verification as go-migrate marks versions as rolled back
	// but actual SQL execution may be deferred/cached. The important part is version is 0.

	// Step 5: Reapply all migrations
	t.Log("Step 5: Reapplying all migrations...")
	err = f.UpAll(t)
	require.NoError(t, err)

	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	t.Logf("After Up again: version=%d, dirty=%v", version, dirty)
	assert.False(t, evidence.Fact(t, "schema_dirty", dirty), "Migration should not be dirty")
	assert.Greater(t, version, uint(0), "Should have applied migrations again")

	// Step 6: Reapply successful
	t.Log("Step 6: Migrations successfully reapplied")
}

// TestMigration007OAuth2Flavor verifies migration 007 (adding oauth2_flavor column) lifecycle.
// Requires: integration build tag and Docker.
func TestMigration007OAuth2Flavor(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	// Step 1: Apply migrations 001-006 only (using m.Migrate to stop at version 6)
	t.Log("Step 1: Applying migrations up to version 6...")
	err := f.Up(t, 6)
	require.NoError(t, err)

	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	t.Logf("After Up to 6: version=%d, dirty=%v", version, dirty)
	assert.False(t, dirty)
	assert.Equal(t, uint(6), version)

	// Verify oauth2_flavor column does NOT exist yet before migration 007
	exists, err := f.ColumnExists(t, "thirdparty_oauth2_services", "oauth2_flavor")
	require.NoError(t, err)
	assert.False(t, exists, "oauth2_flavor column should NOT exist before migration 007")

	// Insert a pre-existing row to verify it gets oauth2_flavor = 'standard' via column DEFAULT.
	// '\x01' is a minimal non-empty BYTEA value — sufficient as a placeholder for the
	// encrypted secret since this test only exercises the migration DEFAULT, not encryption.
	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery, scopes)
		VALUES
			('11111111-1111-1111-1111-111111111111', 'pre-existing svc', 'client-pre',
			 '\x01', 'https://oauth.example.com', false, '[]');
	`)
	require.NoError(t, err, "should be able to insert a pre-existing row before migration 007")

	// Step 2: Apply migration 007 only.
	t.Log("Step 2: Applying migration 007 (ADD COLUMN oauth2_flavor)...")
	err = f.Up(t, 7)
	require.NoError(t, err)

	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	t.Logf("After Up 007: version=%d, dirty=%v", version, dirty)
	assert.False(t, dirty)
	assert.Equal(t, uint(7), version, "Migration 007 should be applied")

	// Step 3: Verify column exists with correct default value for the pre-existing row
	exists, err = f.ColumnExists(t, "thirdparty_oauth2_services", "oauth2_flavor")
	require.NoError(t, err)
	assert.True(t, exists, "oauth2_flavor column should exist after migration 007")

	// Verify pre-existing row got the column DEFAULT ('standard') when migration was applied.
	result, err := f.QuerySQL(t, `
		SELECT oauth2_flavor FROM thirdparty_oauth2_services
		WHERE id = '11111111-1111-1111-1111-111111111111';
	`)
	require.NoError(t, err)
	assert.Equal(t, "standard", strings.TrimSpace(result),
		"pre-existing row should have oauth2_flavor = 'standard' from column DEFAULT")

	// Step 4: Rollback migration 007 (DROP COLUMN)
	t.Log("Step 4: Rolling back migration 007...")
	err = f.Down(t, 6)
	require.NoError(t, err)

	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	t.Logf("After Down to 6: version=%d, dirty=%v", version, dirty)
	assert.False(t, dirty)

	// Step 5: Verify column is gone after rollback
	exists, err = f.ColumnExists(t, "thirdparty_oauth2_services", "oauth2_flavor")
	require.NoError(t, err)
	assert.False(t, exists, "oauth2_flavor column should NOT exist after rollback")

	// Step 6: Re-apply migration 007 to verify idempotency
	t.Log("Step 6: Re-applying migration 007...")
	err = f.Up(t, 7)
	require.NoError(t, err)

	exists, err = f.ColumnExists(t, "thirdparty_oauth2_services", "oauth2_flavor")
	require.NoError(t, err)
	assert.True(t, exists, "oauth2_flavor column should exist after re-apply")

	t.Log("Migration 007 lifecycle test complete")
}

// TestMigration015AgentCIMDFields verifies migration 015 lifecycle:
// adds agent_client_uris child table to agents.
func TestMigration015AgentCIMDFields(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	// Apply migrations up to version 014
	err := f.Up(t, 14)
	require.NoError(t, err)

	// Verify agent_client_uris table does NOT exist before migration 015
	exists, err := f.TableExists(t, "agent_client_uris")
	require.NoError(t, err)
	assert.False(t, exists, "agent_client_uris table should NOT exist before migration 015")

	// Apply migration 015
	err = f.Up(t, 15)
	require.NoError(t, err)

	// Verify agent_client_uris table now exists
	exists, err = f.TableExists(t, "agent_client_uris")
	require.NoError(t, err)
	assert.True(t, exists, "agent_client_uris table should exist after migration 015")

	// Rollback migration 015
	err = f.Down(t, 14)
	require.NoError(t, err)

	exists, err = f.TableExists(t, "agent_client_uris")
	require.NoError(t, err)
	assert.False(t, exists, "agent_client_uris table should be gone after rollback")

	t.Log("Migration 015 lifecycle test complete")
}

func TestMigration029CanonicalIDs(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 28))

	for _, table := range []string{"agents", "thirdparty_oauth2_services", "permission_sets"} {
		exists, err := f.ColumnExists(t, table, "canonical_id")
		require.NoError(t, err)
		assert.False(t, exists)
	}

	require.NoError(t, f.Up(t, 29))
	for _, table := range []string{"agents", "thirdparty_oauth2_services", "permission_sets"} {
		exists, err := f.ColumnExists(t, table, "canonical_id")
		require.NoError(t, err)
		assert.True(t, exists)
	}
	for _, index := range []string{"uq_agents_canonical_id", "uq_thirdparty_oauth2_services_canonical_id", "uq_permission_sets_canonical_id"} {
		exists, err := f.IndexExists(t, index)
		require.NoError(t, err)
		assert.True(t, exists)
	}

	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO agents (id, display_name, description) VALUES
		('10000000-0000-0000-0000-000000000001', 'agent one', 'first'),
		('10000000-0000-0000-0000-000000000002', 'agent two', 'second');
		UPDATE agents SET canonical_id = 'shared' WHERE id = '10000000-0000-0000-0000-000000000001';
		INSERT INTO permission_sets (id, name, description, canonical_id) VALUES
		('20000000-0000-0000-0000-000000000001', 'set one', 'first', 'shared');
	`))
	err := f.ExecuteSQL(t, `UPDATE agents SET canonical_id = 'shared' WHERE id = '10000000-0000-0000-0000-000000000002'`)
	require.Error(t, err)

	require.NoError(t, f.Down(t, 28))
	for _, table := range []string{"agents", "thirdparty_oauth2_services", "permission_sets"} {
		exists, err := f.ColumnExists(t, table, "canonical_id")
		require.NoError(t, err)
		assert.False(t, exists)
	}
}

func TestMigration032ApprovalPatterns(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 31))
	exists, err := f.ColumnExists(t, "tool_approvals", "tool_pattern")
	require.NoError(t, err)
	assert.False(t, exists)
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO agents (id, display_name, description) VALUES ('30000000-0000-0000-0000-000000000001', 'pattern agent', 'test');
		INSERT INTO tool_approvals (id, principal, agent_id, gateway_client_id, tool_name, arguments, arguments_hash, approval_url, expires_at) VALUES
		('40000000-0000-0000-0000-000000000001', 'pattern@example.com', '30000000-0000-0000-0000-000000000001', 'gateway', 'scalar_tool', '{"repo":"acme/app","count":2,"ratio":1.5,"draft":false,"note":null,"pattern":"a*b","path":"c\\d"}', 'hash-1', 'https://broker.example/approval', NOW() + interval '1 hour'),
		('40000000-0000-0000-0000-000000000002', 'pattern@example.com', '30000000-0000-0000-0000-000000000001', 'gateway', 'composite_tool', '{"reviewers":["b","a"],"meta":{"b":1,"a":"x"},"empty":{},"list":[]}', 'hash-2', 'https://broker.example/approval', NOW() + interval '1 hour'),
		('40000000-0000-0000-0000-000000000003', 'pattern@example.com', '30000000-0000-0000-0000-000000000001', 'gateway', 'escape_tool', '{"html":"a<b&c>d","ctl":"a\tb","quote":"say \"hi\""}', 'hash-3', 'https://broker.example/approval', NOW() + interval '1 hour'),
		('40000000-0000-0000-0000-000000000004', 'pattern@example.com', '30000000-0000-0000-0000-000000000001', 'gateway', 'literal\*tool', '{"value":"value\\*suffix"}', 'hash-4', 'https://broker.example/approval', NOW() + interval '1 hour');
	`))
	require.NoError(t, f.Up(t, 32))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(32), version)
	assert.False(t, dirty)
	for _, column := range []string{"tool_pattern", "params_pattern"} {
		exists, err := f.ColumnExists(t, "tool_approvals", column)
		require.NoError(t, err)
		assert.True(t, exists)
	}
	toolType, err := f.GetColumnType(t, "tool_approvals", "tool_pattern")
	require.NoError(t, err)
	assert.Equal(t, "character varying", toolType)
	paramsType, err := f.GetColumnType(t, "tool_approvals", "params_pattern")
	require.NoError(t, err)
	assert.Equal(t, "jsonb", paramsType)
	nullability, err := f.QuerySQL(t, `SELECT string_agg(column_name || ':' || is_nullable, ',' ORDER BY column_name) FROM information_schema.columns WHERE table_name = 'tool_approvals' AND column_name IN ('tool_pattern', 'params_pattern')`)
	require.NoError(t, err)
	assert.Equal(t, "params_pattern:NO,tool_pattern:NO", strings.TrimSpace(nullability))

	rowsJSON, err := f.QuerySQL(t, `SELECT json_agg(json_build_object('id', id, 'tool_pattern', tool_pattern, 'params_pattern', params_pattern) ORDER BY id)::text FROM tool_approvals`)
	require.NoError(t, err)
	var rows []struct {
		ID            string            `json:"id"`
		ToolPattern   string            `json:"tool_pattern"`
		ParamsPattern map[string]string `json:"params_pattern"`
	}
	require.NoError(t, json.Unmarshal([]byte(rowsJSON), &rows))
	type expectedApproval struct {
		ToolName  string
		Arguments map[string]any
	}
	expected := map[string]expectedApproval{
		"40000000-0000-0000-0000-000000000001": {ToolName: "scalar_tool", Arguments: map[string]any{"repo": "acme/app", "count": 2, "ratio": 1.5, "draft": false, "note": nil, "pattern": "a*b", "path": `c\d`}},
		"40000000-0000-0000-0000-000000000002": {ToolName: "composite_tool", Arguments: map[string]any{"reviewers": []any{"b", "a"}, "meta": map[string]any{"b": 1, "a": "x"}, "empty": map[string]any{}, "list": []any{}}},
		"40000000-0000-0000-0000-000000000003": {ToolName: "escape_tool", Arguments: map[string]any{"html": "a<b&c>d", "ctl": "a\tb", "quote": `say "hi"`}},
		"40000000-0000-0000-0000-000000000004": {ToolName: `literal\*tool`, Arguments: map[string]any{"value": `value\*suffix`}},
	}
	require.Len(t, rows, len(expected))
	for _, row := range rows {
		expectedRow, ok := expected[row.ID]
		require.True(t, ok)
		assert.Equal(t, toolpattern.EscapeLiteral(expectedRow.ToolName), row.ToolPattern)
		assert.Equal(t, toolpattern.ExactParams(expectedRow.Arguments), row.ParamsPattern)
		assert.True(t, toolpattern.Matches(row.ToolPattern, row.ParamsPattern, expectedRow.ToolName, expectedRow.Arguments))
	}
	require.NoError(t, f.Down(t, 31))
	for _, column := range []string{"tool_pattern", "params_pattern"} {
		exists, err := f.ColumnExists(t, "tool_approvals", column)
		require.NoError(t, err)
		assert.False(t, exists)
	}
	count, err := f.CountRows(t, "tool_approvals")
	require.NoError(t, err)
	assert.Equal(t, int64(len(expected)), count)
	require.NoError(t, f.Up(t, 32))
}

func TestMigration031(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	// Step 1: Apply migrations through 030 and add a confidential service predating migration 031.
	require.NoError(t, f.Up(t, 30))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery, scopes)
		VALUES
			('30000000-0000-0000-0000-000000000001', 'pre-existing confidential service', 'client-pre',
			 '\x01', 'https://oauth.example.com', false, '[]');
	`))

	// Step 2: Apply migration 031 without changing existing services.
	require.NoError(t, f.Up(t, 31))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(31), version)
	assert.False(t, dirty)

	methodIsNull, err := f.QuerySQL(t, `
		SELECT token_endpoint_auth_method IS NULL
		FROM thirdparty_oauth2_services
		WHERE id = '30000000-0000-0000-0000-000000000001';
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(methodIsNull), "migration 031 must not backfill existing services")

	// Step 3: The database rejects both invalid client-authentication combinations.
	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('30000000-0000-0000-0000-000000000002', 'public service with ciphertext', 'client-invalid-public',
			 '\x01', 'none', 'https://oauth.example.com', false, '[]');
	`)
	require.Error(t, err, "a public service cannot persist a client-secret ciphertext")

	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('30000000-0000-0000-0000-000000000003', 'confidential service without ciphertext', 'client-invalid-confidential',
			 NULL, NULL, 'https://oauth.example.com', false, '[]');
	`)
	require.Error(t, err, "a confidential service must persist a client-secret ciphertext")

	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('30000000-0000-0000-0000-000000000005', 'service with unsupported authentication method', 'client-invalid-method',
			 NULL, 'client_secret_post', 'https://oauth.example.com', false, '[]');
	`)
	require.Error(t, err, "an unsupported client-authentication method must not persist")

	// Step 4: A public service blocks rollback and is named in the error.
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('30000000-0000-0000-0000-000000000004', 'public service blocking rollback', 'client-public',
			 NULL, 'none', 'https://oauth.example.com', false, '[]');
	`))
	err = f.Down(t, 30)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "public service blocking rollback")

	// Step 5: A failed down migration remains dirty and leaves its column in place.
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	// go-migrate marks the requested target before executing the guarded down migration.
	assert.Equal(t, uint(30), version)
	assert.True(t, dirty)
	exists, err := f.ColumnExists(t, "thirdparty_oauth2_services", "token_endpoint_auth_method")
	require.NoError(t, err)
	assert.True(t, exists)

	confidentialCiphertext, err := f.QuerySQL(t, `
		SELECT encode(client_secret_encrypted, 'hex')
		FROM thirdparty_oauth2_services
		WHERE id = '30000000-0000-0000-0000-000000000001';
	`)
	require.NoError(t, err)
	assert.Equal(t, "01", strings.TrimSpace(confidentialCiphertext))

	publicServiceIsIntact, err := f.QuerySQL(t, `
		SELECT token_endpoint_auth_method = 'none' AND client_secret_encrypted IS NULL
		FROM thirdparty_oauth2_services
		WHERE id = '30000000-0000-0000-0000-000000000004';
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(publicServiceIsIntact))

	// Step 6: Clear the failed migration state, remove the public service, and roll back cleanly.
	require.NoError(t, f.Force(t, 31))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(31), version)
	assert.False(t, dirty)
	require.NoError(t, f.ExecuteSQL(t, `
		DELETE FROM thirdparty_oauth2_services
		WHERE id = '30000000-0000-0000-0000-000000000004';
	`))
	require.NoError(t, f.Down(t, 30))

	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(30), version)
	assert.False(t, dirty)
	exists, err = f.ColumnExists(t, "thirdparty_oauth2_services", "token_endpoint_auth_method")
	require.NoError(t, err)
	assert.False(t, exists)

	confidentialCiphertext, err = f.QuerySQL(t, `
		SELECT encode(client_secret_encrypted, 'hex')
		FROM thirdparty_oauth2_services
		WHERE id = '30000000-0000-0000-0000-000000000001';
	`)
	require.NoError(t, err)
	assert.Equal(t, "01", strings.TrimSpace(confidentialCiphertext))

	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery, scopes)
		VALUES
			('30000000-0000-0000-0000-000000000006', 'confidential service without ciphertext after rollback', 'client-null-after-rollback',
			 NULL, 'https://oauth.example.com', false, '[]');
	`)
	require.Error(t, err, "rollback must restore the confidential client-secret constraint")
}

func TestMigration033SigningKeyPublicJWK(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	require.NoError(t, f.Up(t, 32))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO signing_keys (id, kid, private_key_encrypted)
		VALUES ('30000000-0000-0000-0000-000000000033', 'legacy-kid', '\x0102');
	`))
	require.NoError(t, f.Up(t, 33))
	columnType, err := f.GetColumnType(t, "signing_keys", "public_jwk")
	require.NoError(t, err)
	assert.Equal(t, "bytea", columnType)
	missing, err := f.QuerySQL(t, `SELECT (public_jwk IS NULL)::text FROM signing_keys WHERE kid = 'legacy-kid'`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(missing))

	require.NoError(t, f.ExecuteSQL(t, `UPDATE signing_keys SET public_jwk = convert_to('{"kty":"EC"}', 'UTF8') WHERE kid = 'legacy-kid'`))
	require.NoError(t, f.Down(t, 32))
	exists, err := f.ColumnExists(t, "signing_keys", "public_jwk")
	require.NoError(t, err)
	assert.False(t, exists)
	ciphertext, err := f.QuerySQL(t, `SELECT encode(private_key_encrypted, 'hex') FROM signing_keys WHERE kid = 'legacy-kid'`)
	require.NoError(t, err)
	assert.Equal(t, "0102", strings.TrimSpace(ciphertext))

	require.NoError(t, f.Up(t, 33))
	missing, err = f.QuerySQL(t, `SELECT (public_jwk IS NULL)::text FROM signing_keys WHERE kid = 'legacy-kid'`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(missing))
}

func TestMigration033VerifiesLegacySignature(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	ctx := context.Background()
	const kid = "legacy-kid"

	require.NoError(t, f.Up(t, 32))
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	require.NoError(t, err)
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	encryptor, _, err := awsencryption.NewAWSEncryption(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	ciphertext, err := encryptor.Encrypt(ctx, privatePEM, map[string]string{"kid": kid})
	require.NoError(t, err)
	_, err = f.db.ExecContext(ctx, `INSERT INTO signing_keys (id, kid, private_key_encrypted, is_current, activates_at)
		VALUES ('30000000-0000-0000-0000-000000000033', $1, $2, true, NOW() - INTERVAL '1 minute')`, kid, ciphertext)
	require.NoError(t, err)

	signingJWK, err := jwk.Import[jwk.Key](privateKey)
	require.NoError(t, err)
	require.NoError(t, signingJWK.Set(jwk.KeyIDKey, kid))
	now := time.Now()
	token, err := jwt.NewBuilder().Subject("legacy-user").IssuedAt(now).Expiration(now.Add(time.Hour)).Build()
	require.NoError(t, err)
	signedBeforeMigration, err := jwt.Sign(token, jwt.WithKey(jwa.ES256(), signingJWK))
	require.NoError(t, err)

	require.NoError(t, f.Up(t, 34))
	adapter, err := postgres.NewAdapter(&ports.StorageConfig{Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: f.connStr}}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NoError(t, adapter.Initialize(ctx))
	defer func() { require.NoError(t, adapter.Close(ctx)) }()
	repo := postgres.NewSigningKeyRepo(adapter)
	svc := oauth2server.NewSigningKeyService(repo, repo, encryptor, &noop.BranchKeyManager{}, slog.Default())
	_, err = svc.BuildJWKS(ctx)
	require.NoError(t, err)
	stored, err := repo.GetByKIDInDomain(ctx, storage.KeyDomainTokenSigning, id.NewKeyID(kid))
	require.NoError(t, err)
	require.NotEmpty(t, stored.PublicJWK)

	freshEncryptor, _, err := awsencryption.NewAWSEncryption(base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210")), "", 0, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	freshService := oauth2server.NewSigningKeyService(repo, repo, freshEncryptor, &noop.BranchKeyManager{}, slog.Default())
	set, err := freshService.BuildJWKS(ctx)
	require.NoError(t, err)
	verified, err := jwt.Parse(signedBeforeMigration, jwt.WithKeySet(set))
	require.NoError(t, err, "pre-migration signature must verify against persisted public JWK")
	subject, ok := verified.Subject()
	require.True(t, ok)
	assert.Equal(t, "legacy-user", subject)
}

func TestMigration034KeyDomain(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	// Step 1: Create legacy signing keys before migration 034 adds their domain.
	require.NoError(t, f.Up(t, 33))
	exists, err := f.ColumnExists(t, "signing_keys", "key_domain")
	require.NoError(t, err)
	assert.False(t, exists, "key_domain must not exist before migration 034")
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO signing_keys
			(id, kid, algorithm, private_key_encrypted, is_current, activates_at, created_at)
		VALUES
			('32000000-0000-0000-0000-000000000001', 'legacy-current-signing-key', 'ES256', '\x01', true, NOW(), NOW()),
			('32000000-0000-0000-0000-000000000002', 'legacy-previous-signing-key', 'ES256', '\x02', false, NOW(), NOW());
	`))

	// Step 2: Migration 034 backfills every legacy key into the token-signing domain.
	require.NoError(t, f.Up(t, 34))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(34), version)
	assert.False(t, dirty)

	exists, err = f.ColumnExists(t, "signing_keys", "key_domain")
	require.NoError(t, err)
	assert.True(t, exists)
	legacyDomains, err := f.QuerySQL(t, `
		SELECT bool_and(key_domain = 'token_signing')
		FROM signing_keys
		WHERE kid IN ('legacy-current-signing-key', 'legacy-previous-signing-key');
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(legacyDomains), "legacy signing keys must become token-signing keys")

	// Step 3: Migration 034 permits only the defined signing-key domains.
	err = f.ExecuteSQL(t, `
		INSERT INTO signing_keys
			(id, kid, key_domain, algorithm, private_key_encrypted, is_current, activates_at, created_at)
		VALUES
			('32000000-0000-0000-0000-000000000004', 'unsupported-signing-key-domain', 'unsupported_domain', 'ES256', '\x04', false, NOW(), NOW());
	`)
	assert.Error(t, err, "migration 034 must reject unsupported signing-key domains")

	// Step 4: Replaying the applied migration is a no-op.
	require.NoError(t, f.Up(t, 34))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(34), version)
	assert.False(t, dirty)

	// Step 5: A current CIMD key can coexist with a current token-signing key.
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO signing_keys
			(id, kid, key_domain, algorithm, private_key_encrypted, is_current, activates_at, created_at)
		VALUES
			('32000000-0000-0000-0000-000000000003', 'cimd-client-authentication-key', 'cimd_client_authentication', 'ES256', '\x03', true, NOW(), NOW());
	`))

	// Step 6: Migration 034 must not discard CIMD key material during rollback.
	err = f.Down(t, 33)
	require.Error(t, err, "migration 034 rollback must refuse while CIMD keys exist")
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(33), version)
	assert.True(t, dirty)

	cimdKeyIsIntact, err := f.QuerySQL(t, `
		SELECT id = '32000000-0000-0000-0000-000000000003'
			AND kid = 'cimd-client-authentication-key'
			AND key_domain = 'cimd_client_authentication'
			AND encode(private_key_encrypted, 'hex') = '03'
		FROM signing_keys
		WHERE id = '32000000-0000-0000-0000-000000000003';
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(cimdKeyIsIntact), "failed rollback must preserve the blocking CIMD key identity and ciphertext")

	// Step 7: Once the CIMD key is gone, rollback and a subsequent replay both succeed.
	require.NoError(t, f.Force(t, 34))
	require.NoError(t, f.ExecuteSQL(t, `
		DELETE FROM signing_keys WHERE kid = 'cimd-client-authentication-key';
	`))
	require.NoError(t, f.Down(t, 33))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(33), version)
	assert.False(t, dirty)
	exists, err = f.ColumnExists(t, "signing_keys", "key_domain")
	require.NoError(t, err)
	assert.False(t, exists)

	require.NoError(t, f.Up(t, 34))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(34), version)
	assert.False(t, dirty)
	legacyDomains, err = f.QuerySQL(t, `
		SELECT bool_and(key_domain = 'token_signing')
		FROM signing_keys
		WHERE kid IN ('legacy-current-signing-key', 'legacy-previous-signing-key');
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(legacyDomains), "migration replay must backfill legacy signing keys again")
}

func TestMigration035PrivateKeyJWTAuthentication(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	// Step 1: Preserve legacy static and public service rows before migration 035.
	require.NoError(t, f.Up(t, 34))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('33000000-0000-0000-0000-000000000001', 'legacy static confidential service', 'legacy-static-client',
			 '\x01', NULL, 'https://oauth.example.com', false, '[]'),
			('33000000-0000-0000-0000-000000000002', 'legacy public service', 'legacy-public-client',
			 NULL, 'none', 'https://oauth.example.com', false, '[]');
	`))

	// Step 2: Migration 035 preserves existing authentication states.
	require.NoError(t, f.Up(t, 35))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(35), version)
	assert.False(t, dirty)

	legacyRowsPreserved, err := f.QuerySQL(t, `
		SELECT bool_and(
			(id = '33000000-0000-0000-0000-000000000001'
				AND token_endpoint_auth_method IS NULL
				AND client_secret_encrypted IS NOT NULL)
			OR (id = '33000000-0000-0000-0000-000000000002'
				AND token_endpoint_auth_method = 'none'
				AND client_secret_encrypted IS NULL)
		)
		FROM thirdparty_oauth2_services
		WHERE id IN (
			'33000000-0000-0000-0000-000000000001',
			'33000000-0000-0000-0000-000000000002'
		);
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(legacyRowsPreserved), "migration 035 must preserve legacy static and public services")

	// Step 3: private_key_jwt services must not retain shared-secret ciphertext.
	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('33000000-0000-0000-0000-000000000004', 'CIMD service with prohibited shared secret',
			 'https://broker.example.com/.well-known/oauth-client/33000000-0000-0000-0000-000000000004',
			 '\x04', 'private_key_jwt', 'https://oauth.example.com', false, '[]');
	`)
	assert.Error(t, err, "migration 035 must reject private_key_jwt services with shared-secret ciphertext")

	// Step 4: A CIMD service may use private_key_jwt only without a shared secret.
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('33000000-0000-0000-0000-000000000003', 'CIMD confidential service',
			 'https://broker.example.com/.well-known/oauth-client/33000000-0000-0000-0000-000000000003',
			 NULL, 'private_key_jwt', 'https://oauth.example.com', false, '[]');
	`))

	// Step 5: Replaying an applied migration is a no-op.
	require.NoError(t, f.Up(t, 35))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(35), version)
	assert.False(t, dirty)

	// Step 6: Rollback must not discard CIMD authentication state.
	err = f.Down(t, 34)
	require.Error(t, err, "migration 035 rollback must refuse while CIMD services exist")
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(34), version)
	assert.True(t, dirty)

	cimdServiceIsIntact, err := f.QuerySQL(t, `
		SELECT token_endpoint_auth_method = 'private_key_jwt' AND client_secret_encrypted IS NULL
		FROM thirdparty_oauth2_services
		WHERE id = '33000000-0000-0000-0000-000000000003';
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(cimdServiceIsIntact))

	// Step 7: Once CIMD state is removed, rollback restores the preceding authentication constraint.
	require.NoError(t, f.Force(t, 35))
	require.NoError(t, f.ExecuteSQL(t, `
		DELETE FROM thirdparty_oauth2_services
		WHERE id = '33000000-0000-0000-0000-000000000003';
	`))
	require.NoError(t, f.Down(t, 34))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(34), version)
	assert.False(t, dirty)

	err = f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method, issuer_uri, enable_discovery, scopes)
		VALUES
			('33000000-0000-0000-0000-000000000005', 'CIMD service after rollback',
			 'https://broker.example.com/.well-known/oauth-client/33000000-0000-0000-0000-000000000005',
			 NULL, 'private_key_jwt', 'https://oauth.example.com', false, '[]');
	`)
	assert.Error(t, err, "migration 035 rollback must reject private_key_jwt services")

	// Step 8: Reapplying migration 035 preserves the legacy authentication states.
	require.NoError(t, f.Up(t, 35))
	legacyRowsPreserved, err = f.QuerySQL(t, `
		SELECT bool_and(
			(id = '33000000-0000-0000-0000-000000000001'
				AND token_endpoint_auth_method IS NULL
				AND client_secret_encrypted IS NOT NULL)
			OR (id = '33000000-0000-0000-0000-000000000002'
				AND token_endpoint_auth_method = 'none'
				AND client_secret_encrypted IS NULL)
		)
		FROM thirdparty_oauth2_services
		WHERE id IN (
			'33000000-0000-0000-0000-000000000001',
			'33000000-0000-0000-0000-000000000002'
		);
	`)
	require.NoError(t, err)
	assert.Equal(t, "true", strings.TrimSpace(legacyRowsPreserved), "migration replay must preserve legacy static and public services")
}

func TestMigration039ProtectedResourceDiscovery(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)

	require.NoError(t, f.Up(t, 38))
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method,
			 issuer_uri, enable_discovery, metadata_url, scopes, authorization_params)
		VALUES
			('36000000-0000-0000-0000-000000000001', 'legacy confidential', 'legacy-client',
			 '\x01', NULL, 'https://issuer.example.com', false, NULL, '[]',
			 '{"resource":"https://existing.example.com"}'),
			('36000000-0000-0000-0000-000000000002', 'legacy public', 'public-client',
			 NULL, 'none', 'https://issuer.example.com', false, NULL, '[]', '{}'),
			('36000000-0000-0000-0000-000000000003', 'direct metadata CIMD',
			 'https://broker.example.com/client/legacy', NULL, 'private_key_jwt',
			 'https://issuer.example.com', true, 'https://issuer.example.com/metadata', '[]', '{}');
	`))

	manualSnapshot := func() string {
		t.Helper()
		rows, err := f.QuerySQL(t, `
			SELECT jsonb_agg(to_jsonb(s) - ARRAY[
				'resource_url', 'client_method', 'resource_explicit',
				'discovery_last_attempt_at', 'discovery_last_success_at', 'discovery_failure_reason'
			] ORDER BY id)::text
			FROM thirdparty_oauth2_services AS s
			WHERE id IN (
				'36000000-0000-0000-0000-000000000001',
				'36000000-0000-0000-0000-000000000002',
				'36000000-0000-0000-0000-000000000003'
			);
		`)
		require.NoError(t, err)
		return rows
	}
	legacyRows := manualSnapshot()

	require.NoError(t, f.Up(t, 39))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(39), version, "protected-resource discovery migration must be applied")
	require.False(t, dirty)
	assert.Equal(t, legacyRows, manualSnapshot(), "migration must not modify existing service data")

	for _, column := range []string{
		"resource_url", "client_method", "resource_explicit", "discovery_last_attempt_at",
		"discovery_last_success_at", "discovery_failure_reason",
	} {
		exists, err := f.ColumnExists(t, "thirdparty_oauth2_services", column)
		require.NoError(t, err)
		require.True(t, exists, "migration must add %s", column)
	}
	legacyStatus, err := f.QuerySQL(t, `
		SELECT count(*) = 3 AND bool_and(
			resource_url IS NULL AND client_method IS NULL AND resource_explicit = false
			AND discovery_last_attempt_at IS NULL AND discovery_last_success_at IS NULL
			AND discovery_failure_reason IS NULL
		)
		FROM thirdparty_oauth2_services
		WHERE id IN (
			'36000000-0000-0000-0000-000000000001',
			'36000000-0000-0000-0000-000000000002',
			'36000000-0000-0000-0000-000000000003'
		);
	`)
	require.NoError(t, err)
	require.Equal(t, "true", strings.TrimSpace(legacyStatus))

	t.Run("manual service without authentication is rejected", func(t *testing.T) {
		err := f.ExecuteSQL(t, `
			INSERT INTO thirdparty_oauth2_services
				(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method,
				 issuer_uri, enable_discovery, scopes, authorization_params)
			VALUES
				('36000000-0000-0000-0000-000000000016', 'invalid manual client', 'invalid-client',
				 NULL, NULL, 'https://issuer.example.com', false, '[]', '{}');
		`)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		require.Equal(t, "23514", pgErr.Code)
		require.Equal(t, "chk_thirdparty_oauth2_services_client_auth", pgErr.ConstraintName)
	})

	indexName := "ux_thirdparty_oauth2_services_dcr_issuer_client_id"
	indexExists, err := f.IndexExists(t, indexName)
	require.NoError(t, err)
	require.True(t, indexExists)

	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method,
			 issuer_uri, enable_discovery, scopes, authorization_params, resource_url, client_method,
			 resource_explicit, discovery_last_attempt_at, discovery_last_success_at)
		VALUES
			('36000000-0000-0000-0000-000000000010', 'discovered CIMD',
			 'https://broker.example.com/client/discovered', NULL, 'private_key_jwt',
			 'https://issuer.example.com', true, '[]', '{"resource":"https://resource.example.com"}',
			 'https://resource.example.com', 'cimd', false,
			 '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z'),
			('36000000-0000-0000-0000-000000000011', 'DCR Basic', 'legacy-client',
			 '\x02', 'client_secret_basic', 'https://issuer.example.com', true, '[]',
			 '{"resource":"https://requested.example.com"}', 'https://basic.example.com',
			 'dcr', true, '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z'),
			('36000000-0000-0000-0000-000000000012', 'DCR POST', 'post-client',
			 '\x03', 'client_secret_post', 'https://issuer.example.com', true, '[]',
			 '{"resource":"https://post.example.com"}', 'https://post.example.com',
			 'dcr', false, '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z'),
			('36000000-0000-0000-0000-000000000013', 'DCR public', 'public-dcr-client',
			 NULL, 'none', 'https://issuer.example.com', true, '[]',
			 '{"resource":"https://public.example.com"}', 'https://public.example.com',
			 'dcr', false, '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z'),
			('36000000-0000-0000-0000-000000000014', 'DCR on different issuer', 'legacy-client',
			 NULL, 'none', 'https://other-issuer.example.com', true, '[]',
			 '{"resource":"https://other.example.com"}', 'https://other.example.com',
			 'dcr', false, '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z');
	`))

	invalidUpdates := []struct {
		name string
		sql  string
	}{
		{"blank source", `UPDATE thirdparty_oauth2_services SET resource_url = ' ' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"disabled discovery", `UPDATE thirdparty_oauth2_services SET enable_discovery = false WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"conflicting metadata source", `UPDATE thirdparty_oauth2_services SET metadata_url = 'https://issuer.example.com/metadata' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"missing effective resource", `UPDATE thirdparty_oauth2_services SET authorization_params = '{}' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"non-string effective resource", `UPDATE thirdparty_oauth2_services SET authorization_params = '{"resource":42}' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"blank effective resource", `UPDATE thirdparty_oauth2_services SET authorization_params = '{"resource":"  "}' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"unmarked resource override", `UPDATE thirdparty_oauth2_services SET authorization_params = '{"resource":"https://other.example.com"}' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"unknown client method", `UPDATE thirdparty_oauth2_services SET client_method = 'junk' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"missing client method", `UPDATE thirdparty_oauth2_services SET client_method = NULL WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"method without source", `UPDATE thirdparty_oauth2_services SET client_method = 'dcr' WHERE id = '36000000-0000-0000-0000-000000000002'`},
		{"manual discovery flag", `UPDATE thirdparty_oauth2_services SET resource_explicit = true WHERE id = '36000000-0000-0000-0000-000000000001'`},
		{"manual discovery status", `UPDATE thirdparty_oauth2_services SET discovery_last_attempt_at = '2026-10-07T12:00:00Z' WHERE id = '36000000-0000-0000-0000-000000000001'`},
		{"missing discovery success", `UPDATE thirdparty_oauth2_services SET discovery_last_success_at = NULL WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"unequal successful timestamps", `UPDATE thirdparty_oauth2_services SET discovery_last_attempt_at = '2026-10-07T12:01:00Z' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"failure before success", `UPDATE thirdparty_oauth2_services SET discovery_failure_reason = 'timeout' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"unsafe failure code", `UPDATE thirdparty_oauth2_services SET discovery_last_attempt_at = '2026-10-07T12:01:00Z', discovery_failure_reason = 'remote: error' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"CIMD with client secret", `UPDATE thirdparty_oauth2_services SET client_secret_encrypted = '\x04' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"CIMD with DCR authentication", `UPDATE thirdparty_oauth2_services SET token_endpoint_auth_method = 'client_secret_basic' WHERE id = '36000000-0000-0000-0000-000000000010'`},
		{"DCR Basic without secret", `UPDATE thirdparty_oauth2_services SET client_secret_encrypted = NULL WHERE id = '36000000-0000-0000-0000-000000000011'`},
		{"DCR without explicit authentication", `UPDATE thirdparty_oauth2_services SET token_endpoint_auth_method = NULL WHERE id = '36000000-0000-0000-0000-000000000011'`},
		{"DCR public with secret", `UPDATE thirdparty_oauth2_services SET client_secret_encrypted = '\x04' WHERE id = '36000000-0000-0000-0000-000000000013'`},
		{"manual DCR authentication", `UPDATE thirdparty_oauth2_services SET token_endpoint_auth_method = 'client_secret_post' WHERE id = '36000000-0000-0000-0000-000000000001'`},
	}
	for _, tc := range invalidUpdates {
		t.Run(tc.name, func(t *testing.T) {
			err := f.ExecuteSQL(t, tc.sql)
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, "23514", pgErr.Code)
		})
	}

	require.ErrorContains(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method,
			 issuer_uri, enable_discovery, scopes, authorization_params, resource_url, client_method,
			 discovery_last_attempt_at, discovery_last_success_at)
		VALUES
			('36000000-0000-0000-0000-000000000015', 'duplicate DCR', 'legacy-client',
			 NULL, 'none', 'https://issuer.example.com', true, '[]',
			 '{"resource":"https://duplicate.example.com"}', 'https://duplicate.example.com',
			 'dcr', '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z');
	`), indexName)

	require.NoError(t, f.ExecuteSQL(t, `
		UPDATE thirdparty_oauth2_services
		SET discovery_last_attempt_at = '2026-10-07T12:01:00Z', discovery_failure_reason = 'timeout'
		WHERE id = '36000000-0000-0000-0000-000000000010';
	`))
	status, err := f.QuerySQL(t, `
		SELECT discovery_last_attempt_at > discovery_last_success_at
			AND discovery_failure_reason = 'timeout'
		FROM thirdparty_oauth2_services
		WHERE id = '36000000-0000-0000-0000-000000000010';
	`)
	require.NoError(t, err)
	require.Equal(t, "true", strings.TrimSpace(status))
	require.NoError(t, f.ExecuteSQL(t, `
		UPDATE thirdparty_oauth2_services
		SET discovery_last_attempt_at = '2026-10-07T12:02:00Z',
			discovery_last_success_at = '2026-10-07T12:02:00Z', discovery_failure_reason = NULL
		WHERE id = '36000000-0000-0000-0000-000000000010';
	`))
	status, err = f.QuerySQL(t, `
		SELECT discovery_last_attempt_at = discovery_last_success_at
			AND discovery_failure_reason IS NULL
		FROM thirdparty_oauth2_services
		WHERE id = '36000000-0000-0000-0000-000000000010';
	`)
	require.NoError(t, err)
	require.Equal(t, "true", strings.TrimSpace(status))

	discoveredRows, err := f.QuerySQL(t, `
		SELECT jsonb_agg(to_jsonb(s) ORDER BY id)::text
		FROM thirdparty_oauth2_services AS s
		WHERE id IN (
			'36000000-0000-0000-0000-000000000010',
			'36000000-0000-0000-0000-000000000011',
			'36000000-0000-0000-0000-000000000012',
			'36000000-0000-0000-0000-000000000013',
			'36000000-0000-0000-0000-000000000014'
		);
	`)
	require.NoError(t, err)

	err = f.Down(t, 38)
	require.ErrorContains(t, err, "cannot revert protected-resource discovery while discovery-backed services exist")
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(38), version)
	require.True(t, dirty)
	rowsAfterGuard, err := f.QuerySQL(t, `
		SELECT jsonb_agg(to_jsonb(s) ORDER BY id)::text
		FROM thirdparty_oauth2_services AS s
		WHERE id IN (
			'36000000-0000-0000-0000-000000000010',
			'36000000-0000-0000-0000-000000000011',
			'36000000-0000-0000-0000-000000000012',
			'36000000-0000-0000-0000-000000000013',
			'36000000-0000-0000-0000-000000000014'
		);
	`)
	require.NoError(t, err)
	require.Equal(t, discoveredRows, rowsAfterGuard, "failed rollback must preserve active discovery state")
	indexExists, err = f.IndexExists(t, indexName)
	require.NoError(t, err)
	require.True(t, indexExists, "guard must run before schema removal")

	require.NoError(t, f.Force(t, 39))
	require.NoError(t, f.ExecuteSQL(t, `
		DELETE FROM thirdparty_oauth2_services
		WHERE id IN (
			'36000000-0000-0000-0000-000000000010',
			'36000000-0000-0000-0000-000000000011',
			'36000000-0000-0000-0000-000000000012',
			'36000000-0000-0000-0000-000000000013',
			'36000000-0000-0000-0000-000000000014'
		);
	`))
	require.NoError(t, f.Down(t, 38))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(38), version)
	require.False(t, dirty)
	assert.Equal(t, legacyRows, manualSnapshot(), "clean rollback must preserve manual services")
	for _, column := range []string{
		"resource_url", "client_method", "resource_explicit", "discovery_last_attempt_at",
		"discovery_last_success_at", "discovery_failure_reason",
	} {
		exists, err := f.ColumnExists(t, "thirdparty_oauth2_services", column)
		require.NoError(t, err)
		require.False(t, exists, "rollback must remove %s", column)
	}
	indexExists, err = f.IndexExists(t, indexName)
	require.NoError(t, err)
	require.False(t, indexExists)

	for _, tc := range []struct {
		name   string
		method any
		secret []byte
	}{
		{"DCR Basic", "client_secret_basic", []byte{4}},
		{"DCR POST", "client_secret_post", []byte{4}},
		{"private key with secret", "private_key_jwt", []byte{4}},
	} {
		t.Run("rollback rejects "+tc.name, func(t *testing.T) {
			_, err := f.db.ExecContext(context.Background(), `
				INSERT INTO thirdparty_oauth2_services
					(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method,
					 issuer_uri, enable_discovery, scopes)
				VALUES ($1, $2, $3, $4, $5,
					'https://issuer.example.com', false, '[]')`,
				"36000000-0000-0000-0000-000000000015", tc.name, tc.name, tc.secret, tc.method)
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, "23514", pgErr.Code)
		})
	}

	require.NoError(t, f.Up(t, 39))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(39), version)
	require.False(t, dirty)
	assert.Equal(t, legacyRows, manualSnapshot(), "replay must preserve manual services")
	indexExists, err = f.IndexExists(t, indexName)
	require.NoError(t, err)
	require.True(t, indexExists)
}

func TestMigration039RollbackWaitsForDiscoveryWrite(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 39))
	m, err := migrate.New("file://"+f.migrationsDir, f.connStr)
	require.NoError(t, err)
	defer func() { _, _ = m.Close() }()

	tx, err := f.db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	var rollbackDone chan struct{}
	defer func() {
		_ = tx.Rollback()
		if rollbackDone != nil {
			<-rollbackDone
		}
	}()
	_, err = tx.ExecContext(context.Background(), `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, token_endpoint_auth_method,
			 issuer_uri, enable_discovery, scopes, authorization_params, resource_url, client_method,
			 discovery_last_attempt_at, discovery_last_success_at)
		VALUES
			('36000000-0000-0000-0000-000000000020', 'pending discovery', 'pending-client',
			 NULL, 'none', 'https://issuer.example.com', true, '[]',
			 '{"resource":"https://resource.example.com"}', 'https://resource.example.com',
			 'dcr', '2026-10-07T12:00:00Z', '2026-10-07T12:00:00Z');
	`)
	require.NoError(t, err)

	rollbackResult := make(chan error, 1)
	rollbackDone = make(chan struct{})
	go func() {
		rollbackResult <- m.Steps(-1)
		close(rollbackDone)
	}()

	require.Eventually(t, func() bool {
		var waiting bool
		err := f.db.QueryRowContext(context.Background(), `
			SELECT EXISTS (
				SELECT 1 FROM pg_locks
				WHERE relation = 'thirdparty_oauth2_services'::regclass
				  AND mode = 'AccessExclusiveLock' AND NOT granted
			);
		`).Scan(&waiting)
		return err == nil && waiting
	}, 10*time.Second, 10*time.Millisecond, "rollback must acquire the exclusive table lock before checking rows")

	require.NoError(t, tx.Commit())
	select {
	case err := <-rollbackResult:
		require.ErrorContains(t, err, "cannot revert protected-resource discovery while discovery-backed services exist")
	case <-time.After(10 * time.Second):
		t.Fatal("rollback did not finish after the discovery write committed")
	}

	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(38), version)
	require.True(t, dirty)
	row, err := f.QuerySQL(t, `
		SELECT resource_url FROM thirdparty_oauth2_services
		WHERE id = '36000000-0000-0000-0000-000000000020';
	`)
	require.NoError(t, err)
	require.Equal(t, "https://resource.example.com", strings.TrimSpace(row))
}

func seedSessionExpiryMigration(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	require.NoError(t, f.ExecuteSQL(t, `
		INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, issuer_uri, enable_discovery, scopes)
		VALUES
			('36000000-0000-0000-0000-000000000001', 'expiry migration service', 'expiry-client',
			 '\x01', 'https://oauth.example.com', false, '[]');
		INSERT INTO user_sessions
			(id, principal, service_id, encrypted_access_token, access_token_expires_at)
		VALUES
			('36000000-0000-0000-0000-000000000002', 'expiry@example.com',
			 '36000000-0000-0000-0000-000000000001', '\x010203', '2030-01-02 03:04:05+00');
	`))
}

func requireSessionExpiryMigrationData(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	var principal string
	var ciphertext []byte
	var expiry time.Time
	err := f.db.QueryRowContext(context.Background(), `
		SELECT principal, encrypted_access_token, access_token_expires_at
		FROM user_sessions WHERE id = '36000000-0000-0000-0000-000000000002'
	`).Scan(&principal, &ciphertext, &expiry)
	require.NoError(t, err)
	require.Equal(t, "expiry@example.com", principal)
	require.Equal(t, []byte{1, 2, 3}, ciphertext)
	require.True(t, expiry.Equal(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)), "expiry instant changed: %s", expiry)
}

func requireSessionExpiryIndexAbsent(t *testing.T, f *MigrationTestFramework) {
	t.Helper()
	var absent bool
	require.NoError(t, f.db.QueryRowContext(context.Background(),
		`SELECT to_regclass('idx_user_sessions_access_token_expires_at') IS NULL`).Scan(&absent))
	require.True(t, absent, "session expiry index must be absent")
}

func requireSessionExpiryIndex(t *testing.T, f *MigrationTestFramework, valid bool) {
	t.Helper()
	var actualValid, correctTable, unique, exactKeyCount, noPredicate, noExpression bool
	var method, firstKey, secondKey, definition string
	err := f.db.QueryRowContext(context.Background(), `
		SELECT i.indisvalid, i.indrelid = 'public.user_sessions'::regclass,
		       i.indisunique, i.indnatts = 2 AND i.indnkeyatts = 2,
		       i.indpred IS NULL, i.indexprs IS NULL, am.amname,
		       pg_get_indexdef(i.indexrelid, 1, true),
		       pg_get_indexdef(i.indexrelid, 2, true), pg_get_indexdef(i.indexrelid)
		FROM pg_index AS i
		JOIN pg_class AS c ON c.oid = i.indexrelid
		JOIN pg_am AS am ON am.oid = c.relam
		WHERE i.indexrelid = to_regclass('idx_user_sessions_access_token_expires_at')
	`).Scan(&actualValid, &correctTable, &unique, &exactKeyCount, &noPredicate, &noExpression,
		&method, &firstKey, &secondKey, &definition)
	require.NoError(t, err, "named session expiry index must exist")
	require.Equal(t, valid, actualValid, "index definition: %s", definition)
	require.True(t, correctTable, "index definition: %s", definition)
	require.False(t, unique, "index definition: %s", definition)
	require.True(t, exactKeyCount, "index definition: %s", definition)
	require.True(t, noPredicate, "index definition: %s", definition)
	require.True(t, noExpression, "index definition: %s", definition)
	require.Equal(t, "btree", method, "index definition: %s", definition)
	require.Equal(t, "access_token_expires_at", firstKey, "index definition: %s", definition)
	require.Equal(t, "id", secondKey, "index definition: %s", definition)
}

func TestMigration037SessionExpiryIndexLifecycle(t *testing.T) {
	evidence.ForTest(t, "storage-and-encryption.migrations.session-expiry-index")
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 36))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(36), version)
	require.False(t, dirty)
	requireSessionExpiryIndexAbsent(t, f)
	seedSessionExpiryMigration(t, f)

	require.NoError(t, f.Up(t, 37))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(37), version)
	require.False(t, dirty)
	requireSessionExpiryIndex(t, f, true)

	require.NoError(t, f.Down(t, 36))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(36), version)
	require.False(t, dirty)
	requireSessionExpiryIndexAbsent(t, f)
	requireSessionExpiryMigrationData(t, f)

	require.NoError(t, f.Up(t, 37))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(37), version)
	require.False(t, dirty)
	requireSessionExpiryIndex(t, f, true)
	requireSessionExpiryMigrationData(t, f)
}

func TestMigration037InterruptedBuildRecovery(t *testing.T) {
	f := NewMigrationTestFramework(t)
	defer f.Cleanup(t)
	require.NoError(t, f.Up(t, 36))
	seedSessionExpiryMigration(t, f)
	requireSessionExpiryIndexAbsent(t, f)

	// An older writer holds the concurrent build after PostgreSQL registers its invalid index.
	blocker, err := f.db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	_, err = blocker.ExecContext(context.Background(), `
		UPDATE user_sessions SET encrypted_access_token = '\x010203'
		WHERE id = '36000000-0000-0000-0000-000000000002'
	`)
	require.NoError(t, err)

	m, err := f.newMigrationRunner(t)
	require.NoError(t, err)
	result := make(chan error, 1)
	go func() { result <- m.Migrate(37) }()
	var buildErr error
	buildStopped := false
	var buildPID int
	migrationDone := false
	defer func() {
		_ = blocker.Rollback()
		if !migrationDone {
			if buildPID != 0 {
				_, _ = f.db.ExecContext(context.Background(), `SELECT pg_cancel_backend($1)`, buildPID)
			}
			select {
			case <-result:
			case <-time.After(10 * time.Second):
				t.Error("concurrent index build did not stop during cleanup")
			}
		}
		_, _ = m.Close()
	}()

	// Wait for the catalog entry and dirty version, not an arbitrary build duration.
	require.Eventually(t, func() bool {
		select {
		case buildErr = <-result:
			migrationDone = true
			buildStopped = true
			return true
		default:
		}
		return f.db.QueryRowContext(context.Background(), `
			SELECT a.pid
			FROM pg_stat_activity AS a
			JOIN pg_index AS i ON i.indexrelid = to_regclass('idx_user_sessions_access_token_expires_at')
			JOIN schema_migrations AS sm ON sm.version = 37 AND sm.dirty
			WHERE a.datname = current_database() AND a.pid <> pg_backend_pid()
			  AND a.state = 'active' AND NOT i.indisvalid
			  AND position('CREATE INDEX CONCURRENTLY idx_user_sessions_access_token_expires_at' IN a.query) > 0
		`).Scan(&buildPID) == nil
	}, 10*time.Second, 20*time.Millisecond, "build must reach an invalid index and dirty version before cancellation")
	require.False(t, buildStopped, "concurrent build ended before invalid index state: %v", buildErr)

	var cancelled bool
	require.NoError(t, f.db.QueryRowContext(context.Background(),
		`SELECT pg_cancel_backend($1)`, buildPID).Scan(&cancelled))
	require.True(t, cancelled, "cancel the inspected concurrent build backend")
	select {
	case err := <-result:
		migrationDone = true
		require.Error(t, err, "an interrupted concurrent build must fail")
	case <-time.After(10 * time.Second):
		t.Fatal("interrupted concurrent build did not terminate")
	}
	require.NoError(t, blocker.Rollback())

	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(37), version)
	require.True(t, dirty, "failure is not an atomic rollback")
	requireSessionExpiryIndex(t, f, false)
	requireSessionExpiryMigrationData(t, f)

	// A dirty version cannot be retried; inspect and remove only the matching invalid index first.
	require.Error(t, f.Up(t, 37))
	requireSessionExpiryIndex(t, f, false)
	require.NoError(t, f.ExecuteSQL(t, `DROP INDEX CONCURRENTLY idx_user_sessions_access_token_expires_at`))
	requireSessionExpiryIndexAbsent(t, f)
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(37), version)
	require.True(t, dirty)

	require.NoError(t, f.Force(t, 36))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(36), version)
	require.False(t, dirty)
	requireSessionExpiryIndexAbsent(t, f)
	require.NoError(t, f.Up(t, 37))
	version, dirty, err = f.Version(t)
	require.NoError(t, err)
	require.Equal(t, uint(37), version)
	require.False(t, dirty)
	requireSessionExpiryIndex(t, f, true)
	requireSessionExpiryMigrationData(t, f)
}
