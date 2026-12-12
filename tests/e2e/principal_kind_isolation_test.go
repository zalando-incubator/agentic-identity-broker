package e2e_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

// PrincipalKindUpgradeFixture owns Journey 4's historical database and upgraded dual servers.
// Construct it in BeforeEach; cleanup closes both listeners and jobs before dropping the database.
type PrincipalKindUpgradeFixture struct {
	Postgres           *bootstrap.PostgresFixture
	DB                 *sql.DB
	Store              *storageadapter.Adapter
	Admin              *bootstrap.TestServer
	EndUser            *bootstrap.TestServer
	AgentID            id.AgentID
	ServiceID          id.ServiceID
	SetID              id.PermissionSetID
	CapabilityID       id.CapabilityID
	HumanGrantID       id.GrantID
	HumanSessionID     id.SessionID
	HumanGrantBefore   json.RawMessage
	HumanSessionBefore json.RawMessage
}

// NewPrincipalKindUpgradeFixture seeds and reads the old schema without starting an old broker.
// Only the fully migrated database is ever opened by the production Builder.
func NewPrincipalKindUpgradeFixture() *PrincipalKindUpgradeFixture {
	ctx := context.Background()
	f := &PrincipalKindUpgradeFixture{
		AgentID:      id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
		ServiceID:    id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010"),
		SetID:        id.MustParsePermissionSetID("770e8400-e29b-41d4-a716-446655440001"),
		CapabilityID: id.MustParseCapabilityID("660e8400-e29b-41d4-a716-446655440001"),
		HumanGrantID: id.NewGrantID(),
	}
	var err error
	f.Postgres, err = bootstrap.NewPostgresFixtureAtVersion(ctx, 58)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(f.Postgres.Close(context.Background())).To(Succeed()) })
	f.DB, err = sql.Open("pgx", f.Postgres.ConnectionURL)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(f.DB.Close()).To(Succeed()) })
	version, dirty, err := f.Postgres.MigrationVersion()
	Expect(err).NotTo(HaveOccurred())
	Expect(version).To(Equal(uint(58)))
	Expect(dirty).To(BeFalse())

	// SQL keeps historical setup independent of kind-aware repository signatures and workers.
	_, err = f.DB.ExecContext(ctx, principalKindHistoricalCast)
	Expect(err).NotTo(HaveOccurred())
	selection, err := json.Marshal([]map[string]any{{"permission_set_id": f.SetID.String(), "granted_capability_ids": []string{f.CapabilityID.String()}}})
	Expect(err).NotTo(HaveOccurred())
	_, err = f.DB.ExecContext(ctx, `INSERT INTO user_grants
  (id, principal, agent_id, granted_permission_sets, created_at, updated_at)
  VALUES ($1,$2,$3,$4,'2026-12-11 08:00:00','2026-12-11 08:00:00')`,
		f.HumanGrantID, f.AgentID.String(), f.AgentID, selection)
	Expect(err).NotTo(HaveOccurred())
	session := fixtures.SessionForServiceWithScopes(f.AgentID.String(), f.ServiceID.String(), []string{"read"})
	f.HumanSessionID = session.ID
	_, err = f.DB.ExecContext(ctx, `INSERT INTO user_sessions
  (id, principal, service_id, encrypted_access_token, encrypted_refresh_token, token_type,
   access_token_expires_at, scope, encryption_context, initiated_at, created_at, updated_at)
  VALUES ($1,$2,$3,$4,$5,$6,$7,ARRAY['read'],$8,$9,$10,$11)`,
		session.ID, session.Principal, session.ServiceID, session.EncryptedAccessToken, session.EncryptedRefreshToken,
		session.TokenType, session.AccessTokenExpiresAt, session.EncryptionContext, session.InitiatedAt, session.CreatedAt, session.UpdatedAt)
	Expect(err).NotTo(HaveOccurred())
	Expect(f.DB.QueryRowContext(ctx, `SELECT jsonb_build_object(
  'id', id, 'principal', principal, 'agent_id', agent_id, 'granted_permission_sets', granted_permission_sets,
  'valid_until', valid_until, 'created_at', created_at, 'updated_at', updated_at)
  FROM user_grants WHERE id=$1`, f.HumanGrantID).Scan(&f.HumanGrantBefore)).To(Succeed())
	Expect(f.DB.QueryRowContext(ctx, `SELECT jsonb_build_object(
  'id', id, 'principal', principal, 'service_id', service_id,
  'encrypted_access_token', encode(encrypted_access_token,'hex'),
  'encrypted_refresh_token', encode(encrypted_refresh_token,'hex'),
  'scope', scope, 'encryption_context', encryption_context, 'token_type', token_type,
  'access_token_expires_at', access_token_expires_at, 'created_at', created_at, 'updated_at', updated_at)
  FROM user_sessions WHERE id=$1`, f.HumanSessionID).Scan(&f.HumanSessionBefore)).To(Succeed())

	// No broker or job runs during this stop-the-world transition (research R18).
	Expect(f.Postgres.MigrateTo(61)).To(Succeed())
	version, dirty, err = f.Postgres.MigrationVersion()
	Expect(err).NotTo(HaveOccurred())
	Expect(version).To(Equal(uint(61)))
	Expect(dirty).To(BeFalse())
	logger := bootstrap.TestLogger(slog.LevelWarn)
	config := fixtures.LocalConfig()
	config.Storage = ports.StorageConfig{Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: f.Postgres.ConnectionURL}, Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second}}
	f.Store, err = storageadapter.NewAdapter(&config.Storage, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(f.Store.Close(context.Background())).To(Succeed()) })
	builder, err := bootstrap.NewTestServerBuilder(config, f.Store, bootstrap.NewServerFactory(config, logger), logger)
	Expect(err).NotTo(HaveOccurred())
	f.EndUser, err = builder.Build()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(f.EndUser.Close)
	f.Admin, err = bootstrap.NewAdminTestServer(f.EndUser.App(), logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(f.Admin.CloseListener)
	return f
}

const principalKindHistoricalCast = `
 INSERT INTO thirdparty_oauth2_services
  (id, canonical_id, display_name, client_id, issuer_uri, enable_discovery, token_endpoint,
   authorize_endpoint, token_endpoint_auth_method, scopes)
 VALUES ('880e8400-e29b-41d4-a716-446655440010','platform','Platform','platform-client',
  'https://platform.example.com',false,'https://platform.example.com/token',
  'https://platform.example.com/authorize','none','[{"scope_value":"read","description":"Read"}]');
 INSERT INTO capability_groups (id, canonical_id, name, description)
 VALUES ('660e8400-e29b-41d4-a716-446655440010','platform','Platform','Platform capabilities');
 INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only)
 VALUES ('660e8400-e29b-41d4-a716-446655440001','660e8400-e29b-41d4-a716-446655440010',0,'platform-read','Read','Read platform issues',true);
 INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
 VALUES ('660e8400-e29b-41d4-a716-446655440001','880e8400-e29b-41d4-a716-446655440010',0,'["read"]');
 INSERT INTO permission_sets (id, canonical_id, name, description)
 VALUES ('770e8400-e29b-41d4-a716-446655440001','reader','Reader','Read platform issues');
 INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type)
 VALUES ('770e8400-e29b-41d4-a716-446655440001','660e8400-e29b-41d4-a716-446655440001',0,'mandatory');
 INSERT INTO agents (id, display_name, description, external_id, permission_sets)
 VALUES ('550e8400-e29b-41d4-a716-446655440000','Triage bot','Triages platform issues','platform/triage-bot',
  '[{"permission_set_id":"770e8400-e29b-41d4-a716-446655440001","requirement_type":"mandatory"}]');
`
