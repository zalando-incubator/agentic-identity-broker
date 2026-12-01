package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var _ ports.AgentGrantRepository = (*AgentGrantRepository)(nil)

const (
	agentGrantKindUniqueConstraint     = "uq_user_grants_kind_principal_agent"
	agentGrantBindingAccountConstraint = "fk_agent_grant_bindings_account"
)

// selectAgentGrantQuery returns one row per binding, or one row with NULL binding columns for a
// grant without bindings. The inner join keeps the agent_grants row lockable.
const selectAgentGrantQuery = `SELECT ug.id, ug.principal, ug.principal_kind, ug.agent_id, ug.valid_until,
	ug.granted_permission_sets, ug.created_at, ug.updated_at, ag.version,
	b.service_id AS binding_service_id, b.service_account_id AS binding_service_account_id
FROM user_grants ug
JOIN agent_grants ag ON ag.grant_id = ug.id
LEFT JOIN agent_grant_service_account_bindings b ON b.grant_id = ug.id
WHERE ug.principal_kind = 'agent' AND ug.principal = $1 AND ug.agent_id = $2`

// AgentGrantRepository stores agent grants in PostgreSQL: a user_grants row of principal kind
// agent, its agent_grants version row and its binding rows.
type AgentGrantRepository struct {
	adapter *Adapter
}

// NewAgentGrantRepository creates a PostgreSQL agent-grant repository.
func NewAgentGrantRepository(adapter *Adapter) *AgentGrantRepository {
	return &AgentGrantRepository{adapter: adapter}
}

type agentGrantRow struct {
	ID                    id.GrantID            `db:"id"`
	Principal             id.Principal          `db:"principal"`
	PrincipalKind         storage.PrincipalKind `db:"principal_kind"`
	AgentID               id.AgentID            `db:"agent_id"`
	ValidUntil            *time.Time            `db:"valid_until"`
	GrantedPermissionSets []byte                `db:"granted_permission_sets"`
	CreatedAt             time.Time             `db:"created_at"`
	UpdatedAt             time.Time             `db:"updated_at"`
	Version               int64                 `db:"version"`
	BindingServiceID      id.ServiceID          `db:"binding_service_id"`
	BindingAccountID      id.ServiceAccountID   `db:"binding_service_account_id"`
}

// agentGrantFromRows assembles the grant from the joined rows; nil rows mean no grant.
func agentGrantFromRows(operation string, rows []agentGrantRow) (*storage.AgentGrant, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	first := rows[0]
	grant := &storage.AgentGrant{
		Grant: storage.UserGrant{
			ID: first.ID, Principal: first.Principal, PrincipalKind: first.PrincipalKind, AgentID: first.AgentID,
			CreatedAt: first.CreatedAt.UTC(), UpdatedAt: first.UpdatedAt.UTC(),
		},
		Bindings: []storage.ServiceAccountBinding{},
		Version:  first.Version,
	}
	if first.ValidUntil != nil {
		validUntil := first.ValidUntil.UTC()
		grant.Grant.ValidUntil = &validUntil
	}
	if err := json.Unmarshal(first.GrantedPermissionSets, &grant.Grant.GrantedPermissionSets); err != nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to parse granted permission sets")
	}
	for _, row := range rows {
		if row.BindingServiceID.IsZero() {
			continue
		}
		grant.Bindings = append(grant.Bindings, storage.ServiceAccountBinding{ServiceID: row.BindingServiceID, ServiceAccountID: row.BindingAccountID})
	}
	slices.SortFunc(grant.Bindings, func(a, b storage.ServiceAccountBinding) int {
		return strings.Compare(a.ServiceID.String(), b.ServiceID.String())
	})
	return grant, nil
}

// classifyAgentGrantError maps a driver error to a StorageError. A lost first insert is a version
// mismatch; a binding to a missing account or an account of another service is a missing
// reference.
func classifyAgentGrantError(operation string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation exceeded timeout")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			if pgErr.ConstraintName == agentGrantKindUniqueConstraint {
				return storage.NewStorageError(operation, storage.ErrorKindConflict, fmt.Errorf("%w: %w", ports.ErrAgentGrantVersionMismatch, err), "agent grant was created concurrently")
			}
			return storage.NewStorageError(operation, storage.ErrorKindConflict, err, "agent grant already exists")
		case "23503":
			if pgErr.ConstraintName == agentGrantBindingAccountConstraint {
				return storage.NewStorageError(operation, storage.ErrorKindNotFound, fmt.Errorf("%w: %w", ports.ErrAgentGrantReferenceMissing, err), "bound service account not found on its service")
			}
			return storage.NewStorageError(operation, storage.ErrorKindNotFound, fmt.Errorf("%w: %w", ports.ErrNotFound, err), "agent not found")
		case "23514":
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "agent grant violates a table constraint")
		}
	}
	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "agent grant query failed")
}

func agentGrantVersionMismatch(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch, "agent grant version mismatch")
}

func agentGrantNotFound(operation string) error {
	return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "agent grant not found")
}

// prepareAgentGrant fills an unset kind and principal and checks the agent-grant invariants. The
// repository sets the version, so it is not part of the check.
func prepareAgentGrant(operation string, grant *storage.AgentGrant) error {
	if grant == nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "agent grant cannot be nil")
	}
	if grant.Grant.AgentID.IsZero() {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "agent grant requires an agent ID")
	}
	candidate := grant.Copy()
	if candidate.Grant.PrincipalKind == "" {
		candidate.Grant.PrincipalKind = storage.PrincipalKindAgent
	}
	if candidate.Grant.Principal.IsZero() {
		candidate.Grant.Principal = id.Principal(candidate.Grant.AgentID.String())
	}
	candidate.Version = 1
	if err := candidate.Validate(); err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "agent grant validation failed")
	}
	grant.Grant.PrincipalKind = candidate.Grant.PrincipalKind
	grant.Grant.Principal = candidate.Grant.Principal
	return nil
}

func (r *AgentGrantRepository) requireDB(operation string) error {
	if r.adapter == nil || r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	return nil
}

func (r *AgentGrantRepository) load(ctx context.Context, q sqlx.QueryerContext, operation string, agentID id.AgentID, forUpdate bool) (*storage.AgentGrant, error) {
	query := selectAgentGrantQuery
	if forUpdate {
		query += ` FOR UPDATE OF ug, ag`
	}
	var rows []agentGrantRow
	if err := sqlx.SelectContext(ctx, q, &rows, query, agentID.String(), agentID); err != nil {
		return nil, classifyAgentGrantError(operation, err)
	}
	return agentGrantFromRows(operation, rows)
}

// Get returns the agent's grant with its bindings sorted by service ID. Expired grants are
// included.
func (r *AgentGrantRepository) Get(ctx context.Context, agentID id.AgentID) (_ *storage.AgentGrant, err error) {
	const operation = "GetAgentGrant"
	ctx, endSpan := startStorageSpan(ctx, "storage.get.agent_grant", operation)
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	grant, err := r.load(queryCtx, r.adapter.db, operation, agentID, false)
	if err != nil {
		return nil, err
	}
	if grant == nil {
		return nil, agentGrantNotFound(operation)
	}
	return grant, nil
}

// Save creates or replaces the agent's grant, its version and its binding set in one
// transaction.
func (r *AgentGrantRepository) Save(ctx context.Context, grant *storage.AgentGrant, expectedVersion *int64) (created bool, err error) {
	const operation = "SaveAgentGrant"
	ctx, endSpan := startStorageSpan(ctx, "storage.save.agent_grant", operation)
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return false, err
	}
	if err := prepareAgentGrant(operation, grant); err != nil {
		return false, err
	}
	permissionSets := grant.Grant.GrantedPermissionSets
	if permissionSets == nil {
		permissionSets = []storage.GrantedPermissionSetEntry{}
	}
	permissionSetsJSON, err := json.Marshal(permissionSets)
	if err != nil {
		return false, storage.NewStorageError(operation, storage.ErrorKindValidation, err, "failed to serialize granted permission sets")
	}
	now := time.Now().UTC()
	updatedAt := grant.Grant.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = now
	}
	createdAt := grant.Grant.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}

	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTxx(execCtx, nil)
	if err != nil {
		return false, classifyAgentGrantError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()

	agentID := grant.Grant.AgentID
	stored, err := r.load(execCtx, tx, operation, agentID, true)
	if err != nil {
		return false, err
	}
	if expectedVersion != nil && (stored == nil || stored.Version != *expectedVersion) {
		return false, agentGrantVersionMismatch(operation)
	}

	if err := verifyPermissionSetExistenceInTx(execCtx, tx.Tx, grant.PermissionSetIDs()); err != nil {
		var storageErr *storage.StorageError
		if errors.As(err, &storageErr) && storageErr.Kind == storage.ErrorKindConflict {
			return false, storage.NewStorageError(operation, storage.ErrorKindNotFound, fmt.Errorf("%w: %w", ports.ErrAgentGrantReferenceMissing, err), "granted permission set not found")
		}
		return false, err
	}

	var result struct {
		ID        id.GrantID `db:"id"`
		CreatedAt time.Time  `db:"created_at"`
		UpdatedAt time.Time  `db:"updated_at"`
	}
	var version int64
	if stored == nil {
		grantID := grant.Grant.ID
		if grantID.IsZero() {
			grantID = id.NewGrantID()
		}
		if err := tx.GetContext(execCtx, &result, `INSERT INTO user_grants
			(id, principal, principal_kind, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
			VALUES ($1, $2, 'agent', $3, $4, $5, $6, $7)
			RETURNING id, created_at, updated_at`,
			grantID, grant.Grant.Principal, agentID, grant.Grant.ValidUntil, permissionSetsJSON, createdAt, updatedAt); err != nil {
			return false, classifyAgentGrantError(operation, err)
		}
		if err := tx.GetContext(execCtx, &version, `INSERT INTO agent_grants (grant_id, version) VALUES ($1, 1) RETURNING version`, result.ID); err != nil {
			return false, classifyAgentGrantError(operation, err)
		}
	} else {
		if err := tx.GetContext(execCtx, &result, `UPDATE user_grants
			SET valid_until = $2, granted_permission_sets = $3, updated_at = $4
			WHERE id = $1 AND principal_kind = 'agent'
			RETURNING id, created_at, updated_at`,
			stored.Grant.ID, grant.Grant.ValidUntil, permissionSetsJSON, updatedAt); err != nil {
			return false, classifyAgentGrantError(operation, err)
		}
		if err := tx.GetContext(execCtx, &version, `UPDATE agent_grants SET version = version + 1
			WHERE grant_id = $1 AND version = $2 RETURNING version`, stored.Grant.ID, stored.Version); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, agentGrantVersionMismatch(operation)
			}
			return false, classifyAgentGrantError(operation, err)
		}
		if _, err := tx.ExecContext(execCtx, `DELETE FROM agent_grant_service_account_bindings WHERE grant_id = $1`, stored.Grant.ID); err != nil {
			return false, classifyAgentGrantError(operation, err)
		}
	}

	if len(grant.Bindings) > 0 {
		serviceIDs := make([]string, len(grant.Bindings))
		accountIDs := make([]string, len(grant.Bindings))
		for i, binding := range grant.Bindings {
			serviceIDs[i] = binding.ServiceID.String()
			accountIDs[i] = binding.ServiceAccountID.String()
		}
		if _, err := tx.ExecContext(execCtx, `INSERT INTO agent_grant_service_account_bindings (grant_id, service_id, service_account_id)
			SELECT $1, binding.service_id, binding.service_account_id
			FROM unnest($2::uuid[], $3::uuid[]) AS binding(service_id, service_account_id)`,
			result.ID, pq.Array(serviceIDs), pq.Array(accountIDs)); err != nil {
			return false, classifyAgentGrantError(operation, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, classifyAgentGrantError(operation, err)
	}
	grant.Grant.ID = result.ID
	grant.Grant.CreatedAt = result.CreatedAt.UTC()
	grant.Grant.UpdatedAt = result.UpdatedAt.UTC()
	grant.Version = version
	return stored == nil, nil
}

// Delete removes the agent's grant, its version and its bindings, and returns the deleted
// snapshot.
func (r *AgentGrantRepository) Delete(ctx context.Context, agentID id.AgentID, expectedVersion *int64) (_ *storage.AgentGrant, err error) {
	const operation = "DeleteAgentGrant"
	ctx, endSpan := startStorageSpan(ctx, "storage.delete.agent_grant", operation)
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return nil, err
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	tx, err := r.adapter.db.BeginTxx(execCtx, nil)
	if err != nil {
		return nil, classifyAgentGrantError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()

	stored, err := r.load(execCtx, tx, operation, agentID, true)
	if err != nil {
		return nil, err
	}
	if expectedVersion != nil && (stored == nil || stored.Version != *expectedVersion) {
		return nil, agentGrantVersionMismatch(operation)
	}
	if stored == nil {
		return nil, agentGrantNotFound(operation)
	}
	if _, err := tx.ExecContext(execCtx, `DELETE FROM user_grants WHERE id = $1 AND principal_kind = 'agent'`, stored.Grant.ID); err != nil {
		return nil, classifyAgentGrantError(operation, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, classifyAgentGrantError(operation, err)
	}
	return stored, nil
}

// ListAgentsBindingServiceAccount returns the distinct agents whose grants, expired ones
// included, bind the account, in ascending order.
func (r *AgentGrantRepository) ListAgentsBindingServiceAccount(ctx context.Context, accountID id.ServiceAccountID) (_ []id.AgentID, err error) {
	const operation = "ListAgentsBindingServiceAccount"
	ctx, endSpan := startStorageSpan(ctx, "storage.list_binding_agents.agent_grant", operation)
	defer func() { endSpan(err) }()
	if err := r.requireDB(operation); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	agentIDs := make([]id.AgentID, 0)
	if err := r.adapter.db.SelectContext(queryCtx, &agentIDs, `SELECT DISTINCT ug.agent_id
		FROM agent_grant_service_account_bindings b
		JOIN user_grants ug ON ug.id = b.grant_id
		WHERE b.service_account_id = $1 AND ug.principal_kind = 'agent'
		ORDER BY ug.agent_id`, accountID); err != nil {
		return nil, classifyAgentGrantError(operation, err)
	}
	return agentIDs, nil
}
