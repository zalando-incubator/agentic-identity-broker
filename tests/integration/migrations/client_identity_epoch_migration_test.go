//go:build integration

package migrations

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

const (
	clientIdentityStoredService              = "59000000-0000-0000-0000-000000000001"
	clientIdentityFilesystemService          = "59000000-0000-0000-0000-000000000002"
	clientIdentityTransitionedService        = "59000000-0000-0000-0000-000000000004"
	clientIdentityMismatchedSession          = "59000000-0000-0000-0000-000000000101"
	clientIdentityCurrentSession             = "59000000-0000-0000-0000-000000000102"
	clientIdentityLegacySession              = "59000000-0000-0000-0000-000000000103"
	clientIdentityFileSession                = "59000000-0000-0000-0000-000000000104"
	clientIdentityRejectedSession            = "59000000-0000-0000-0000-000000000105"
	clientIdentityTransitionedLegacySession  = "59000000-0000-0000-0000-000000000106"
	clientIdentityTransitionedCurrentSession = "59000000-0000-0000-0000-000000000107"
	clientIdentityRejectedFileSession        = "59000000-0000-0000-0000-000000000108"
	clientIdentityRejectedAt                 = "2026-01-02 03:04:05+00"
)

// clientIdentityMigrationFixture is a database at migration 061 with a stored service whose
// client ID is B, a filesystem service, and sessions established with A, B, no client ID, and a
// file client ID. A stored service with client ID T that was transitioned from file-based
// credentials has a session without a client ID and one established with T. A second file
// session has an observed refresh rejection. Every access token is unexpired.
func clientIdentityMigrationFixture(t *testing.T) *MigrationTestFramework {
	t.Helper()
	pg := bootstrap.RequireSharedPostgres(t)
	name, url, cleanup := pg.SetupDatabaseFromTemplate(t, "client_identity_61", func(t *testing.T, name string) {
		pg.ApplyMigrationsUpTo(t, name, 61)
	})
	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	dir, err := filepath.Abs(filepath.Join("..", "..", "..", "migrations"))
	require.NoError(t, err)
	f := &MigrationTestFramework{db: db, connStr: url, dbName: name, migrationsDir: dir, cleanup: cleanup}
	t.Cleanup(func() { f.Cleanup(t) })
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes)
		VALUES
		('`+clientIdentityStoredService+`', 'stored-service', 'Stored', 'B', decode('0102','hex'), 'stored', 'standard', 'https://provider.example.test', '[]'),
		('`+clientIdentityFilesystemService+`', 'filesystem-service', 'Filesystem', NULL, NULL, 'filesystem', 'standard', 'https://provider.example.test', '[]');
		INSERT INTO thirdparty_oauth2_services
		(id, canonical_id, display_name, client_id, client_secret_encrypted, credential_source, credential_source_transitioned, oauth2_flavor, issuer_uri, scopes)
		VALUES ('`+clientIdentityTransitionedService+`', 'transitioned-service', 'Transitioned', 'T', decode('0102','hex'), 'stored', true, 'standard', 'https://provider.example.test', '[]');
		INSERT INTO user_sessions (id, principal_kind, principal, service_id, encrypted_access_token, access_token_expires_at, upstream_client_id, refresh_token_expires_at)
		VALUES
		('`+clientIdentityMismatchedSession+`', 'human', 'mismatched@example.test', '`+clientIdentityStoredService+`', decode('01','hex'), now() + interval '1 hour', 'A', NULL),
		('`+clientIdentityCurrentSession+`', 'human', 'current@example.test', '`+clientIdentityStoredService+`', decode('01','hex'), now() + interval '1 hour', 'B', NULL),
		('`+clientIdentityLegacySession+`', 'human', 'legacy@example.test', '`+clientIdentityStoredService+`', decode('01','hex'), now() + interval '1 hour', NULL, NULL),
		('`+clientIdentityFileSession+`', 'human', 'file@example.test', '`+clientIdentityFilesystemService+`', decode('01','hex'), now() + interval '1 hour', 'X', NULL),
		('`+clientIdentityRejectedSession+`', 'human', 'rejected@example.test', '`+clientIdentityStoredService+`', decode('01','hex'), now() + interval '1 hour', 'A', '`+clientIdentityRejectedAt+`'),
		('`+clientIdentityTransitionedLegacySession+`', 'human', 'transitioned-legacy@example.test', '`+clientIdentityTransitionedService+`', decode('01','hex'), now() + interval '1 hour', NULL, NULL),
		('`+clientIdentityTransitionedCurrentSession+`', 'human', 'transitioned-current@example.test', '`+clientIdentityTransitionedService+`', decode('01','hex'), now() + interval '1 hour', 'T', NULL),
		('`+clientIdentityRejectedFileSession+`', 'human', 'rejected-file@example.test', '`+clientIdentityFilesystemService+`', decode('01','hex'), now() + interval '1 hour', 'X', '`+clientIdentityRejectedAt+`');`))
	return f
}

func clientIdentityColumns(t *testing.T, f *MigrationTestFramework) string {
	t.Helper()
	columns, err := f.QuerySQL(t, `SELECT COALESCE(string_agg(table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, ''), ',' ORDER BY table_name, column_name), '')
		FROM information_schema.columns
		WHERE table_schema = 'public'
		  AND ((table_name IN ('thirdparty_oauth2_services', 'user_sessions') AND column_name IN ('client_identity_epoch', 'client_id_invalidated_at'))
		    OR table_name = 'service_client_identity_changes')`)
	require.NoError(t, err)
	return columns
}

func sessionClientIdentityState(t *testing.T, f *MigrationTestFramework, sessionID string) (upstream sql.NullString, epoch sql.NullInt64, invalidatedAt sql.NullTime) {
	t.Helper()
	err := f.db.QueryRowContext(context.Background(), `SELECT upstream_client_id, client_identity_epoch, client_id_invalidated_at FROM user_sessions WHERE id = $1`, sessionID).
		Scan(&upstream, &epoch, &invalidatedAt)
	require.NoError(t, err)
	return upstream, epoch, invalidatedAt
}

func refreshTokenExpiresAt(t *testing.T, f *MigrationTestFramework, sessionID string) sql.NullTime {
	t.Helper()
	var value sql.NullTime
	require.NoError(t, f.db.QueryRowContext(context.Background(), `SELECT refresh_token_expires_at FROM user_sessions WHERE id = $1`, sessionID).Scan(&value))
	return value
}

const clientIdentityColumnsAfter062 = "service_client_identity_changes.changed_at:timestamp with time zone:NO:," +
	"service_client_identity_changes.client_id:text:NO:," +
	"service_client_identity_changes.epoch:bigint:NO:," +
	"service_client_identity_changes.service_id:uuid:NO:," +
	"thirdparty_oauth2_services.client_identity_epoch:bigint:NO:0," +
	"user_sessions.client_id_invalidated_at:timestamp with time zone:YES:," +
	"user_sessions.client_identity_epoch:bigint:YES:"

func TestClientIdentityMigrationUpDownUp(t *testing.T) {
	f := clientIdentityMigrationFixture(t)
	require.NoError(t, f.Up(t, 63))
	assert.Equal(t, clientIdentityColumnsAfter062, clientIdentityColumns(t, f))

	keys, err := f.QuerySQL(t, `SELECT string_agg(c.contype::text || ':' || pg_get_constraintdef(c.oid), ' | ' ORDER BY c.contype, pg_get_constraintdef(c.oid))
		FROM pg_constraint c WHERE c.conrelid = 'service_client_identity_changes'::regclass`)
	require.NoError(t, err)
	assert.Contains(t, keys, "p:PRIMARY KEY (service_id, epoch)")
	assert.Contains(t, keys, "f:FOREIGN KEY (service_id) REFERENCES thirdparty_oauth2_services(id) ON DELETE CASCADE")
	assert.Contains(t, keys, "c:CHECK ((epoch > 0))")
	assert.Contains(t, keys, "c:CHECK ((client_id <> ''::text))")

	t.Run("063 marks pre-existing mismatched and transitioned legacy stored-service sessions and infers no client ID", func(t *testing.T) {
		for _, tc := range []struct {
			session  string
			upstream sql.NullString
			marked   bool
		}{
			{clientIdentityMismatchedSession, sql.NullString{String: "A", Valid: true}, true},
			{clientIdentityCurrentSession, sql.NullString{String: "B", Valid: true}, false},
			{clientIdentityLegacySession, sql.NullString{}, false},
			{clientIdentityFileSession, sql.NullString{String: "X", Valid: true}, false},
			{clientIdentityRejectedSession, sql.NullString{String: "A", Valid: true}, true},
			{clientIdentityTransitionedLegacySession, sql.NullString{}, true},
			{clientIdentityTransitionedCurrentSession, sql.NullString{String: "T", Valid: true}, false},
			{clientIdentityRejectedFileSession, sql.NullString{String: "X", Valid: true}, false},
		} {
			upstream, epoch, invalidatedAt := sessionClientIdentityState(t, f, tc.session)
			assert.Equal(t, tc.upstream, upstream, tc.session)
			assert.False(t, epoch.Valid, "existing sessions read as epoch 0 (NULL): %s", tc.session)
			assert.Equal(t, tc.marked, invalidatedAt.Valid, tc.session)
		}
		epoch, err := f.QuerySQL(t, `SELECT string_agg(client_identity_epoch::text, ',') FROM thirdparty_oauth2_services`)
		require.NoError(t, err)
		assert.Equal(t, "0,0,0", epoch)
		history, err := f.CountRows(t, "service_client_identity_changes")
		require.NoError(t, err)
		assert.Zero(t, history)
	})

	t.Run("063 DOWN keeps the marker and 063 UP is idempotent", func(t *testing.T) {
		_, _, marked := sessionClientIdentityState(t, f, clientIdentityMismatchedSession)
		require.True(t, marked.Valid)
		require.NoError(t, f.Down(t, 62))
		_, _, kept := sessionClientIdentityState(t, f, clientIdentityMismatchedSession)
		assert.Equal(t, marked, kept)
		require.NoError(t, f.Up(t, 63))
		_, _, again := sessionClientIdentityState(t, f, clientIdentityMismatchedSession)
		assert.Equal(t, marked, again, "a re-run keeps the first marking time")
	})

	t.Run("history cascades with its service", func(t *testing.T) {
		require.NoError(t, f.ExecuteSQL(t, `INSERT INTO thirdparty_oauth2_services
			(id, display_name, client_id, client_secret_encrypted, credential_source, oauth2_flavor, issuer_uri, scopes)
			VALUES ('59000000-0000-0000-0000-000000000003', 'Disposable', 'D', decode('01','hex'), 'stored', 'standard', 'https://provider.example.test', '[]');
			INSERT INTO service_client_identity_changes (service_id, epoch, client_id, changed_at)
			VALUES ('59000000-0000-0000-0000-000000000003', 1, 'D', now());
			DELETE FROM thirdparty_oauth2_services WHERE id = '59000000-0000-0000-0000-000000000003';`))
		history, err := f.CountRows(t, "service_client_identity_changes")
		require.NoError(t, err)
		assert.Zero(t, history)
	})

	require.NoError(t, f.Down(t, 61))
	assert.Empty(t, clientIdentityColumns(t, f))
	require.NoError(t, f.Up(t, 63))
	assert.Equal(t, clientIdentityColumnsAfter062, clientIdentityColumns(t, f))
	version, dirty, err := f.Version(t)
	require.NoError(t, err)
	assert.Equal(t, uint(63), version)
	assert.False(t, dirty)
}

// TestClientIdentityMigrationQuiescedRollbackFailsClosed checks that 063 DOWN and 062 DOWN delete
// every session with a persisted or derived invalidation, because the previous release cannot see
// one, and that they write no refresh_token_expires_at, so a later upgrade reports no session as
// refresh_rejected that the provider never rejected.
func TestClientIdentityMigrationQuiescedRollbackFailsClosed(t *testing.T) {
	f := clientIdentityMigrationFixture(t)
	require.NoError(t, f.Up(t, 63))
	_, _, mismatchedMarker := sessionClientIdentityState(t, f, clientIdentityMismatchedSession)
	require.True(t, mismatchedMarker.Valid)
	_, _, transitionedMarker := sessionClientIdentityState(t, f, clientIdentityTransitionedLegacySession)
	require.True(t, transitionedMarker.Valid)

	// The stored client ID changed B → C → B: only history (rule (b)) invalidates the B session.
	require.NoError(t, f.ExecuteSQL(t, `INSERT INTO service_client_identity_changes (service_id, epoch, client_id, changed_at)
		VALUES ('`+clientIdentityStoredService+`', 1, 'C', now()), ('`+clientIdentityStoredService+`', 2, 'B', now());
		UPDATE thirdparty_oauth2_services SET client_identity_epoch = 2 WHERE id = '`+clientIdentityStoredService+`';`))
	_, err := f.db.ExecContext(context.Background(), `UPDATE user_sessions SET client_id_invalidated_at = $1 WHERE id = $2`,
		time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC), clientIdentityFileSession)
	require.NoError(t, err)
	_, _, currentMarker := sessionClientIdentityState(t, f, clientIdentityCurrentSession)
	require.False(t, currentMarker.Valid, "the B session must be invalidated by history only")

	require.NoError(t, f.Down(t, 62))
	require.NoError(t, f.Down(t, 61))
	assert.Empty(t, clientIdentityColumns(t, f))

	for _, tc := range []struct {
		session string
		reason  string
	}{
		{clientIdentityCurrentSession, "a history-only invalidation"},
		{clientIdentityFileSession, "a file marker"},
		{clientIdentityMismatchedSession, "a stored-client-ID mismatch"},
		{clientIdentityRejectedSession, "an invalidation with an observed rejection"},
		{clientIdentityTransitionedLegacySession, "a marked transitioned legacy session"},
		{clientIdentityLegacySession, "a session without an Established Client ID after a later change"},
	} {
		remaining, err := f.CountRows(t, "user_sessions", "id = '"+tc.session+"'")
		require.NoError(t, err)
		assert.Zero(t, remaining, "%s must be deleted: %s", tc.reason, tc.session)
	}

	assert.False(t, refreshTokenExpiresAt(t, f, clientIdentityTransitionedCurrentSession).Valid,
		"a session established with the current client ID stays usable and gets no refresh rejection")
	rejected := refreshTokenExpiresAt(t, f, clientIdentityRejectedFileSession)
	require.True(t, rejected.Valid)
	expectedRejection, err := time.Parse("2006-01-02 15:04:05-07", clientIdentityRejectedAt)
	require.NoError(t, err)
	assert.True(t, expectedRejection.Equal(rejected.Time), "an observed refresh rejection must stay unchanged")

	remaining, err := f.CountRows(t, "user_sessions")
	require.NoError(t, err)
	assert.Equal(t, int64(2), remaining, "only the two sessions without an invalidation remain")
}

// holdSessionRowLock locks one user_sessions row FOR UPDATE, as a refresh does across its
// provider call, and returns a function that commits the holding transaction once. A timer
// goroutine may call it; the cleanup waits for that commit and checks its error on the test
// goroutine.
func holdSessionRowLock(t *testing.T, f *MigrationTestFramework) func() {
	t.Helper()
	traffic, err := f.db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	_, err = traffic.ExecContext(context.Background(), `SELECT id FROM user_sessions WHERE id = $1 FOR UPDATE`, clientIdentityCurrentSession)
	require.NoError(t, err)
	var once sync.Once
	var commitErr error
	release := func() { once.Do(func() { commitErr = traffic.Commit() }) }
	t.Cleanup(func() {
		release()
		require.NoError(t, commitErr)
	})
	return release
}

func TestClientIdentityMigrationRetriesTheExclusiveLock(t *testing.T) {
	t.Run("succeeds when a session row lock ends within the retry budget", func(t *testing.T) {
		f := clientIdentityMigrationFixture(t)
		release := holdSessionRowLock(t, f)
		timer := time.AfterFunc(1500*time.Millisecond, release)
		defer timer.Stop()
		started := time.Now()
		require.NoError(t, f.Up(t, 62))
		assert.GreaterOrEqual(t, time.Since(started), time.Second, "the migration must have waited for the row lock")
		assert.Equal(t, clientIdentityColumnsAfter062, clientIdentityColumns(t, f))
	})

	t.Run("fails with lock_not_available and keeps the 061 schema when the lock outlasts the budget", func(t *testing.T) {
		f := clientIdentityMigrationFixture(t)
		release := holdSessionRowLock(t, f)
		started := time.Now()
		err := f.Up(t, 62)
		require.ErrorContains(t, err, "could not obtain lock on relation")
		elapsed := time.Since(started)
		assert.GreaterOrEqual(t, elapsed, 9*time.Second, "the migration must retry for about ten seconds")
		assert.Less(t, elapsed, 15*time.Second)
		assert.Empty(t, clientIdentityColumns(t, f), "contention must roll back every schema change")
		release()
		require.NoError(t, f.Force(t, 61))
		require.NoError(t, f.Up(t, 63))
		assert.Equal(t, clientIdentityColumnsAfter062, clientIdentityColumns(t, f))
	})
}
