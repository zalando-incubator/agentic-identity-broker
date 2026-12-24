//go:build integration

package storage_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

// clientIdentityStore is a migrated database with the production session repository and a plain
// connection for seeding rows and for concurrent transactions.
type clientIdentityStore struct {
	ctx       context.Context
	adapter   *postgres.Adapter
	sessions  *postgres.PostgresUserSessionRepository
	providers *postgres.PostgresThirdpartyOAuth2ProviderRepository
	db        *sql.DB
}

func newClientIdentityStore(t *testing.T) *clientIdentityStore {
	t.Helper()
	ctx := context.Background()
	shared := bootstrap.RequireSharedPostgres(t)
	_, connStr, cleanupDB := shared.SetupMigratedDatabase(t)
	t.Cleanup(cleanupDB)
	adapter, err := postgres.NewAdapter(&ports.StorageConfig{
		Backend:  "postgres",
		Postgres: ports.PostgresConfig{ConnectionURL: connStr},
		Timeouts: ports.StorageTimeouts{Read: 10 * time.Second, Write: 10 * time.Second},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NoError(t, adapter.Initialize(ctx))
	t.Cleanup(func() { require.NoError(t, adapter.Close(ctx)) })
	db, err := sql.Open("pgx", connStr)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return &clientIdentityStore{ctx: ctx, adapter: adapter, sessions: postgres.NewUserSessionRepository(adapter), providers: postgres.NewPostgresThirdpartyOAuth2ProviderRepository(adapter), db: db}
}

// seedService inserts a stored service with clientID, or a filesystem service when clientID is
// empty, and the given history rows. The service epoch is the highest history epoch.
func (s *clientIdentityStore) seedService(t *testing.T, clientID id.ClientID, history ...model.ClientIdentityChange) id.ServiceID {
	t.Helper()
	serviceID := id.NewServiceID()
	var err error
	if clientID.IsZero() {
		_, err = s.db.ExecContext(s.ctx, `INSERT INTO thirdparty_oauth2_services
			(id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, token_endpoint, authorize_endpoint, scopes)
			VALUES ($1, $2, 'Filesystem', NULL, NULL, 'filesystem', 'standard', 'https://provider.example.test', 'https://provider.example.test/token', 'https://provider.example.test/authorize', '[]')`,
			serviceID, "fs-"+serviceID.String()[:8])
	} else {
		_, err = s.db.ExecContext(s.ctx, `INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, token_endpoint, authorize_endpoint, scopes)
			VALUES ($1, 'Stored', $2, decode('0102', 'hex'), 'stored', 'standard', 'https://provider.example.test', 'https://provider.example.test/token', 'https://provider.example.test/authorize', '[]')`,
			serviceID, clientID.String())
	}
	require.NoError(t, err)
	for _, change := range history {
		s.appendHistory(t, serviceID, change)
	}
	return serviceID
}

// appendHistory records one client-ID change as UpdateWithClientIdentityChange does, without
// changing the service's stored client ID.
func (s *clientIdentityStore) appendHistory(t *testing.T, serviceID id.ServiceID, change model.ClientIdentityChange) {
	t.Helper()
	_, err := s.db.ExecContext(s.ctx, `INSERT INTO service_client_identity_changes (service_id, epoch, client_id, changed_at) VALUES ($1, $2, $3, $4)`,
		serviceID, change.Epoch, change.ClientID.String(), change.ChangedAt)
	require.NoError(t, err)
	_, err = s.db.ExecContext(s.ctx, `UPDATE thirdparty_oauth2_services SET client_identity_epoch = GREATEST(client_identity_epoch, $2) WHERE id = $1`, serviceID, change.Epoch)
	require.NoError(t, err)
}

type seededSession struct {
	established   *id.ClientID
	epoch         *int64
	invalidatedAt *time.Time
	accessExpiry  time.Time
	refresh       bool
}

func (s *clientIdentityStore) seedSession(t *testing.T, principal id.Principal, serviceID id.ServiceID, seed seededSession) id.SessionID {
	t.Helper()
	sessionID := id.NewSessionID()
	var established *string
	if seed.established != nil {
		value := seed.established.String()
		established = &value
	}
	var refresh []byte
	if seed.refresh {
		refresh = []byte("encrypted-refresh-token")
	}
	if seed.accessExpiry.IsZero() {
		seed.accessExpiry = time.Now().Add(time.Hour)
	}
	_, err := s.db.ExecContext(s.ctx, `INSERT INTO user_sessions
		(id, principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token, access_token_expires_at,
		 encryption_context, callback_id, upstream_client_id, client_identity_epoch, client_id_invalidated_at)
		VALUES ($1, 'human', $2, $3, decode('01', 'hex'), $4, $5, $6, 'callback-1', $7, $8, $9)`,
		sessionID, principal, serviceID, refresh, seed.accessExpiry, fmt.Sprintf(`{"service_id":%q}`, serviceID.String()),
		established, seed.epoch, seed.invalidatedAt)
	require.NoError(t, err)
	return sessionID
}

// history returns the service's change-history rows in epoch order.
func (s *clientIdentityStore) history(t *testing.T, serviceID id.ServiceID) []model.ClientIdentityChange {
	t.Helper()
	rows, err := s.db.QueryContext(s.ctx, `SELECT epoch, client_id, changed_at FROM service_client_identity_changes WHERE service_id = $1 ORDER BY epoch`, serviceID)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var changes []model.ClientIdentityChange
	for rows.Next() {
		var change model.ClientIdentityChange
		var clientID string
		require.NoError(t, rows.Scan(&change.Epoch, &clientID, &change.ChangedAt))
		change.ClientID = id.ClientID(clientID)
		changes = append(changes, change)
	}
	require.NoError(t, rows.Err())
	return changes
}

func clientIDPointer(value string) *id.ClientID {
	clientID := id.ClientID(value)
	return &clientID
}

func epochPointer(value int64) *int64 { return &value }
