package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/jackc/pgx/v5/pgconn"
)

// PermissionSetRepository provides PostgreSQL-backed storage for PermissionSet entities.
type PermissionSetRepository struct {
	adapter *Adapter
}

// NewPermissionSetRepository creates a new PostgreSQL permission set repository.
func NewPermissionSetRepository(adapter *Adapter) *PermissionSetRepository {
	return &PermissionSetRepository{
		adapter: adapter,
	}
}

// Create stores a new permission set with its capability entries.
// Uses a transaction to insert into both permission_sets and permission_set_capabilities.
func (r *PermissionSetRepository) Create(ctx context.Context, ps *storage.PermissionSet) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.create.permission_set", "CreatePermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return storage.NewStorageError("CreatePermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()

	tx, err := r.adapter.db.BeginTx(ctxTimeout, nil)
	if err != nil {
		return r.handlePostgresError("CreatePermissionSet", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Insert into permission_sets
	labels, annotations, err := marshalObjectMetadata(ps.ObjectMetadata)
	if err != nil {
		return storage.NewStorageError("CreatePermissionSet", storage.ErrorKindValidation, err, "failed to marshal metadata to JSON")
	}
	query := `INSERT INTO permission_sets (id, canonical_id, name, description, labels, annotations, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err = tx.ExecContext(ctxTimeout, query, ps.ID, ps.CanonicalID, ps.Name, ps.Description, labels, annotations, ps.CreatedAt, ps.UpdatedAt)
	if err != nil {
		return r.handlePostgresError("CreatePermissionSet", err)
	}

	if err := r.insertCapabilities(ctxTimeout, tx, ps.ID, ps.Capabilities); err != nil {
		return err
	}

	return tx.Commit()
}

// Get retrieves a permission set by ID, including its capability entries.
func (r *PermissionSetRepository) Get(ctx context.Context, psID id.PermissionSetID) (_ *storage.PermissionSet, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get.permission_set", "GetPermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError("GetPermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	query := `SELECT id, canonical_id, name, description, labels, annotations, created_at, updated_at FROM permission_sets WHERE id = $1`
	var ps storage.PermissionSet
	var labels, annotations []byte
	err = r.adapter.db.QueryRowContext(ctxTimeout, query, psID).Scan(
		&ps.ID, &ps.CanonicalID, &ps.Name, &ps.Description, &labels, &annotations, &ps.CreatedAt, &ps.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, storage.NewStorageError("GetPermissionSet", storage.ErrorKindNotFound, ports.ErrNotFound, "permission set not found")
		}
		return nil, r.handlePostgresError("GetPermissionSet", err)
	}
	if ps.ObjectMetadata, err = restoreObjectMetadata("GetPermissionSet", labels, annotations); err != nil {
		return nil, err
	}

	entries, err := r.loadCapabilitiesBatch(ctxTimeout, []id.PermissionSetID{ps.ID})
	if err != nil {
		return nil, err
	}
	ps.Capabilities = entries[ps.ID]

	return ps.Copy(), nil
}

func (r *PermissionSetRepository) GetByCanonicalID(ctx context.Context, canonicalID string) (_ *storage.PermissionSet, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get_by_canonical_id.permission_set", "GetPermissionSetByCanonicalID")
	defer func() { endSpan(err) }()

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var permissionSetID id.PermissionSetID
	if err := r.adapter.db.QueryRowContext(ctxTimeout, `SELECT id FROM permission_sets WHERE canonical_id = $1`, canonicalID).Scan(&permissionSetID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, storage.NewStorageError("GetPermissionSetByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "permission set not found")
		}
		return nil, r.handlePostgresError("GetPermissionSetByCanonicalID", err)
	}
	return r.Get(ctx, permissionSetID)
}

func (r *PermissionSetRepository) GetCanonicalIDs(ctx context.Context, ids []id.PermissionSetID) (_ map[id.PermissionSetID]string, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get_canonical_ids.permission_set", "GetCanonicalIDsPermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError("GetCanonicalIDsPermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}
	if len(ids) == 0 {
		return map[id.PermissionSetID]string{}, nil
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	rows, err := r.adapter.db.QueryContext(ctxTimeout, `SELECT id, canonical_id FROM permission_sets WHERE id = ANY($1::uuid[]) AND canonical_id IS NOT NULL`, pq.Array(ids))
	if err != nil {
		return nil, r.handlePostgresError("GetCanonicalIDsPermissionSet", err)
	}
	defer func() { _ = rows.Close() }()

	canonicalIDs := make(map[id.PermissionSetID]string, len(ids))
	for rows.Next() {
		var permissionSetID id.PermissionSetID
		var canonicalID string
		if err := rows.Scan(&permissionSetID, &canonicalID); err != nil {
			return nil, storage.NewStorageError("GetCanonicalIDsPermissionSet", storage.ErrorKindUnknown, err, "failed to scan canonical ID")
		}
		canonicalIDs[permissionSetID] = canonicalID
	}
	if err := rows.Err(); err != nil {
		return nil, storage.NewStorageError("GetCanonicalIDsPermissionSet", storage.ErrorKindUnknown, err, "failed to read canonical IDs")
	}
	return canonicalIDs, nil
}

// GetByIDs retrieves multiple permission sets by IDs.
// Returns only found permission sets (missing IDs are silently absent).
func (r *PermissionSetRepository) GetByIDs(ctx context.Context, ids []id.PermissionSetID) (_ []*storage.PermissionSet, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.get_by_ids.permission_set", "GetByIDsPermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError("GetByIDsPermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}
	if len(ids) == 0 {
		return []*storage.PermissionSet{}, nil
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	// Convert IDs to string array for ANY()
	idStrings := make([]string, len(ids))
	for i, psID := range ids {
		idStrings[i] = psID.String()
	}

	query := `SELECT id, canonical_id, name, description, labels, annotations, created_at, updated_at FROM permission_sets WHERE id = ANY($1::uuid[])`
	rows, err := r.adapter.db.QueryContext(ctxTimeout, query, pq.Array(idStrings))
	if err != nil {
		return nil, r.handlePostgresError("GetByIDsPermissionSet", err)
	}
	defer func() { _ = rows.Close() }()

	var results []*storage.PermissionSet
	for rows.Next() {
		var ps storage.PermissionSet
		var labels, annotations []byte
		if err := rows.Scan(&ps.ID, &ps.CanonicalID, &ps.Name, &ps.Description, &labels, &annotations, &ps.CreatedAt, &ps.UpdatedAt); err != nil {
			return nil, storage.NewStorageError("GetByIDsPermissionSet", storage.ErrorKindUnknown, err, "failed to scan row")
		}
		metadata, err := restoreObjectMetadata("GetByIDsPermissionSet", labels, annotations)
		if err != nil {
			return nil, err
		}
		ps.ObjectMetadata = metadata
		results = append(results, &ps)
	}

	if err := rows.Err(); err != nil {
		return nil, storage.NewStorageError("GetByIDsPermissionSet", storage.ErrorKindUnknown, err, "error iterating rows")
	}

	if len(results) == 0 {
		return results, nil
	}

	// Batch-load all capability entries in a single query and group by permission set ID.
	collectedIDs := make([]id.PermissionSetID, len(results))
	for i, ps := range results {
		collectedIDs[i] = ps.ID
	}
	entriesByPS, err := r.loadCapabilitiesBatch(ctxTimeout, collectedIDs)
	if err != nil {
		return nil, err
	}
	for _, ps := range results {
		ps.Capabilities = entriesByPS[ps.ID]
	}

	copied := make([]*storage.PermissionSet, len(results))
	for i, ps := range results {
		copied[i] = ps.Copy()
	}
	return copied, nil
}

// Update replaces a permission set's fields and capability entries in a serializable
// transaction that first checks the agents declaring the set still match expected. It tries
// up to three times on serialization failure (PG code 40001).
func (r *PermissionSetRepository) Update(ctx context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) (err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.update.permission_set", "UpdatePermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()

	const maxRetries = 3
	for range maxRetries {
		err = r.updateInSerializableTx(ctxTimeout, ps, expected)
		var pgErr *pgconn.PgError
		if err == nil || !errors.As(err, &pgErr) || pgErr.Code != "40001" {
			return err
		}
	}
	return err
}

func (r *PermissionSetRepository) updateInSerializableTx(ctxTimeout context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) error {
	tx, err := r.adapter.db.BeginTx(ctxTimeout, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return r.handlePostgresError("UpdatePermissionSet", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := r.checkAgentReferences(ctxTimeout, tx, ps.ID, expected); err != nil {
		return err
	}

	labels, annotations, err := marshalObjectMetadata(ps.ObjectMetadata)
	if err != nil {
		return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindValidation, err, "failed to marshal metadata to JSON")
	}
	canonicalIDOmitted := !ps.ClearCanonicalID && ps.CanonicalID == nil
	query := `
		UPDATE permission_sets
		SET canonical_id = CASE WHEN $2 THEN NULL WHEN $3 THEN canonical_id ELSE $4 END,
		    name = $5, description = $6, labels = $7, annotations = $8, updated_at = $9
		WHERE id = $1
	`
	result, err := tx.ExecContext(ctxTimeout, query, ps.ID, ps.ClearCanonicalID, canonicalIDOmitted, ps.CanonicalID, ps.Name, ps.Description, labels, annotations, ps.UpdatedAt)
	if err != nil {
		return r.handlePostgresError("UpdatePermissionSet", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindUnknown, err, "failed to get rows affected")
	}
	if rowsAffected == 0 {
		return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindNotFound, ports.ErrNotFound, "permission set not found")
	}

	_, err = tx.ExecContext(ctxTimeout, `DELETE FROM permission_set_capabilities WHERE permission_set_id = $1`, ps.ID)
	if err != nil {
		return r.handlePostgresError("UpdatePermissionSet", err)
	}

	if err := r.insertCapabilities(ctxTimeout, tx, ps.ID, ps.Capabilities); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return r.handlePostgresError("UpdatePermissionSet", err)
	}
	return nil
}

// checkAgentReferences returns ErrorKindConflict when the agents that declare psID differ
// from expected by ID or updated_at.
func (r *PermissionSetRepository) checkAgentReferences(ctx context.Context, tx *sql.Tx, psID id.PermissionSetID, expected []storage.AgentReference) error {
	jsonFilter, err := json.Marshal([]map[string]string{{"permission_set_id": psID.String()}})
	if err != nil {
		return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindUnknown, err, "failed to build JSONB filter")
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, updated_at FROM agents WHERE permission_sets @> $1::jsonb`, jsonFilter)
	if err != nil {
		return r.handlePostgresError("UpdatePermissionSet", err)
	}
	defer func() { _ = rows.Close() }()

	want := make(map[id.AgentID]storage.AgentReference, len(expected))
	for _, reference := range expected {
		want[reference.AgentID] = reference
	}
	matched := 0
	for rows.Next() {
		var agentID id.AgentID
		var updatedAt time.Time
		if err := rows.Scan(&agentID, &updatedAt); err != nil {
			return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindUnknown, err, "failed to scan agent reference")
		}
		reference, ok := want[agentID]
		if !ok || !reference.UpdatedAt.Equal(updatedAt) {
			return agentReferencesChanged()
		}
		matched++
	}
	if err := rows.Err(); err != nil {
		return r.handlePostgresError("UpdatePermissionSet", err)
	}
	if matched != len(want) {
		return agentReferencesChanged()
	}
	return nil
}

func agentReferencesChanged() error {
	return storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindConflict, nil, "agents referencing the permission set changed during the update")
}

// Delete removes a permission set by ID. Idempotent: returns false if the permission
// set does not exist. Uses a serializable transaction to atomically verify no agents
// reference the permission set before deleting, preventing TOCTOU races with concurrent
// agent creates/updates. Retries up to 3 times on serialization failure (PG code 40001).
func (r *PermissionSetRepository) Delete(ctx context.Context, psID id.PermissionSetID) (_ bool, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.delete.permission_set", "DeletePermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return false, storage.NewStorageError("DeletePermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()

	jsonFilter, err := json.Marshal([]map[string]string{{"permission_set_id": psID.String()}})
	if err != nil {
		return false, storage.NewStorageError("DeletePermissionSet", storage.ErrorKindUnknown, err, "failed to build JSONB filter")
	}

	const maxRetries = 3
	var lastErr error
	for range maxRetries {
		var deleted bool
		deleted, lastErr = r.deleteInSerializableTx(ctxTimeout, psID, jsonFilter)
		if lastErr == nil {
			return deleted, nil
		}
		var pgErr *pgconn.PgError
		if !errors.As(lastErr, &pgErr) || pgErr.Code != "40001" {
			return false, lastErr
		}
	}
	return false, lastErr
}

func (r *PermissionSetRepository) deleteInSerializableTx(ctx context.Context, psID id.PermissionSetID, jsonFilter []byte) (bool, error) {
	tx, err := r.adapter.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return false, storage.NewStorageError("DeletePermissionSet", storage.ErrorKindConnection, err, "failed to begin transaction")
	}
	defer func() { _ = tx.Rollback() }()

	var agentCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agents WHERE permission_sets @> $1::jsonb`,
		jsonFilter,
	).Scan(&agentCount); err != nil {
		return false, r.handlePostgresError("DeletePermissionSet", err)
	}
	if agentCount > 0 {
		return false, storage.NewStorageError("DeletePermissionSet", storage.ErrorKindConflict, nil,
			fmt.Sprintf("cannot delete permission set: %d agent(s) reference it", agentCount))
	}

	var grantCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM user_grants WHERE granted_permission_sets @> $1::jsonb AND (valid_until IS NULL OR valid_until > NOW())`,
		jsonFilter,
	).Scan(&grantCount); err != nil {
		return false, r.handlePostgresError("DeletePermissionSet", err)
	}
	if grantCount > 0 {
		return false, storage.NewStorageError("DeletePermissionSet", storage.ErrorKindConflict, nil,
			fmt.Sprintf("cannot delete permission set: %d user grant(s) reference it", grantCount))
	}

	// CASCADE on FK will remove permission_set_capabilities rows
	result, err := tx.ExecContext(ctx, `DELETE FROM permission_sets WHERE id = $1`, psID)
	if err != nil {
		return false, r.handlePostgresError("DeletePermissionSet", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false, storage.NewStorageError("DeletePermissionSet", storage.ErrorKindUnknown, err, "failed to get rows affected")
	}

	if err := tx.Commit(); err != nil {
		return false, r.handlePostgresError("DeletePermissionSet", err)
	}
	return rowsAffected > 0, nil
}

// List returns all permission sets, optionally filtered by service ID.
// When serviceID is zero, returns all permission sets.
func (r *PermissionSetRepository) List(ctx context.Context, serviceID id.ServiceID) (_ []*storage.PermissionSet, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.list.permission_set", "ListPermissionSets")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError("ListPermissionSets", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	var rows *sql.Rows

	if serviceID.IsZero() {
		query := `SELECT id, canonical_id, name, description, labels, annotations, created_at, updated_at FROM permission_sets ORDER BY name`
		rows, err = r.adapter.db.QueryContext(ctxTimeout, query)
	} else {
		query := `
			SELECT DISTINCT ps.id, ps.canonical_id, ps.name, ps.description, ps.labels, ps.annotations, ps.created_at, ps.updated_at
			FROM permission_sets ps
			JOIN permission_set_capabilities psc ON psc.permission_set_id = ps.id
			JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
			WHERE css.service_id = $1
			ORDER BY ps.name
		`
		rows, err = r.adapter.db.QueryContext(ctxTimeout, query, serviceID)
	}
	if err != nil {
		return nil, r.handlePostgresError("ListPermissionSets", err)
	}
	defer func() { _ = rows.Close() }()

	var results []*storage.PermissionSet
	for rows.Next() {
		var ps storage.PermissionSet
		var labels, annotations []byte
		if err := rows.Scan(&ps.ID, &ps.CanonicalID, &ps.Name, &ps.Description, &labels, &annotations, &ps.CreatedAt, &ps.UpdatedAt); err != nil {
			return nil, storage.NewStorageError("ListPermissionSets", storage.ErrorKindUnknown, err, "failed to scan row")
		}
		metadata, err := restoreObjectMetadata("ListPermissionSets", labels, annotations)
		if err != nil {
			return nil, err
		}
		ps.ObjectMetadata = metadata
		results = append(results, &ps)
	}

	if err := rows.Err(); err != nil {
		return nil, storage.NewStorageError("ListPermissionSets", storage.ErrorKindUnknown, err, "error iterating rows")
	}

	if len(results) == 0 {
		return results, nil
	}

	collectedIDs := make([]id.PermissionSetID, len(results))
	for i, ps := range results {
		collectedIDs[i] = ps.ID
	}
	entriesByPS, err := r.loadCapabilitiesBatch(ctxTimeout, collectedIDs)
	if err != nil {
		return nil, err
	}
	for _, ps := range results {
		ps.Capabilities = entriesByPS[ps.ID]
	}

	copied := make([]*storage.PermissionSet, len(results))
	for i, ps := range results {
		copied[i] = ps.Copy()
	}
	return copied, nil
}

// CountAgentsReferencingPermissionSet counts agents that reference this permission set
// via the agents.permission_sets JSONB column.
func (r *PermissionSetRepository) CountAgentsReferencingPermissionSet(ctx context.Context, psID id.PermissionSetID) (_ int, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.count_referencing_agents.permission_set", "CountAgentsReferencingPermissionSet")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return 0, storage.NewStorageError("CountAgentsReferencingPermissionSet", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	// agents.permission_sets is JSONB array of objects with "permission_set_id" key
	jsonFilter, err := json.Marshal([]map[string]string{{"permission_set_id": psID.String()}})
	if err != nil {
		return 0, storage.NewStorageError("CountAgentsReferencingPermissionSet", storage.ErrorKindUnknown, err, "failed to build JSONB filter")
	}

	var count int
	err = r.adapter.db.QueryRowContext(ctxTimeout,
		`SELECT COUNT(*) FROM agents WHERE permission_sets @> $1::jsonb`,
		jsonFilter,
	).Scan(&count)
	if err != nil {
		return 0, r.handlePostgresError("CountAgentsReferencingPermissionSet", err)
	}

	return count, nil
}

// CountPermissionSetsForService counts permission sets that include a capability needing the service.
func (r *PermissionSetRepository) CountPermissionSetsForService(ctx context.Context, serviceID id.ServiceID) (_ int, err error) {
	ctx, endSpan := startStorageSpan(ctx, "storage.count_by_service.permission_set", "CountPermissionSetsForService")
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return 0, storage.NewStorageError("CountPermissionSetsForService", storage.ErrorKindConnection, nil, "database not initialized")
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	query := `
		SELECT COUNT(DISTINCT psc.permission_set_id)
		FROM permission_set_capabilities psc
		JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
		WHERE css.service_id = $1
	`

	var count int
	err = r.adapter.db.QueryRowContext(ctxTimeout, query, serviceID).Scan(&count)
	if err != nil {
		return 0, r.handlePostgresError("CountPermissionSetsForService", err)
	}

	return count, nil
}

// insertCapabilities inserts capability entry rows in list order within a transaction.
func (r *PermissionSetRepository) insertCapabilities(ctx context.Context, tx *sql.Tx, psID id.PermissionSetID, entries []storage.CapabilityEntry) error {
	query := `
		INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type)
		VALUES ($1, $2, $3, $4)
	`
	for position, entry := range entries {
		if _, err := tx.ExecContext(ctx, query, psID, entry.CapabilityID, position, entry.RequirementType); err != nil {
			return r.handlePostgresError("InsertPermissionSetCapabilities", err)
		}
	}
	return nil
}

// loadCapabilitiesBatch loads capability entries for permission sets in one query, in order.
func (r *PermissionSetRepository) loadCapabilitiesBatch(ctx context.Context, psIDs []id.PermissionSetID) (map[id.PermissionSetID][]storage.CapabilityEntry, error) {
	query := `
		SELECT permission_set_id, capability_id, requirement_type
		FROM permission_set_capabilities
		WHERE permission_set_id = ANY($1::uuid[])
		ORDER BY permission_set_id, position
	`
	rows, err := r.adapter.db.QueryContext(ctx, query, pq.Array(psIDs))
	if err != nil {
		return nil, r.handlePostgresError("LoadPermissionSetCapabilities", err)
	}
	defer func() { _ = rows.Close() }()

	result := make(map[id.PermissionSetID][]storage.CapabilityEntry)
	for rows.Next() {
		var psID id.PermissionSetID
		var entry storage.CapabilityEntry
		if err := rows.Scan(&psID, &entry.CapabilityID, &entry.RequirementType); err != nil {
			return nil, storage.NewStorageError("LoadPermissionSetCapabilities", storage.ErrorKindUnknown, err, "failed to scan capability entry row")
		}
		result[psID] = append(result[psID], entry)
	}
	if err := rows.Err(); err != nil {
		return nil, storage.NewStorageError("LoadPermissionSetCapabilities", storage.ErrorKindUnknown, err, "error iterating capability entry rows")
	}
	return result, nil
}

// handlePostgresError converts PostgreSQL errors to StorageError.
func (r *PermissionSetRepository) handlePostgresError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return storage.NewStorageError(operation, storage.ErrorKindConflict, err, fmt.Sprintf("conflict: %s", pgErr.Detail))
		case "23503": // foreign_key_violation — referenced capability does not exist
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, fmt.Sprintf("referenced capability does not exist: %s", pgErr.Detail))
		}
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation timed out")
	}

	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "PostgreSQL operation failed")
}
