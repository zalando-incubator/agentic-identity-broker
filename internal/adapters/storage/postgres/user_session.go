package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/lib/pq"
)

// clientIdentitySupersededExpression is the SQL projection of storage.ClientIdentitySuperseded
// for the user_sessions row in scope. It reads the service and its change history without locks.
const clientIdentitySupersededExpression = `EXISTS (
	SELECT 1 FROM thirdparty_oauth2_services svc
	WHERE svc.id = user_sessions.service_id
		AND ((svc.credential_source = 'stored' AND user_sessions.upstream_client_id IS NOT NULL
				AND svc.client_id IS DISTINCT FROM user_sessions.upstream_client_id)
			OR EXISTS (
				SELECT 1 FROM service_client_identity_changes h
				WHERE h.service_id = user_sessions.service_id
					AND h.epoch > COALESCE(user_sessions.client_identity_epoch, 0)
					AND h.client_id IS DISTINCT FROM user_sessions.upstream_client_id)))`

// clientIdentityCurrentPredicate holds for a session without a Client-ID Invalidation.
const clientIdentityCurrentPredicate = `(user_sessions.client_id_invalidated_at IS NULL AND NOT ` + clientIdentitySupersededExpression + `)`

const userSessionColumns = `id, principal_kind, principal, service_id, callback_id, upstream_client_id,
encrypted_access_token, encrypted_refresh_token, token_type, access_token_expires_at,
refresh_token_expires_at, scope, encryption_context, initiated_at, created_at, updated_at,
COALESCE(client_identity_epoch, 0) AS client_identity_epoch, client_id_invalidated_at,
` + clientIdentitySupersededExpression + ` AS client_identity_superseded`

// listExpiringSessionsPredicate mirrors storage.SessionSweepSelection.Includes for human sessions
// without a Client-ID Invalidation. $1 is the threshold, $2 the lookahead rounded up and $4 the
// keep-alive interval, both in microseconds, and $3 is the sweep's now.
// A token that lived shorter than the lookahead is due only once its last write is at least the
// session's keep-alive interval old: $4 less $4 * (last byte of the session ID) / 512.
const listExpiringSessionsPredicate = `principal_kind = 'human' AND access_token_expires_at IS NOT NULL
  AND access_token_expires_at <= $1
  AND refresh_token_expires_at IS NULL
  AND ` + clientIdentityCurrentPredicate + `
  AND (access_token_expires_at - updated_at >= $2::bigint * interval '1 microsecond'
    OR updated_at <= $3::timestamptz - ($4::bigint - $4::bigint * get_byte(uuid_send(id), 15) / 512) * interval '1 microsecond')`

const listExpiringSessionsFirstPageQuery = `SELECT ` + userSessionColumns + ` FROM user_sessions
WHERE ` + listExpiringSessionsPredicate + `
ORDER BY access_token_expires_at, id
LIMIT $5`

const listExpiringSessionsAfterCursorQuery = `SELECT ` + userSessionColumns + ` FROM user_sessions
WHERE ` + listExpiringSessionsPredicate + `
  AND (access_token_expires_at, id) > ($5, $6)
ORDER BY access_token_expires_at, id
LIMIT $7`

// countSessionsByExpiryQuery mirrors storage.UserSession.AccessTokenExpiresBy ($1 is the
// inclusive threshold, $2 is now) and CanRefresh without reading token material.
const countSessionsByExpiryQuery = `SELECT service_id,
       CASE WHEN access_token_expires_at IS NULL THEN 'unknown'
            WHEN access_token_expires_at > $1 THEN 'after_threshold'
            WHEN access_token_expires_at > $2 THEN 'due'
            ELSE 'expired' END AS access_expiry,
       (COALESCE(octet_length(encrypted_refresh_token), 0) > 0
        AND refresh_token_expires_at IS NULL
        AND ` + clientIdentityCurrentPredicate + `) AS refresh_usable,
       COUNT(*) AS session_count
FROM user_sessions
WHERE principal_kind = 'human'
GROUP BY 1, 2, 3`

// SQL projection of NOT storage.RequiresReauthentication; both active-session reads share this
// predicate. refresh_token_expires_at holds the provider rejection time, never a predicted expiry.
const usableSessionPredicate = `(refresh_token_expires_at IS NULL
	AND ` + clientIdentityCurrentPredicate + `
	AND (access_token_expires_at IS NULL OR access_token_expires_at > NOW()
		OR COALESCE(octet_length(encrypted_refresh_token), 0) > 0))`

// userSessionRecord is an adapter-local database record struct for user_sessions.
// It maps directly to the table schema. The Scope field uses pq.StringArray to
// correctly handle PostgreSQL TEXT[] scanning via pgx/v5/stdlib — the driver
// returns TEXT[] as a string literal ("{val1,val2}") which []string cannot absorb.
type userSessionRecord struct {
	ID                    id.SessionID              `db:"id"`
	PrincipalKind         id.PrincipalKind          `db:"principal_kind"`
	Principal             id.Principal              `db:"principal"`
	ServiceID             id.ServiceID              `db:"service_id"`
	CallbackID            string                    `db:"callback_id"`
	UpstreamClientID      *string                   `db:"upstream_client_id"`
	EncryptedAccessToken  []byte                    `db:"encrypted_access_token"`
	EncryptedRefreshToken []byte                    `db:"encrypted_refresh_token"`
	TokenType             string                    `db:"token_type"`
	AccessTokenExpiresAt  *time.Time                `db:"access_token_expires_at"`
	RefreshRejectedAt     *time.Time                `db:"refresh_token_expires_at"`
	Scope                 pq.StringArray            `db:"scope"`
	EncryptionContext     storage.EncryptionContext `db:"encryption_context"`
	InitiatedAt           time.Time                 `db:"initiated_at"`
	CreatedAt             time.Time                 `db:"created_at"`
	UpdatedAt             time.Time                 `db:"updated_at"`
	ClientIdentityEpoch   int64                     `db:"client_identity_epoch"`
	ClientIDInvalidatedAt *time.Time                `db:"client_id_invalidated_at"`
	Superseded            bool                      `db:"client_identity_superseded"`
}

// lockedUserSessionRecord is the post-lock read of WithLockedSession: the session and the
// service state that a file-detected comparison depends on.
type lockedUserSessionRecord struct {
	userSessionRecord
	ServiceVersion          int64   `db:"service_version"`
	ServiceCredentialSource string  `db:"service_credential_source"`
	ServiceCanonicalID      *string `db:"service_canonical_id"`
}

type userSessionSummaryRecord struct {
	ID                   id.SessionID   `db:"id"`
	ServiceID            id.ServiceID   `db:"service_id"`
	TokenType            string         `db:"token_type"`
	Scope                pq.StringArray `db:"scope"`
	InitiatedAt          time.Time      `db:"initiated_at"`
	AccessTokenExpiresAt *time.Time     `db:"access_token_expires_at"`
	RefreshRejectedAt    *time.Time     `db:"refresh_token_expires_at"`
	HasRefreshToken      bool           `db:"has_refresh_token"`
	ClientIDInvalidated  bool           `db:"client_id_invalidated"`
}

func recordToSession(r *userSessionRecord) *storage.UserSession {
	s := &storage.UserSession{
		ID:                    r.ID,
		PrincipalKind:         r.PrincipalKind,
		Principal:             r.Principal,
		ServiceID:             r.ServiceID,
		CallbackID:            r.CallbackID,
		EncryptedAccessToken:  r.EncryptedAccessToken,
		EncryptedRefreshToken: r.EncryptedRefreshToken,
		TokenType:             r.TokenType,
		AccessTokenExpiresAt:  r.AccessTokenExpiresAt,
		RefreshRejectedAt:     r.RefreshRejectedAt,
		Scope:                 []string(r.Scope),
		EncryptionContext:     r.EncryptionContext,
		InitiatedAt:           r.InitiatedAt,
		CreatedAt:             r.CreatedAt,
		UpdatedAt:             r.UpdatedAt,

		ClientIdentityEpoch:      r.ClientIdentityEpoch,
		ClientIDInvalidatedAt:    r.ClientIDInvalidatedAt,
		ClientIdentitySuperseded: r.Superseded,
	}
	if r.UpstreamClientID != nil {
		clientID := id.ClientID(*r.UpstreamClientID)
		s.UpstreamClientID = &clientID
	}
	if s.Scope == nil {
		s.Scope = []string{}
	}
	return s
}

// errRejectedInput marks input that the session repository rejects before it queries PostgreSQL.
var errRejectedInput = errors.New("rejected input")

// rejectedInputError is input that a session repository method rejects. Its message and the error
// it wraps are those of the rejection, so callers see the same error as without the wrapper.
type rejectedInputError struct{ err error }

func rejectInput(err error) error { return rejectedInputError{err: err} }

func (e rejectedInputError) Error() string { return e.err.Error() }

func (e rejectedInputError) Unwrap() []error { return []error{e.err, errRejectedInput} }

// sessionSpanResult is the result that a session repository span records. Rejected input is a
// validation outcome, as a StorageError of kind validation is in the other repositories.
func sessionSpanResult(err error) error {
	return handledAs(err, storage.ErrorKindValidation, errRejectedInput)
}

// PostgresUserSessionRepository is a PostgreSQL implementation of UserSessionRepository.
type PostgresUserSessionRepository struct {
	adapter *Adapter
}

var _ ports.UserSessionExpiryRepository = (*PostgresUserSessionRepository)(nil)
var _ ports.UserSessionHealthRepository = (*PostgresUserSessionRepository)(nil)

// NewUserSessionRepository creates a new PostgreSQL user session repository.
func NewUserSessionRepository(adapter *Adapter) *PostgresUserSessionRepository {
	return &PostgresUserSessionRepository{adapter: adapter}
}

// Create creates a new user session with upsert semantics.
func (r *PostgresUserSessionRepository) Create(ctx context.Context, session *storage.UserSession) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.create.user_session", "Create")
	defer func() { endSpan(sessionSpanResult(err)) }()

	_, err = r.create(ctx, session, true)
	return err
}

func (r *PostgresUserSessionRepository) CreateIfAbsent(ctx context.Context, session *storage.UserSession) (_ *storage.UserSession, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.create_if_absent.user_session", "CreateIfAbsent")
	defer func() { endSpan(sessionSpanResult(err)) }()

	return r.create(ctx, session, false)
}

func (r *PostgresUserSessionRepository) create(ctx context.Context, session *storage.UserSession, replace bool) (*storage.UserSession, error) {
	if session == nil {
		return nil, rejectInput(errors.New("session cannot be nil"))
	}
	if session.PrincipalKind != id.PrincipalKindHuman {
		return nil, storage.NewStorageError("Create", storage.ErrorKindValidation, nil, "session principal kind must be human")
	}
	if err := session.Validate(); err != nil {
		return nil, rejectInput(err)
	}

	if session.ID.IsZero() {
		session.ID = id.NewSessionID()
	}
	var upstreamClientID *string
	if session.UpstreamClientID != nil {
		clientID := session.UpstreamClientID.String()
		upstreamClientID = &clientID
	}

	// The share lock serializes issuer and audience checks with provider updates,
	// which take the service row's exclusive lock before counting sessions.
	const insertQuery = `
		INSERT INTO user_sessions (
			id, principal_kind, principal, service_id, encrypted_access_token, encrypted_refresh_token,
			token_type, access_token_expires_at, refresh_token_expires_at, scope,
			encryption_context, initiated_at, created_at, updated_at, callback_id, upstream_client_id,
			client_identity_epoch, client_id_invalidated_at
		)
		SELECT $1, 'human', $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $18, $19
		FROM thirdparty_oauth2_services AS service
		WHERE service.id = $3
			AND ((service.resource_url IS NULL AND $16::text = '' AND $17::text = '')
				OR (service.resource_url IS NOT NULL AND $16::text <> '' AND $17::text <> ''
					AND service.issuer_uri = $16::text AND service.authorization_params ->> 'resource' = $17::text))
		FOR SHARE OF service
		ON CONFLICT (principal_kind, principal, service_id)
	`
	query := insertQuery + `DO NOTHING`
	if replace {
		query = insertQuery + `DO UPDATE SET
			upstream_client_id = EXCLUDED.upstream_client_id,
			encrypted_access_token = EXCLUDED.encrypted_access_token,
			encrypted_refresh_token = EXCLUDED.encrypted_refresh_token,
			token_type = EXCLUDED.token_type,
			access_token_expires_at = EXCLUDED.access_token_expires_at,
			refresh_token_expires_at = EXCLUDED.refresh_token_expires_at,
			scope = EXCLUDED.scope,
			encryption_context = EXCLUDED.encryption_context,
			callback_id = EXCLUDED.callback_id,
			client_identity_epoch = EXCLUDED.client_identity_epoch,
			client_id_invalidated_at = EXCLUDED.client_id_invalidated_at,
			updated_at = NOW()
	`
	}

	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	result, err := r.adapter.db.ExecContext(execCtx, query,
		session.ID, session.Principal, session.ServiceID,
		session.EncryptedAccessToken, session.EncryptedRefreshToken,
		session.TokenType, session.AccessTokenExpiresAt, session.RefreshRejectedAt,
		pq.Array(session.Scope), session.EncryptionContext,
		session.InitiatedAt, session.CreatedAt, session.UpdatedAt,
		session.CallbackID, upstreamClientID, session.ExpectedIssuerURI, session.ExpectedResource,
		session.ClientIdentityEpoch, session.ClientIDInvalidatedAt,
	)
	if err != nil {
		return nil, r.wrapError(err, "Create")
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, r.wrapError(err, "Create")
	}
	if rows == 0 {
		operation := "CreateIfAbsent"
		if replace {
			operation = "Create"
		}
		// INSERT ... SELECT inserts nothing for a missing service, a stale provider
		// expectation, or (without replace) an existing session.
		var probe struct {
			ServiceExists   bool `db:"service_exists"`
			ProviderMatches bool `db:"provider_matches"`
		}
		readCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
		err = r.adapter.db.GetContext(readCtx, &probe, `SELECT
			EXISTS (SELECT 1 FROM thirdparty_oauth2_services WHERE id = $1) AS service_exists,
			EXISTS (
				SELECT 1 FROM thirdparty_oauth2_services
				WHERE id = $1 AND ((resource_url IS NULL AND $2::text = '' AND $3::text = '')
					OR (resource_url IS NOT NULL AND $2::text <> '' AND $3::text <> ''
						AND issuer_uri = $2::text AND authorization_params ->> 'resource' = $3::text))
			) AS provider_matches`, session.ServiceID, session.ExpectedIssuerURI, session.ExpectedResource)
		cancel()
		if err != nil {
			return nil, r.wrapError(err, operation)
		}
		if !probe.ServiceExists {
			return nil, storage.NewStorageError(operation, storage.ErrorKindNotFound, nil, "service not found")
		}
		if replace || !probe.ProviderMatches {
			return nil, storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "service issuer, audience, or source changed")
		}
		winner, err := r.FindByPrincipalAndService(ctx, session.Principal, session.ServiceID)
		if err != nil {
			return nil, err
		}
		if winner == nil {
			return nil, storage.NewStorageError("CreateIfAbsent", storage.ErrorKindConflict, nil, "session no longer exists")
		}
		return winner, nil
	}
	return session, nil
}

// Get retrieves a session by ID.
func (r *PostgresUserSessionRepository) Get(ctx context.Context, sessionID id.SessionID) (_ *storage.UserSession, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get.user_session", "Get")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if sessionID.IsZero() {
		return nil, rejectInput(errors.New("session ID cannot be empty"))
	}

	var rec userSessionRecord
	query := `SELECT ` + userSessionColumns + ` FROM user_sessions WHERE principal_kind = 'human' AND id = $1`

	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	err = r.adapter.db.GetContext(queryCtx, &rec, query, sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, err, "session not found")
	}
	if err != nil {
		return nil, r.wrapError(err, "Get")
	}
	return recordToSession(&rec), nil
}

// FindByPrincipalAndService retrieves the session for a principal and service.
func (r *PostgresUserSessionRepository) FindByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (_ *storage.UserSession, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.find_by_principal_and_service.user_session", "FindByPrincipalAndService")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if principal.IsZero() || serviceID.IsZero() {
		return nil, rejectInput(errors.New("principal and serviceID required"))
	}

	var rec userSessionRecord
	query := `SELECT ` + userSessionColumns + ` FROM user_sessions WHERE principal_kind = 'human' AND principal = $1 AND service_id = $2`

	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	err = r.adapter.db.GetContext(queryCtx, &rec, query, principal, serviceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // Not found is not an error
	}
	if err != nil {
		return nil, r.wrapError(err, "FindByPrincipalAndService")
	}
	return recordToSession(&rec), nil
}

// WithLockedSession re-reads one session under a row lock and commits token changes atomically.
// A new callback generation may also replace the established upstream client identity.
//
// The refresh calls the provider, so it runs between the lock span and the commit span, with the
// caller's context. Its duration and its errors are not part of a storage span.
func (r *PostgresUserSessionRepository) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (_ *storage.UserSession, err error) {
	lockCtx, endLockSpan := startStorageSpan(ctx, "storage.lock.user_session", "WithLockedSession")
	lockSpanEnded := false
	defer func() {
		if !lockSpanEnded {
			endLockSpan(sessionSpanResult(err))
		}
	}()

	if principal.IsZero() || serviceID.IsZero() {
		return nil, rejectInput(errors.New("principal and serviceID required"))
	}
	if r.adapter.db == nil {
		return nil, storage.NewStorageError("WithLockedSession", storage.ErrorKindConnection, nil, "database not initialized")
	}

	acquireCtx, cancel := context.WithTimeout(lockCtx, r.adapter.timeouts.Write)
	defer cancel()
	// Bound every trigger before it can occupy the shared pool, including retry waits.
	select {
	case r.adapter.lockedSessionSlots <- struct{}{}:
		defer func() { <-r.adapter.lockedSessionSlots }()
	case <-acquireCtx.Done():
		return nil, r.wrapError(acquireCtx.Err(), "WithLockedSession")
	}
	conn, err := r.adapter.db.Connx(acquireCtx)
	cancel()
	if err != nil {
		return nil, r.wrapError(err, "WithLockedSession")
	}
	defer conn.Close() //nolint:errcheck // the close returns the connection to the pool

	tx, err := conn.BeginTxx(lockCtx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, r.wrapError(err, "WithLockedSession")
	}
	defer tx.Rollback() //nolint:errcheck // the rollback is a no-op after a commit, and the returned error reports the failure

	var rec *lockedUserSessionRecord
	// The lock and the read are separate statements: under READ COMMITTED, the second statement
	// takes a new snapshot after the lock is held, so it sees every client-identity change that
	// committed while this call waited for the row.
	var lockedRow userSessionRecord
	readCtx, cancel := context.WithTimeout(lockCtx, r.adapter.timeouts.Read)
	err = tx.GetContext(readCtx, &lockedRow, `SELECT id FROM user_sessions WHERE principal_kind = 'human' AND principal = $1 AND service_id = $2 FOR UPDATE OF user_sessions`, principal, serviceID)
	if err == nil {
		var locked lockedUserSessionRecord
		err = tx.GetContext(readCtx, &locked, `SELECT `+userSessionColumns+`,
			(SELECT version FROM thirdparty_oauth2_services WHERE id = user_sessions.service_id) AS service_version,
			(SELECT credential_source FROM thirdparty_oauth2_services WHERE id = user_sessions.service_id) AS service_credential_source,
			(SELECT canonical_id FROM thirdparty_oauth2_services WHERE id = user_sessions.service_id) AS service_canonical_id
			FROM user_sessions WHERE id = $1`, lockedRow.ID)
		rec = &locked
	}
	cancel()
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, r.wrapError(err, "WithLockedSession")
	}
	lockSpanEnded = true
	endLockSpan(nil)

	session := recordToSession(&rec.userSessionRecord)
	session.LockedService = &storage.LockedServiceState{
		Version: rec.ServiceVersion, CredentialSource: model.CredentialSource(rec.ServiceCredentialSource), CanonicalID: rec.ServiceCanonicalID,
	}
	upstreamClientID := session.UpstreamClientID
	updated, err := refresh(ctx, session)
	if err != nil {
		return nil, err
	}
	if session.PrincipalKind != id.PrincipalKindHuman || session.ID != rec.ID || session.Principal != rec.Principal || session.ServiceID != rec.ServiceID {
		return nil, storage.NewStorageError("WithLockedSession", storage.ErrorKindValidation, nil, "locked session ownership cannot change")
	}
	newGeneration := session.CallbackID != rec.CallbackID
	if !newGeneration {
		session.UpstreamClientID = upstreamClientID
		if upstreamClientID != nil {
			*upstreamClientID = id.ClientID(*rec.UpstreamClientID)
		}
		session.ClientIdentityEpoch = rec.ClientIdentityEpoch
		if rec.ClientIDInvalidatedAt != nil {
			storedAt := *rec.ClientIDInvalidatedAt
			session.ClientIDInvalidatedAt = &storedAt
		}
	}
	if updated {
		if err := session.Validate(); err != nil {
			return nil, err
		}
	}

	commitCtx, endCommitSpan := startStorageSpan(ctx, "storage.commit_locked.user_session", "WithLockedSession")
	defer func() { endCommitSpan(sessionSpanResult(err)) }()
	if updated {
		writeCtx, cancel := context.WithTimeout(commitCtx, r.adapter.timeouts.Write)
		_, err = tx.ExecContext(writeCtx, `UPDATE user_sessions SET encrypted_access_token = $1, encrypted_refresh_token = $2,
			access_token_expires_at = $3, refresh_token_expires_at = $4, token_type = $5, scope = $6,
			encryption_context = $7, updated_at = $8, callback_id = $9, upstream_client_id = $10,
			client_identity_epoch = $11, client_id_invalidated_at = $12 WHERE principal_kind = 'human' AND id = $13`,
			session.EncryptedAccessToken, session.EncryptedRefreshToken, session.AccessTokenExpiresAt,
			session.RefreshRejectedAt, session.TokenType, pq.Array(session.Scope), session.EncryptionContext,
			session.UpdatedAt, session.CallbackID, session.UpstreamClientID,
			session.ClientIdentityEpoch, session.ClientIDInvalidatedAt, session.ID)
		if err == nil && newGeneration {
			err = tx.GetContext(writeCtx, &session.ClientIdentitySuperseded, `SELECT `+clientIdentitySupersededExpression+` FROM user_sessions WHERE id = $1`, session.ID)
		}
		cancel()
		if err != nil {
			return nil, r.wrapError(err, "WithLockedSession")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, r.wrapError(err, "WithLockedSession")
	}
	return session, nil
}

// ListByPrincipal retrieves all sessions for a principal, including those that require reauthentication.
// Used for user-visible session lists.
func (r *PostgresUserSessionRepository) ListByPrincipal(ctx context.Context, principal id.Principal) (_ []*storage.UserSession, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list_by_principal.user_session", "ListByPrincipal")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if principal.IsZero() {
		return nil, rejectInput(errors.New("principal required"))
	}

	var records []*userSessionRecord
	query := `SELECT ` + userSessionColumns + ` FROM user_sessions WHERE principal_kind = 'human' AND principal = $1 ORDER BY created_at DESC`

	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	err = r.adapter.db.SelectContext(queryCtx, &records, query, principal)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, r.wrapError(err, "ListByPrincipal")
	}
	sessions := make([]*storage.UserSession, len(records))
	for i, rec := range records {
		sessions[i] = recordToSession(rec)
	}
	return sessions, nil
}

func (r *PostgresUserSessionRepository) ListSummariesByPrincipal(ctx context.Context, principal id.Principal) (_ []*storage.UserSessionSummary, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list_summaries_by_principal.user_session", "ListSummariesByPrincipal")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if principal.IsZero() {
		return nil, rejectInput(errors.New("principal required"))
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var records []userSessionSummaryRecord
	err = r.adapter.db.SelectContext(queryCtx, &records, `SELECT id, service_id, token_type, scope, initiated_at,
		access_token_expires_at, refresh_token_expires_at,
		COALESCE(octet_length(encrypted_refresh_token), 0) > 0 AS has_refresh_token,
		NOT `+clientIdentityCurrentPredicate+` AS client_id_invalidated
		FROM user_sessions WHERE principal_kind = 'human' AND principal = $1 ORDER BY created_at DESC`, principal)
	if err != nil {
		return nil, r.wrapError(err, "ListSummariesByPrincipal")
	}
	summaries := make([]*storage.UserSessionSummary, 0, len(records))
	for _, record := range records {
		session := storage.UserSession{
			ID: record.ID, ServiceID: record.ServiceID, TokenType: record.TokenType,
			Scope: []string(record.Scope), InitiatedAt: record.InitiatedAt,
			AccessTokenExpiresAt: record.AccessTokenExpiresAt, RefreshRejectedAt: record.RefreshRejectedAt,
		}
		if session.Scope == nil {
			session.Scope = []string{}
		}
		summary := storage.NewUserSessionSummary(&session, "", 0)
		summary.HasRefreshToken = record.HasRefreshToken
		summary.SetRequiresReauthentication(storage.RequiresReauthentication(record.AccessTokenExpiresAt, record.RefreshRejectedAt != nil, record.ClientIDInvalidated, record.HasRefreshToken))
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

func (r *PostgresUserSessionRepository) ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) (_ []id.ServiceID, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list_active_services_by_principal.user_session", "ListActiveServiceIDsByPrincipal")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if principal.IsZero() {
		return nil, rejectInput(errors.New("principal required"))
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	ids := make([]id.ServiceID, 0)
	err = r.adapter.db.SelectContext(queryCtx, &ids, `SELECT service_id FROM user_sessions WHERE principal_kind = 'human' AND principal = $1
		AND `+usableSessionPredicate+` ORDER BY created_at DESC`, principal)
	if err != nil {
		return nil, r.wrapError(err, "ListActiveServiceIDsByPrincipal")
	}
	return ids, nil
}

// ListActiveByPrincipal retrieves only sessions that do not require reauthentication.
// Used for FR-020 consent submission validation.
func (r *PostgresUserSessionRepository) ListActiveByPrincipal(ctx context.Context, principal id.Principal) (_ []*storage.UserSession, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list_active_by_principal.user_session", "ListActiveByPrincipal")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if principal.IsZero() {
		return nil, rejectInput(errors.New("principal required"))
	}

	var records []*userSessionRecord
	query := `SELECT ` + userSessionColumns + ` FROM user_sessions WHERE principal_kind = 'human' AND principal = $1 AND ` + usableSessionPredicate + ` ORDER BY created_at DESC`

	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	err = r.adapter.db.SelectContext(queryCtx, &records, query, principal)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, r.wrapError(err, "ListActiveByPrincipal")
	}
	sessions := make([]*storage.UserSession, len(records))
	for i, rec := range records {
		sessions[i] = recordToSession(rec)
	}
	return sessions, nil
}

// listExpiringSessionsArgs binds $1 through $4 of listExpiringSessionsPredicate. Stored times have
// microsecond precision, so rounding the lookahead up compares a lifetime with it as Includes does.
func listExpiringSessionsArgs(selection storage.SessionSweepSelection) []any {
	lookahead := (selection.Lookahead + time.Microsecond - time.Nanosecond).Microseconds()
	return []any{selection.Threshold, lookahead, selection.Now, selection.KeepAlive.Microseconds()}
}

// ListExpiringSessions lists sessions due for the admin sweep.
func (r *PostgresUserSessionRepository) ListExpiringSessions(ctx context.Context, selection storage.SessionSweepSelection, cursor storage.SessionExpiryCursor, limit int) (_ []*storage.UserSession, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list_expiring.user_session", "ListExpiringSessions")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if limit < 1 || limit > 1000 {
		return nil, storage.NewStorageError("ListExpiringSessions", storage.ErrorKindValidation, nil, "limit must be between 1 and 1000")
	}
	if cursor.ID.IsZero() && !cursor.AccessTokenExpiresAt.IsZero() {
		return nil, storage.NewStorageError("ListExpiringSessions", storage.ErrorKindValidation, nil, "cursor expiry requires a session ID")
	}

	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	var records []userSessionRecord
	args := listExpiringSessionsArgs(selection)
	if cursor.ID.IsZero() {
		err = r.adapter.db.SelectContext(queryCtx, &records, listExpiringSessionsFirstPageQuery, append(args, limit)...)
	} else {
		err = r.adapter.db.SelectContext(queryCtx, &records, listExpiringSessionsAfterCursorQuery, append(args, cursor.AccessTokenExpiresAt, cursor.ID, limit)...)
	}
	if err != nil {
		return nil, r.wrapError(err, "ListExpiringSessions")
	}

	sessions := make([]*storage.UserSession, len(records))
	for i := range records {
		sessions[i] = recordToSession(&records[i])
	}
	return sessions, nil
}

// Delete deletes a session by ID.
func (r *PostgresUserSessionRepository) Delete(ctx context.Context, sessionID id.SessionID) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.delete.user_session", "Delete")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if sessionID.IsZero() {
		return rejectInput(errors.New("session ID cannot be empty"))
	}

	query := `DELETE FROM user_sessions WHERE principal_kind = 'human' AND id = $1`
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	_, err = r.adapter.db.ExecContext(execCtx, query, sessionID)
	if err != nil {
		return r.wrapError(err, "Delete")
	}
	return nil
}

// DeleteByPrincipalAndService deletes the session for a principal and service.
func (r *PostgresUserSessionRepository) DeleteByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.delete_by_principal_and_service.user_session", "DeleteByPrincipalAndService")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if principal.IsZero() || serviceID.IsZero() {
		return rejectInput(errors.New("principal and serviceID required"))
	}

	query := `DELETE FROM user_sessions WHERE principal_kind = 'human' AND principal = $1 AND service_id = $2`
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	_, err = r.adapter.db.ExecContext(execCtx, query, principal, serviceID)
	if err != nil {
		return r.wrapError(err, "DeleteByPrincipalAndService")
	}
	return nil
}

// CountByService counts sessions referencing a service.
func (r *PostgresUserSessionRepository) CountByService(ctx context.Context, serviceID id.ServiceID) (_ int, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.count_by_service.user_session", "CountByService")
	defer func() { endSpan(sessionSpanResult(err)) }()

	if serviceID.IsZero() {
		return 0, rejectInput(errors.New("serviceID required"))
	}

	var count int
	query := `SELECT COUNT(*) FROM user_sessions WHERE service_id = $1`

	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	err = r.adapter.db.GetContext(queryCtx, &count, query, serviceID)
	if err != nil {
		return 0, r.wrapError(err, "CountByService")
	}
	return count, nil
}

type sessionExpiryGroupRecord struct {
	ServiceID     id.ServiceID `db:"service_id"`
	AccessExpiry  string       `db:"access_expiry"`
	RefreshUsable bool         `db:"refresh_usable"`
	Count         int          `db:"session_count"`
}

// CountSessionsByExpiry groups stored sessions by service, access-expiry class, and refresh usability.
// The caller bounds the scan (token_refresh.health_metrics.query_timeout), so the adapter's
// steady-state read timeout is not applied on top of it.
func (r *PostgresUserSessionRepository) CountSessionsByExpiry(ctx context.Context, threshold, now time.Time) (_ []storage.SessionExpiryGroup, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.count_by_expiry.user_session", "CountSessionsByExpiry")
	defer func() { endSpan(sessionSpanResult(err)) }()

	const operation = "CountSessionsByExpiry"
	var records []sessionExpiryGroupRecord
	if err := r.adapter.db.SelectContext(ctx, &records, countSessionsByExpiryQuery, threshold, now); err != nil {
		return nil, r.wrapError(err, operation)
	}

	groups := make([]storage.SessionExpiryGroup, 0, len(records))
	for _, record := range records {
		class := storage.AccessExpiryClass(record.AccessExpiry)
		switch class {
		case storage.AccessExpiryUnknown, storage.AccessExpiryAfterThreshold, storage.AccessExpiryDue, storage.AccessExpiryExpired:
		default:
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, nil, "unexpected access expiry class")
		}
		groups = append(groups, storage.SessionExpiryGroup{
			ServiceID: record.ServiceID, AccessExpiry: class, RefreshUsable: record.RefreshUsable, Count: record.Count,
		})
	}
	return groups, nil
}

// Helper function to wrap errors into StorageError
func (r *PostgresUserSessionRepository) wrapError(err error, operation string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, err, "not found")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "timeout")
	}
	return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, err.Error())
}
