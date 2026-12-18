package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const agentGrantColumns = `id, principal_kind, principal, agent_id, valid_until,
	granted_permission_sets, version, created_at, updated_at`

// AgentGrantRepository persists agent-kind self-grants in PostgreSQL.
type AgentGrantRepository struct {
	adapter *Adapter
}

var _ ports.AgentGrantRepository = (*AgentGrantRepository)(nil)
var _ ports.AgentGrantAgentReader = (*AgentRepository)(nil)

func NewAgentGrantRepository(adapter *Adapter) *AgentGrantRepository {
	return &AgentGrantRepository{adapter: adapter}
}

func (r *AgentGrantRepository) requireDB(operation string) error {
	if r.adapter == nil || r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	return nil
}

func classifyAgentGrantError(operation string, err error, conditional bool) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation exceeded timeout")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return storage.NewStorageError(operation, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch, "agent grant version mismatch")
		case "23503", "23514":
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "agent grant violates a table constraint")
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		if conditional {
			return storage.NewStorageError(operation, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch, "agent grant version mismatch")
		}
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "agent grant not found")
	}
	return agentGrantConnectionError(operation, err)
}

func agentGrantConnectionError(operation string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation exceeded timeout")
	}
	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "agent grant query failed")
}

func scanAgentGrant(row *sql.Row, operation string, conditional bool) (*storage.UserGrant, error) {
	var grant storage.UserGrant
	var selections []byte
	if err := row.Scan(&grant.ID, &grant.PrincipalKind, &grant.Principal, &grant.AgentID, &grant.ValidUntil,
		&selections, &grant.Version, &grant.CreatedAt, &grant.UpdatedAt); err != nil {
		return nil, classifyAgentGrantError(operation, err, conditional)
	}
	if err := json.Unmarshal(selections, &grant.GrantedPermissionSets); err != nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "stored agent grant selections are invalid")
	}
	grant.CreatedAt = grant.CreatedAt.UTC()
	grant.UpdatedAt = grant.UpdatedAt.UTC()
	grant.ValidUntil = utcTimePtr(grant.ValidUntil)
	return &grant, nil
}

func (r *AgentGrantRepository) Get(ctx context.Context, agentID id.AgentID) (_ *storage.UserGrant, err error) {
	const operation = "AgentGrantRepository.Get"
	ctx, endSpan := startStorageSpan(ctx, "storage.get.agent_grant", "Get")
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	return scanAgentGrant(r.adapter.db.QueryRowContext(queryCtx, `SELECT `+agentGrantColumns+`
		FROM user_grants WHERE agent_id = $1 AND principal_kind = 'agent' AND principal = agent_id::text`, agentID), operation, false)
}

func (r *AgentGrantRepository) Save(ctx context.Context, grant *storage.UserGrant, expected *storage.GrantRevision) (_ bool, err error) {
	const operation = "AgentGrantRepository.Save"
	ctx, endSpan := startStorageSpan(ctx, "storage.save.agent_grant", "Save")
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return false, err
	}
	if grant == nil || grant.PrincipalKind != id.PrincipalKindAgent {
		return false, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "grant must have agent principal kind")
	}
	if err := grant.ValidateForCreate(); err != nil {
		return false, storage.NewStorageError(operation, storage.ErrorKindValidation, err, "agent grant validation failed")
	}
	entries := grant.GrantedPermissionSets
	if entries == nil {
		// Views over user_grants expand this column as a JSON array; JSON null would break them.
		entries = []storage.GrantedPermissionSetEntry{}
	}
	selections, err := json.Marshal(entries)
	if err != nil {
		return false, storage.NewStorageError(operation, storage.ErrorKindValidation, err, "invalid agent grant selections")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTx(execCtx, nil)
	if err != nil {
		return false, classifyAgentGrantError(operation, err, expected != nil)
	}
	defer func() { _ = tx.Rollback() }()
	var saved *storage.UserGrant
	now := time.Now().UTC()
	if expected == nil {
		saved, err = scanAgentGrant(tx.QueryRowContext(execCtx, `INSERT INTO user_grants
			(id, principal_kind, principal, agent_id, valid_until, granted_permission_sets, version, created_at, updated_at)
			VALUES ($1, 'agent', $2, $3, $4, $5, 1, $6, $6) RETURNING `+agentGrantColumns,
			id.NewGrantID(), grant.Principal, grant.AgentID, utcTimePtr(grant.ValidUntil), selections, now), operation, false)
	} else {
		saved, err = scanAgentGrant(tx.QueryRowContext(execCtx, `UPDATE user_grants
			SET valid_until = $2, granted_permission_sets = $3, version = version + 1, updated_at = $4
			WHERE agent_id = $1 AND principal_kind = 'agent' AND principal = agent_id::text AND id = $5 AND version = $6
			RETURNING `+agentGrantColumns,
			grant.AgentID, utcTimePtr(grant.ValidUntil), selections, now, expected.GrantID, expected.Version), operation, true)
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, agentGrantConnectionError(operation, err)
	}
	*grant = *saved
	return expected == nil, nil
}

func (r *AgentGrantRepository) Delete(ctx context.Context, agentID id.AgentID, expected *storage.GrantRevision) (_ *storage.UserGrant, err error) {
	const operation = "AgentGrantRepository.Delete"
	ctx, endSpan := startStorageSpan(ctx, "storage.delete.agent_grant", "Delete")
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return nil, err
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTx(execCtx, nil)
	if err != nil {
		return nil, classifyAgentGrantError(operation, err, expected != nil)
	}
	defer func() { _ = tx.Rollback() }()
	query := `DELETE FROM user_grants WHERE agent_id = $1 AND principal_kind = 'agent' AND principal = agent_id::text`
	args := []any{agentID}
	if expected != nil {
		query += ` AND id = $2 AND version = $3`
		args = append(args, expected.GrantID, expected.Version)
	}
	deleted, err := scanAgentGrant(tx.QueryRowContext(execCtx, query+` RETURNING `+agentGrantColumns, args...), operation, expected != nil)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, agentGrantConnectionError(operation, err)
	}
	return deleted, nil
}
