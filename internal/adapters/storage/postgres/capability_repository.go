package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lib/pq"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var (
	_ ports.CapabilityGroupRepository       = (*CapabilityRepository)(nil)
	_ ports.CapabilityRepository            = (*CapabilityRepository)(nil)
	_ ports.CapabilityCanonicalIDRepository = (*CapabilityRepository)(nil)
)

const (
	capabilityGroupColumns = `id, canonical_id, name, description, labels, annotations, created_at, updated_at`
	capabilityColumns      = `id, group_id, canonical_id, name, description, read_only, labels, annotations`
)

// CapabilityRepository stores capability groups, their capabilities and capability service
// scopes in PostgreSQL.
type CapabilityRepository struct {
	adapter *Adapter
}

// NewCapabilityRepository creates a PostgreSQL capability repository.
func NewCapabilityRepository(adapter *Adapter) *CapabilityRepository {
	return &CapabilityRepository{adapter: adapter}
}

// Create inserts the group with its capabilities and scopes in one transaction.
func (r *CapabilityRepository) Create(ctx context.Context, group *storage.CapabilityGroup) (err error) {
	const operation = "CreateCapabilityGroup"
	ctx, endSpan := startStorageSpan(ctx, "storage.create.capability_group", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()

	if group.ID.IsZero() {
		group.ID = id.NewCapabilityGroupID()
	}
	assignCapabilityIDs(group)
	now := time.Now().UTC()

	labels, annotations, err := marshalObjectMetadata(group.ObjectMetadata)
	if err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to marshal metadata")
	}
	tx, err := r.adapter.db.BeginTx(ctxTimeout, nil)
	if err != nil {
		return capabilityStorageError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctxTimeout,
		`INSERT INTO capability_groups (id, canonical_id, name, description, labels, annotations, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
		group.ID, group.CanonicalID, group.Name, group.Description, labels, annotations, now); err != nil {
		return capabilityStorageError(operation, err)
	}
	for position := range group.Capabilities {
		if err := insertCapability(ctxTimeout, tx, operation, &group.Capabilities[position], position, now); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return capabilityStorageError(operation, err)
	}
	group.CreatedAt, group.UpdatedAt = now, now
	return nil
}

// Get returns the group with its capabilities in position order.
func (r *CapabilityRepository) Get(ctx context.Context, groupID id.CapabilityGroupID) (_ *storage.CapabilityGroup, err error) {
	const operation = "GetCapabilityGroup"
	ctx, endSpan := startStorageSpan(ctx, "storage.get.capability_group", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	var groups []*storage.CapabilityGroup
	err = r.inReadSnapshot(ctxTimeout, operation, func(q queryer) error {
		var loadErr error
		groups, loadErr = r.loadGroups(ctxTimeout, q, operation, `SELECT `+capabilityGroupColumns+` FROM capability_groups WHERE id = $1`, groupID)
		return loadErr
	})
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
	}
	return groups[0], nil
}

// List returns every group ordered by name.
func (r *CapabilityRepository) List(ctx context.Context) (_ []*storage.CapabilityGroup, err error) {
	const operation = "ListCapabilityGroups"
	ctx, endSpan := startStorageSpan(ctx, "storage.list.capability_group", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var groups []*storage.CapabilityGroup
	err = r.inReadSnapshot(ctxTimeout, operation, func(q queryer) error {
		var loadErr error
		groups, loadErr = r.loadGroups(ctxTimeout, q, operation, `SELECT `+capabilityGroupColumns+` FROM capability_groups ORDER BY name, id`)
		return loadErr
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

// Update replaces the group in a serializable transaction. Capabilities with a stored ID are
// updated, new ones inserted, and omitted ones deleted unless a permission set includes them
// or an active grant holds them. It tries up to three times on serialization failure.
func (r *CapabilityRepository) Update(ctx context.Context, group *storage.CapabilityGroup) (err error) {
	const operation = "UpdateCapabilityGroup"
	ctx, endSpan := startStorageSpan(ctx, "storage.update.capability_group", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()

	supplied := suppliedCapabilityIDs(group)
	assignCapabilityIDs(group)
	for range 3 {
		err = r.updateInSerializableTx(ctxTimeout, group, supplied)
		if !isSerializationFailure(err) {
			return err
		}
	}
	return storage.NewStorageError("UpdateCapabilityGroup", storage.ErrorKindConflict, err, "concurrent capability group change")
}

// updateInSerializableTx writes group. supplied holds the capability IDs the caller sent: each
// must still be stored, so an update read before a concurrent removal cannot re-insert it.
func (r *CapabilityRepository) updateInSerializableTx(ctx context.Context, group *storage.CapabilityGroup, supplied map[id.CapabilityID]bool) error {
	const operation = "UpdateCapabilityGroup"
	tx, err := r.adapter.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return capabilityStorageError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()

	labels, annotations, err := marshalObjectMetadata(group.ObjectMetadata)
	if err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to marshal metadata")
	}
	now := time.Now().UTC()
	var createdAt time.Time
	err = tx.QueryRowContext(ctx,
		`UPDATE capability_groups SET canonical_id = $2, name = $3, description = $4, labels = $5, annotations = $6, updated_at = $7 WHERE id = $1 RETURNING created_at`,
		group.ID, group.CanonicalID, group.Name, group.Description, labels, annotations, now).Scan(&createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, "capability group not found")
	}
	if err != nil {
		return capabilityStorageError(operation, err)
	}

	stored, err := capabilityIDsOfGroup(ctx, tx, operation, group.ID)
	if err != nil {
		return err
	}
	kept := map[id.CapabilityID]bool{}
	for _, capability := range group.Capabilities {
		if supplied[capability.ID] && !stored[capability.ID] {
			return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "a concurrent change removed a capability of this capability group")
		}
		kept[capability.ID] = true
	}
	for capabilityID := range stored {
		if kept[capabilityID] {
			continue
		}
		if err := checkCapabilityUnreferenced(ctx, tx, operation, capabilityID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM capabilities WHERE id = $1`, capabilityID); err != nil {
			return capabilityStorageError(operation, err)
		}
	}
	// Move kept rows to unused positions and canonical IDs first, so that the immediate unique
	// constraints accept a reorder or a canonical-ID swap within the group.
	if _, err := tx.ExecContext(ctx, `UPDATE capabilities SET position = -1 - position, canonical_id = id::text WHERE group_id = $1`, group.ID); err != nil {
		return capabilityStorageError(operation, err)
	}
	for position := range group.Capabilities {
		capability := &group.Capabilities[position]
		if !stored[capability.ID] {
			if err := insertCapability(ctx, tx, operation, capability, position, now); err != nil {
				return err
			}
			continue
		}
		capabilityLabels, capabilityAnnotations, err := marshalObjectMetadata(capability.ObjectMetadata)
		if err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to marshal metadata")
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE capabilities SET position = $2, canonical_id = $3, name = $4, description = $5, read_only = $6, labels = $7, annotations = $8, updated_at = $9 WHERE id = $1`,
			capability.ID, position, capability.CanonicalID, capability.Name, capability.Description, capability.ReadOnly, capabilityLabels, capabilityAnnotations, now); err != nil {
			return capabilityStorageError(operation, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM capability_service_scopes WHERE capability_id = $1`, capability.ID); err != nil {
			return capabilityStorageError(operation, err)
		}
		if err := insertCapabilityServiceScopes(ctx, tx, operation, capability); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return capabilityStorageError(operation, err)
	}
	group.CreatedAt, group.UpdatedAt = createdAt, now
	return nil
}

// Delete removes the group and its capabilities in a serializable transaction unless a
// permission set includes or an active grant holds one of them. It tries up to three times on
// serialization failure. Deleting a missing group is false, nil.
func (r *CapabilityRepository) Delete(ctx context.Context, groupID id.CapabilityGroupID) (_ bool, err error) {
	const operation = "DeleteCapabilityGroup"
	ctx, endSpan := startStorageSpan(ctx, "storage.delete.capability_group", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return false, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()

	var deleted bool
	for range 3 {
		deleted, err = r.deleteInSerializableTx(ctxTimeout, groupID)
		if !isSerializationFailure(err) {
			return deleted, err
		}
	}
	return false, storage.NewStorageError("DeleteCapabilityGroup", storage.ErrorKindConflict, err, "concurrent capability group change")
}

func (r *CapabilityRepository) deleteInSerializableTx(ctx context.Context, groupID id.CapabilityGroupID) (bool, error) {
	const operation = "DeleteCapabilityGroup"
	tx, err := r.adapter.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return false, capabilityStorageError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()

	stored, err := capabilityIDsOfGroup(ctx, tx, operation, groupID)
	if err != nil {
		return false, err
	}
	for capabilityID := range stored {
		if err := checkCapabilityUnreferenced(ctx, tx, operation, capabilityID); err != nil {
			return false, err
		}
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM capability_groups WHERE id = $1`, groupID)
	if err != nil {
		return false, capabilityStorageError(operation, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to get rows affected")
	}
	if err := tx.Commit(); err != nil {
		return false, capabilityStorageError(operation, err)
	}
	return rows > 0, nil
}

// GetByIDs returns the existing capabilities among ids in requested order, once per ID.
func (r *CapabilityRepository) GetByIDs(ctx context.Context, ids []id.CapabilityID) (_ []storage.Capability, err error) {
	const operation = "GetCapabilitiesByIDs"
	ctx, endSpan := startStorageSpan(ctx, "storage.get_by_ids.capability", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	if len(ids) == 0 {
		return []storage.Capability{}, nil
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()

	var capabilities []storage.Capability
	err = r.inReadSnapshot(ctxTimeout, operation, func(q queryer) error {
		var loadErr error
		capabilities, loadErr = r.loadCapabilities(ctxTimeout, q, operation, `SELECT `+capabilityColumns+` FROM capabilities WHERE id = ANY($1::uuid[])`, pq.Array(ids))
		return loadErr
	})
	if err != nil {
		return nil, err
	}
	byID := make(map[id.CapabilityID]storage.Capability, len(capabilities))
	for _, capability := range capabilities {
		byID[capability.ID] = capability
	}
	result := make([]storage.Capability, 0, len(byID))
	for _, capabilityID := range ids {
		if capability, ok := byID[capabilityID]; ok {
			result = append(result, capability)
			delete(byID, capabilityID)
		}
	}
	return result, nil
}

// CountPermissionSetsReferencingCapability counts the permission sets that include the capability.
func (r *CapabilityRepository) CountPermissionSetsReferencingCapability(ctx context.Context, capabilityID id.CapabilityID) (_ int, err error) {
	const operation = "CountPermissionSetsReferencingCapability"
	ctx, endSpan := startStorageSpan(ctx, "storage.count_referencing_permission_sets.capability", operation)
	defer func() { endSpan(err) }()

	if r.adapter.db == nil {
		return 0, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var count int
	if err := r.adapter.db.QueryRowContext(ctxTimeout, `SELECT COUNT(*) FROM permission_set_capabilities WHERE capability_id = $1`, capabilityID).Scan(&count); err != nil {
		return 0, capabilityStorageError(operation, err)
	}
	return count, nil
}

// ResolveGroupCanonicalID returns the ID of the group with canonicalID, or not found.
func (r *CapabilityRepository) ResolveGroupCanonicalID(ctx context.Context, canonicalID string) (_ id.CapabilityGroupID, err error) {
	const operation = "ResolveCapabilityGroupCanonicalID"
	ctx, endSpan := startStorageSpan(ctx, "storage.resolve_canonical_id.capability_group", operation)
	defer func() { endSpan(err) }()

	var groupID id.CapabilityGroupID
	err = r.resolveCanonicalID(ctx, operation, `SELECT id FROM capability_groups WHERE canonical_id = $1`, canonicalID, &groupID, "capability group not found")
	return groupID, err
}

// ResolveCapabilityCanonicalID returns the ID of the capability with canonicalID, or not found.
func (r *CapabilityRepository) ResolveCapabilityCanonicalID(ctx context.Context, canonicalID string) (_ id.CapabilityID, err error) {
	const operation = "ResolveCapabilityCanonicalID"
	ctx, endSpan := startStorageSpan(ctx, "storage.resolve_canonical_id.capability", operation)
	defer func() { endSpan(err) }()

	var capabilityID id.CapabilityID
	err = r.resolveCanonicalID(ctx, operation, `SELECT id FROM capabilities WHERE canonical_id = $1`, canonicalID, &capabilityID, "capability not found")
	return capabilityID, err
}

func (r *CapabilityRepository) resolveCanonicalID(ctx context.Context, operation, query, canonicalID string, dest any, notFound string) error {
	if r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	ctxTimeout, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	err := r.adapter.db.QueryRowContext(ctxTimeout, query, canonicalID).Scan(dest)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, notFound)
	}
	if err != nil {
		return capabilityStorageError(operation, err)
	}
	return nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// inReadSnapshot runs read in one read-only repeatable-read transaction, so that a group, its
// capabilities and their service scopes come from one committed state.
func (r *CapabilityRepository) inReadSnapshot(ctx context.Context, operation string, read func(queryer) error) error {
	tx, err := r.adapter.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return capabilityStorageError(operation, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := read(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return capabilityStorageError(operation, err)
	}
	return nil
}

func (r *CapabilityRepository) loadGroups(ctx context.Context, q queryer, operation, query string, args ...any) ([]*storage.CapabilityGroup, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	defer func() { _ = rows.Close() }()
	var groups []*storage.CapabilityGroup
	var groupIDs []id.CapabilityGroupID
	for rows.Next() {
		group := &storage.CapabilityGroup{}
		var labels, annotations []byte
		if err := rows.Scan(&group.ID, &group.CanonicalID, &group.Name, &group.Description, &labels, &annotations, &group.CreatedAt, &group.UpdatedAt); err != nil {
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to scan capability group")
		}
		if group.ObjectMetadata, err = restoreObjectMetadata(operation, labels, annotations); err != nil {
			return nil, err
		}
		groups = append(groups, group)
		groupIDs = append(groupIDs, group.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	if len(groups) == 0 {
		return []*storage.CapabilityGroup{}, nil
	}
	capabilities, err := r.loadCapabilities(ctx, q, operation,
		`SELECT `+capabilityColumns+` FROM capabilities WHERE group_id = ANY($1::uuid[]) ORDER BY group_id, position`, pq.Array(groupIDs))
	if err != nil {
		return nil, err
	}
	byGroup := map[id.CapabilityGroupID][]storage.Capability{}
	for _, capability := range capabilities {
		byGroup[capability.GroupID] = append(byGroup[capability.GroupID], capability)
	}
	for _, group := range groups {
		group.Capabilities = byGroup[group.ID]
	}
	return groups, nil
}

func (r *CapabilityRepository) loadCapabilities(ctx context.Context, q queryer, operation, query string, args ...any) ([]storage.Capability, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	defer func() { _ = rows.Close() }()
	var capabilities []storage.Capability
	var ids []id.CapabilityID
	for rows.Next() {
		var capability storage.Capability
		var labels, annotations []byte
		if err := rows.Scan(&capability.ID, &capability.GroupID, &capability.CanonicalID, &capability.Name, &capability.Description, &capability.ReadOnly, &labels, &annotations); err != nil {
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to scan capability")
		}
		if capability.ObjectMetadata, err = restoreObjectMetadata(operation, labels, annotations); err != nil {
			return nil, err
		}
		capabilities = append(capabilities, capability)
		ids = append(ids, capability.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	if len(capabilities) == 0 {
		return capabilities, nil
	}
	scopeRows, err := q.QueryContext(ctx,
		`SELECT capability_id, service_id, scopes FROM capability_service_scopes WHERE capability_id = ANY($1::uuid[]) ORDER BY capability_id, position`, pq.Array(ids))
	if err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	defer func() { _ = scopeRows.Close() }()
	scopes := map[id.CapabilityID][]storage.CapabilityServiceScope{}
	for scopeRows.Next() {
		var capabilityID id.CapabilityID
		var scope storage.CapabilityServiceScope
		var scopesJSON []byte
		if err := scopeRows.Scan(&capabilityID, &scope.ServiceID, &scopesJSON); err != nil {
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to scan capability service scope")
		}
		if err := json.Unmarshal(scopesJSON, &scope.Scopes); err != nil {
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to unmarshal capability scopes")
		}
		scopes[capabilityID] = append(scopes[capabilityID], scope)
	}
	if err := scopeRows.Err(); err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	for i := range capabilities {
		capabilities[i].ServiceScopes = scopes[capabilities[i].ID]
	}
	return capabilities, nil
}

func insertCapability(ctx context.Context, tx *sql.Tx, operation string, capability *storage.Capability, position int, now time.Time) error {
	labels, annotations, err := marshalObjectMetadata(capability.ObjectMetadata)
	if err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to marshal metadata")
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, labels, annotations, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)`,
		capability.ID, capability.GroupID, position, capability.CanonicalID, capability.Name, capability.Description, capability.ReadOnly, labels, annotations, now); err != nil {
		return capabilityStorageError(operation, err)
	}
	return insertCapabilityServiceScopes(ctx, tx, operation, capability)
}

func insertCapabilityServiceScopes(ctx context.Context, tx *sql.Tx, operation string, capability *storage.Capability) error {
	for position, scope := range capability.ServiceScopes {
		scopes := scope.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		scopesJSON, err := json.Marshal(scopes)
		if err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to marshal scopes")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes) VALUES ($1, $2, $3, $4)`,
			capability.ID, scope.ServiceID, position, scopesJSON); err != nil {
			return capabilityStorageError(operation, err)
		}
	}
	return nil
}

// capabilityIDsOfGroup returns the stored capability IDs of a group.
func capabilityIDsOfGroup(ctx context.Context, tx *sql.Tx, operation string, groupID id.CapabilityGroupID) (map[id.CapabilityID]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM capabilities WHERE group_id = $1`, groupID)
	if err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	defer func() { _ = rows.Close() }()
	stored := map[id.CapabilityID]bool{}
	for rows.Next() {
		var capabilityID id.CapabilityID
		if err := rows.Scan(&capabilityID); err != nil {
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to scan capability ID")
		}
		stored[capabilityID] = true
	}
	if err := rows.Err(); err != nil {
		return nil, capabilityStorageError(operation, err)
	}
	return stored, nil
}

func checkCapabilityUnreferenced(ctx context.Context, tx *sql.Tx, operation string, capabilityID id.CapabilityID) error {
	var sets int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM permission_set_capabilities WHERE capability_id = $1`, capabilityID).Scan(&sets); err != nil {
		return capabilityStorageError(operation, err)
	}
	if sets > 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, fmt.Sprintf("capability %s is included by %d permission set(s)", capabilityID, sets))
	}
	var grants int
	if err := tx.QueryRowContext(ctx, activeGrantCapabilityReferenceQuery, grantCapabilityFilter(capabilityID)).Scan(&grants); err != nil {
		return capabilityStorageError(operation, err)
	}
	if grants > 0 {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, fmt.Sprintf("capability %s is held by %d active grant(s)", capabilityID, grants))
	}
	return nil
}

func suppliedCapabilityIDs(group *storage.CapabilityGroup) map[id.CapabilityID]bool {
	supplied := map[id.CapabilityID]bool{}
	for _, capability := range group.Capabilities {
		if !capability.ID.IsZero() {
			supplied[capability.ID] = true
		}
	}
	return supplied
}

func assignCapabilityIDs(group *storage.CapabilityGroup) {
	for i := range group.Capabilities {
		if group.Capabilities[i].ID.IsZero() {
			group.Capabilities[i].ID = id.NewCapabilityID()
		}
		group.Capabilities[i].GroupID = group.ID
	}
}

func isSerializationFailure(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40001"
}

// capabilityStorageError maps PostgreSQL errors. Canonical-ID unique violations and unknown
// services are validation errors; a referenced capability is a conflict.
func capabilityStorageError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "40001":
			return err
		case "23505":
			if pgErr.ConstraintName == "uq_capabilities_canonical_id" || pgErr.ConstraintName == "uq_capability_groups_canonical_id" {
				return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "canonical_id already exists")
			}
			return storage.NewStorageError(operation, storage.ErrorKindConflict, err, fmt.Sprintf("conflict: %s", pgErr.Detail))
		case "23503":
			if pgErr.ConstraintName == "fk_permission_set_capabilities_capability" {
				return storage.NewStorageError(operation, storage.ErrorKindConflict, err, "capability is included by a permission set")
			}
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "referenced service does not exist")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation timed out")
	}
	return storage.NewStorageError(operation, storage.ErrorKindConnection, err, "PostgreSQL operation failed")
}
