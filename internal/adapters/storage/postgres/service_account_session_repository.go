package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const serviceAccountSessionColumns = `id, principal, service_id, encrypted_access_token, token_type,
access_token_expires_at, scope, encryption_context, initiated_at, created_at, updated_at,
service_account_id, service_account_version, requested_scopes`

const serviceAccountSessionMetadataColumns = `id, principal, service_id, service_account_id,
service_account_version, access_token_expires_at, updated_at`

// serviceAccountSessionRecord is the row of an agent-kind session. Agent rows never carry a
// refresh token, a callback or an upstream client identity, so none is selected.
type serviceAccountSessionRecord struct {
	ID                    id.SessionID              `db:"id"`
	Principal             id.Principal              `db:"principal"`
	ServiceID             id.ServiceID              `db:"service_id"`
	EncryptedAccessToken  []byte                    `db:"encrypted_access_token"`
	TokenType             string                    `db:"token_type"`
	AccessTokenExpiresAt  *time.Time                `db:"access_token_expires_at"`
	Scope                 pq.StringArray            `db:"scope"`
	EncryptionContext     storage.EncryptionContext `db:"encryption_context"`
	InitiatedAt           time.Time                 `db:"initiated_at"`
	CreatedAt             time.Time                 `db:"created_at"`
	UpdatedAt             time.Time                 `db:"updated_at"`
	ServiceAccountID      id.ServiceAccountID       `db:"service_account_id"`
	ServiceAccountVersion int64                     `db:"service_account_version"`
	RequestedScopes       pq.StringArray            `db:"requested_scopes"`
}

type serviceAccountSessionMetadataRecord struct {
	ID                    id.SessionID        `db:"id"`
	Principal             id.Principal        `db:"principal"`
	ServiceID             id.ServiceID        `db:"service_id"`
	ServiceAccountID      id.ServiceAccountID `db:"service_account_id"`
	ServiceAccountVersion int64               `db:"service_account_version"`
	AccessTokenExpiresAt  *time.Time          `db:"access_token_expires_at"`
	UpdatedAt             time.Time           `db:"updated_at"`
}

// The check constraint keeps requested_scopes non-NULL on agent rows; an empty array scans as a
// nil slice, so it is restored to an empty one.
func serviceAccountRecordToSession(r *serviceAccountSessionRecord) *storage.UserSession {
	accountID, version := r.ServiceAccountID, r.ServiceAccountVersion
	session := &storage.UserSession{
		ID:                    r.ID,
		PrincipalKind:         id.PrincipalKindAgent,
		Principal:             r.Principal,
		ServiceID:             r.ServiceID,
		EncryptedAccessToken:  r.EncryptedAccessToken,
		TokenType:             r.TokenType,
		AccessTokenExpiresAt:  r.AccessTokenExpiresAt,
		Scope:                 []string(r.Scope),
		EncryptionContext:     r.EncryptionContext,
		InitiatedAt:           r.InitiatedAt,
		CreatedAt:             r.CreatedAt,
		UpdatedAt:             r.UpdatedAt,
		ServiceAccountID:      &accountID,
		ServiceAccountVersion: &version,
		RequestedScopes:       []string(r.RequestedScopes),
	}
	if session.Scope == nil {
		session.Scope = []string{}
	}
	if session.RequestedScopes == nil {
		session.RequestedScopes = []string{}
	}
	return session
}

// ServiceAccountSessionRepository stores agent-kind sessions (Service Account Sessions) in
// user_sessions. It has its own column list and row scanner; human session statements are
// separate and keep their human-kind filter.
type ServiceAccountSessionRepository struct {
	adapter *Adapter
}

var (
	_ ports.ServiceAccountSessionRepository      = (*ServiceAccountSessionRepository)(nil)
	_ ports.ServiceAccountSessionSweepRepository = (*ServiceAccountSessionRepository)(nil)
)

// NewServiceAccountSessionRepository creates the repository for agent-kind sessions.
func NewServiceAccountSessionRepository(adapter *Adapter) *ServiceAccountSessionRepository {
	return &ServiceAccountSessionRepository{adapter: adapter}
}

// FindByAgentAndService returns the agent's session for the service, or not_found.
func (r *ServiceAccountSessionRepository) FindByAgentAndService(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID) (_ *storage.UserSession, err error) {
	const operation = "ServiceAccountSessionRepository.FindByAgentAndService"
	ctx, endSpan := startStorageSpan(ctx, "storage.find_by_agent_and_service.service_account_session", "FindByAgentAndService")
	defer func() { endSpan(err) }()
	if err := r.requireInput(operation, agentID, serviceID); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var rec serviceAccountSessionRecord
	if err := r.adapter.db.GetContext(queryCtx, &rec, `SELECT `+serviceAccountSessionColumns+` FROM user_sessions
		WHERE principal_kind = 'agent' AND principal = $1 AND service_id = $2`, agentID.String(), serviceID); err != nil {
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	return serviceAccountRecordToSession(&rec), nil
}

// WithLockedServiceAccountSession serializes replacement per (agent, service) with a
// transaction-scoped advisory lock keyed by kind, agent and service, so that a first insert is
// serialized as well as later updates. A stored replacement keeps the current session's ID.
func (r *ServiceAccountSessionRepository) WithLockedServiceAccountSession(ctx context.Context, agentID id.AgentID, serviceID id.ServiceID,
	replace func(context.Context, *storage.UserSession) (*storage.UserSession, error)) (_ *storage.UserSession, err error) {
	const operation = "ServiceAccountSessionRepository.WithLockedServiceAccountSession"
	lockCtx, endLockSpan := startStorageSpan(ctx, "storage.lock.service_account_session", "WithLockedServiceAccountSession")
	lockSpanEnded := false
	defer func() {
		if !lockSpanEnded {
			endLockSpan(err)
		}
	}()
	if err := r.requireInput(operation, agentID, serviceID); err != nil {
		return nil, err
	}

	acquireCtx, cancel := context.WithTimeout(lockCtx, r.adapter.timeouts.Write)
	defer cancel()
	select {
	case r.adapter.lockedSessionSlots <- struct{}{}:
		defer func() { <-r.adapter.lockedSessionSlots }()
	case <-acquireCtx.Done():
		return nil, classifyServiceAccountSessionError(operation, acquireCtx.Err())
	}
	conn, err := r.adapter.db.Connx(acquireCtx)
	if err != nil {
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	defer conn.Close() //nolint:errcheck // the close returns the connection to the pool

	tx, err := conn.BeginTxx(lockCtx, nil)
	if err != nil {
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	defer tx.Rollback() //nolint:errcheck // the rollback is a no-op after a commit, and the returned error reports the failure

	lockKey := "agent|" + agentID.String() + "|" + serviceID.String()
	if _, err := tx.ExecContext(acquireCtx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	cancel()
	var current *storage.UserSession
	var rec serviceAccountSessionRecord
	readCtx, cancelRead := context.WithTimeout(lockCtx, r.adapter.timeouts.Read)
	// FOR UPDATE holds the row until commit, so a sweep's DeleteUnchanged waits and then finds the
	// row replaced instead of removing it between this read and the update.
	err = tx.GetContext(readCtx, &rec, `SELECT `+serviceAccountSessionColumns+` FROM user_sessions
		WHERE principal_kind = 'agent' AND principal = $1 AND service_id = $2 FOR UPDATE`, agentID.String(), serviceID)
	cancelRead()
	switch {
	case err == nil:
		current = serviceAccountRecordToSession(&rec)
	case !errors.Is(err, sql.ErrNoRows):
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	lockSpanEnded = true
	endLockSpan(nil)

	var stored storage.UserSession
	if current != nil {
		stored = *current
	}
	replacement, err := replace(ctx, current)
	if err != nil {
		return nil, err
	}

	commitCtx, endCommitSpan := startStorageSpan(ctx, "storage.commit_locked.service_account_session", "WithLockedServiceAccountSession")
	defer func() { endCommitSpan(err) }()
	if replacement != nil {
		if err := validateServiceAccountSessionReplacement(operation, agentID, serviceID, replacement); err != nil {
			return nil, err
		}
		if current != nil {
			replacement.ID = stored.ID
			replacement.CreatedAt = stored.CreatedAt
			replacement.InitiatedAt = stored.InitiatedAt
		}
		if err := r.writeReplacement(commitCtx, tx, replacement, current != nil); err != nil {
			return nil, classifyServiceAccountSessionError(operation, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	if replacement == nil {
		return current, nil
	}
	return replacement, nil
}

func (r *ServiceAccountSessionRepository) writeReplacement(ctx context.Context, tx interface {
	GetContext(context.Context, any, string, ...any) error
}, session *storage.UserSession, update bool) error {
	writeCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	var stamps struct {
		CreatedAt time.Time `db:"created_at"`
		UpdatedAt time.Time `db:"updated_at"`
	}
	if update {
		if err := tx.GetContext(writeCtx, &stamps, `UPDATE user_sessions SET encrypted_access_token = $1, token_type = $2,
			access_token_expires_at = $3, scope = $4, encryption_context = $5, service_account_id = $6,
			service_account_version = $7, requested_scopes = $8, updated_at = NOW()
			WHERE principal_kind = 'agent' AND id = $9 RETURNING created_at, updated_at`,
			session.EncryptedAccessToken, session.TokenType, session.AccessTokenExpiresAt, pq.Array(nonNilScopes(session.Scope)),
			session.EncryptionContext, session.ServiceAccountID, session.ServiceAccountVersion,
			pq.Array(nonNilScopes(session.RequestedScopes)), session.ID); err != nil {
			return err
		}
	} else {
		initiatedAt := session.InitiatedAt
		if initiatedAt.IsZero() {
			initiatedAt = time.Now().UTC()
		}
		if err := tx.GetContext(writeCtx, &stamps, `INSERT INTO user_sessions (id, principal_kind, principal, service_id,
			encrypted_access_token, encrypted_refresh_token, token_type, access_token_expires_at, scope, encryption_context,
			initiated_at, created_at, updated_at, service_account_id, service_account_version, requested_scopes)
			VALUES ($1, 'agent', $2, $3, $4, NULL, $5, $6, $7, $8, $9, NOW(), NOW(), $10, $11, $12)
			RETURNING created_at, updated_at`,
			session.ID, session.Principal.String(), session.ServiceID, session.EncryptedAccessToken, session.TokenType,
			session.AccessTokenExpiresAt, pq.Array(nonNilScopes(session.Scope)), session.EncryptionContext, initiatedAt,
			session.ServiceAccountID, session.ServiceAccountVersion, pq.Array(nonNilScopes(session.RequestedScopes))); err != nil {
			return err
		}
		session.InitiatedAt = initiatedAt
	}
	session.CreatedAt, session.UpdatedAt = stamps.CreatedAt, stamps.UpdatedAt
	return nil
}

// nonNilScopes stores an empty scope set as an empty array, never NULL.
func nonNilScopes(scopes []string) []string {
	if scopes == nil {
		return []string{}
	}
	return scopes
}

func validateServiceAccountSessionReplacement(operation string, agentID id.AgentID, serviceID id.ServiceID, session *storage.UserSession) error {
	if session.PrincipalKind != id.PrincipalKindAgent || session.Principal.String() != agentID.String() || session.ServiceID != serviceID {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "a service-account session belongs to its agent and service")
	}
	if err := session.Validate(); err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "invalid service-account session")
	}
	return nil
}

// ListServiceAccountSessions returns one page of agent-kind sessions in ID order, without tokens.
func (r *ServiceAccountSessionRepository) ListServiceAccountSessions(ctx context.Context, after id.SessionID, limit int) (_ []*storage.UserSession, err error) {
	const operation = "ServiceAccountSessionRepository.ListServiceAccountSessions"
	ctx, endSpan := startStorageSpan(ctx, "storage.list.service_account_session", "ListServiceAccountSessions")
	defer func() { endSpan(err) }()
	if limit < 1 || limit > 1000 {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "limit must be between 1 and 1000")
	}
	if err := r.requireDB(operation); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var records []serviceAccountSessionMetadataRecord
	if err := r.adapter.db.SelectContext(queryCtx, &records, `SELECT `+serviceAccountSessionMetadataColumns+` FROM user_sessions
		WHERE principal_kind = 'agent' AND id > $1 ORDER BY id LIMIT $2`, after, limit); err != nil {
		return nil, classifyServiceAccountSessionError(operation, err)
	}
	sessions := make([]*storage.UserSession, 0, len(records))
	for i := range records {
		rec := &records[i]
		accountID, version := rec.ServiceAccountID, rec.ServiceAccountVersion
		sessions = append(sessions, &storage.UserSession{
			ID: rec.ID, PrincipalKind: id.PrincipalKindAgent, Principal: rec.Principal, ServiceID: rec.ServiceID,
			ServiceAccountID: &accountID, ServiceAccountVersion: &version,
			AccessTokenExpiresAt: rec.AccessTokenExpiresAt, UpdatedAt: rec.UpdatedAt,
		})
	}
	return sessions, nil
}

// DeleteUnchanged removes the session only if it still has the given updated_at.
func (r *ServiceAccountSessionRepository) DeleteUnchanged(ctx context.Context, sessionID id.SessionID, updatedAt time.Time) (_ bool, err error) {
	const operation = "ServiceAccountSessionRepository.DeleteUnchanged"
	ctx, endSpan := startStorageSpan(ctx, "storage.delete_unchanged.service_account_session", "DeleteUnchanged")
	defer func() { endSpan(err) }()
	if sessionID.IsZero() {
		return false, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "session ID is required")
	}
	if err := r.requireDB(operation); err != nil {
		return false, err
	}
	writeCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	result, err := r.adapter.db.ExecContext(writeCtx, `DELETE FROM user_sessions
		WHERE principal_kind = 'agent' AND id = $1 AND updated_at = $2`, sessionID, updatedAt)
	if err != nil {
		return false, classifyServiceAccountSessionError(operation, err)
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return false, classifyServiceAccountSessionError(operation, err)
	}
	return removed == 1, nil
}

func (r *ServiceAccountSessionRepository) requireInput(operation string, agentID id.AgentID, serviceID id.ServiceID) error {
	if agentID.IsZero() || serviceID.IsZero() {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "agent and service are required")
	}
	return r.requireDB(operation)
}

func (r *ServiceAccountSessionRepository) requireDB(operation string) error {
	if r.adapter == nil || r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	return nil
}

// classifyServiceAccountSessionError maps a driver error to a StorageError. A constraint
// violation is a validation error: the session names an account that is not of its service, an
// agent that does not exist, or a source the table forbids.
func classifyServiceAccountSessionError(operation string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation exceeded timeout")
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, pgx.ErrNoRows) {
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, fmt.Errorf("%w: %w", ports.ErrNotFound, err), "service-account session not found")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503", "23514", "23502":
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "service-account session violates a table constraint")
		case "23505":
			return storage.NewStorageError(operation, storage.ErrorKindConflict, err, "service-account session already exists")
		}
	}
	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "service-account session query failed")
}
