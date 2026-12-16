package postgres

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Append uses the pool even when ctx carries an already committed state-change transaction.
func (a *Adapter) Append(ctx context.Context, event *model.DomainEvent) (err error) {
	const operation = "Append"
	ctx, finish := startStorageSpan(ctx, "storage.append.domain_event", operation)
	defer func() { finish(err) }()
	if a.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	if event == nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "domain event cannot be nil")
	}
	if err := event.Validate(); err != nil {
		return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "invalid domain event")
	}
	execCtx, cancel := context.WithTimeout(ctx, a.timeouts.Write)
	defer cancel()
	if err := execCtx.Err(); err != nil {
		return domainEventStorageError(operation, err, "failed to append domain event")
	}
	var attributes any = "{}"
	if event.Attributes != nil {
		attributes, err = json.Marshal(event.Attributes)
		if err != nil {
			return storage.NewStorageError(operation, storage.ErrorKindValidation, err, "invalid domain event attributes")
		}
	}
	var recordedAt time.Time
	err = sqlx.GetContext(execCtx, a.db, &recordedAt, `INSERT INTO domain_events
		(id, event, occurred_at, principal, actor, trace_id, attributes)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), $7)
		RETURNING recorded_at`, event.ID, event.Event, event.OccurredAt.UTC(),
		event.Principal, event.Actor, event.TraceID, attributes)
	if err != nil {
		return domainEventStorageError(operation, err, "failed to append domain event")
	}
	event.RecordedAt = recordedAt
	return nil
}

func (a *Adapter) StorageTime(ctx context.Context) (now time.Time, err error) {
	const operation = "StorageTime"
	ctx, finish := startStorageSpan(ctx, "storage.current_time.domain_event", operation)
	defer func() { finish(err) }()
	if a.db == nil {
		return time.Time{}, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	execCtx, cancel := context.WithTimeout(ctx, a.timeouts.Read)
	defer cancel()
	if err := sqlx.GetContext(execCtx, a.db, &now, `SELECT statement_timestamp()`); err != nil {
		return time.Time{}, domainEventStorageError(operation, err, "failed to read domain event storage time")
	}
	return now, nil
}

// DeleteRecordedBefore uses one bounded statement outside any transaction carried by ctx.
func (a *Adapter) DeleteRecordedBefore(ctx context.Context, cutoff time.Time, limit int) (deleted int64, err error) {
	const operation = "DeleteRecordedBefore"
	ctx, finish := startStorageSpan(ctx, "storage.delete_recorded_before.domain_event", operation)
	defer func() { finish(err) }()
	if a.db == nil {
		return 0, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	if limit <= 0 {
		return 0, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "limit must be positive")
	}
	execCtx, cancel := context.WithTimeout(ctx, a.timeouts.Write)
	defer cancel()
	// Stored timestamps are whole microseconds. Round up to preserve the strict comparison.
	if floor := cutoff.Truncate(time.Microsecond); !floor.Equal(cutoff) {
		cutoff = floor.Add(time.Microsecond)
	}
	result, err := a.db.ExecContext(execCtx, `DELETE FROM domain_events WHERE id IN (
		SELECT id FROM domain_events WHERE recorded_at < $1 ORDER BY recorded_at, id LIMIT $2
	)`, cutoff, limit)
	if err != nil {
		return 0, domainEventStorageError(operation, err, "failed to delete domain events")
	}
	deleted, err = result.RowsAffected()
	if err != nil {
		return 0, domainEventStorageError(operation, err, "failed to count deleted domain events")
	}
	return deleted, nil
}

const domainEventReferencesQuery = `
	SELECT 'agent', id, display_name FROM agents WHERE id = ANY($1::uuid[])
	UNION ALL
	SELECT 'permission_set', id, name FROM permission_sets WHERE id = ANY($2::uuid[])
	UNION ALL
	SELECT 'service', id, display_name FROM thirdparty_oauth2_services WHERE id = ANY($3::uuid[])
`

// GetReferences reads current operator-defined display names across referenced
// entity types in one pooled query outside any transaction carried by ctx.
func (a *Adapter) GetReferences(ctx context.Context, lookup ports.DomainEventReferenceLookup) (_ []domainevent.Reference, err error) {
	const operation = "GetReferences"
	ctx, finish := startStorageSpan(ctx, "storage.get_references.domain_event", operation)
	defer func() { finish(err) }()
	if a.db == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	if len(lookup.AgentIDs) == 0 && len(lookup.PermissionSetIDs) == 0 && len(lookup.ServiceIDs) == 0 {
		return nil, nil
	}
	execCtx, cancel := context.WithTimeout(ctx, a.timeouts.Read)
	defer cancel()
	if err := execCtx.Err(); err != nil {
		return nil, domainEventStorageError(operation, err, "failed to read domain event references")
	}

	agentIDs := make([]string, len(lookup.AgentIDs))
	for i, agentID := range lookup.AgentIDs {
		agentIDs[i] = agentID.String()
	}
	permissionSetIDs := make([]string, len(lookup.PermissionSetIDs))
	for i, psID := range lookup.PermissionSetIDs {
		permissionSetIDs[i] = psID.String()
	}
	serviceIDs := make([]string, len(lookup.ServiceIDs))
	for i, serviceID := range lookup.ServiceIDs {
		serviceIDs[i] = serviceID.String()
	}

	rows, err := a.db.QueryContext(execCtx, domainEventReferencesQuery, pq.Array(agentIDs), pq.Array(permissionSetIDs), pq.Array(serviceIDs))
	if err != nil {
		return nil, domainEventStorageError(operation, err, "failed to read domain event references")
	}
	defer func() { _ = rows.Close() }()

	refs := make([]domainevent.Reference, 0, len(agentIDs)+len(permissionSetIDs)+len(serviceIDs))
	for rows.Next() {
		var refType string
		var rawID uuid.UUID
		var displayName string
		if err := rows.Scan(&refType, &rawID, &displayName); err != nil {
			return nil, domainEventStorageError(operation, err, "failed to scan domain event reference")
		}
		switch refType {
		case "agent":
			refs = append(refs, domainevent.AgentReference(id.AgentID(rawID), displayName))
		case "permission_set":
			refs = append(refs, domainevent.PermissionSetReference(id.PermissionSetID(rawID), displayName))
		case "service":
			refs = append(refs, domainevent.ServiceReference(id.ServiceID(rawID), displayName))
		default:
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, nil, "unexpected domain event reference type")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, domainEventStorageError(operation, err, "failed to iterate domain event references")
	}
	return refs, nil
}

const listDomainEventsByPrincipalFirstPageQuery = `
	SELECT id, event, occurred_at, attributes
	FROM domain_events
	WHERE principal = $1
		AND event = ANY($2::text[])
	ORDER BY occurred_at DESC, id DESC
	LIMIT $3
`

// The cursor page is a separate statement so that the row comparison is an index bound.
const listDomainEventsByPrincipalCursorPageQuery = `
	SELECT id, event, occurred_at, attributes
	FROM domain_events
	WHERE principal = $1
		AND event = ANY($2::text[])
		AND (occurred_at, id) < ($3::timestamptz, $4::uuid)
	ORDER BY occurred_at DESC, id DESC
	LIMIT $5
`

// ListByPrincipal uses the pool even when ctx carries a transaction.
func (a *Adapter) ListByPrincipal(ctx context.Context, query ports.DomainEventOwnerQuery) (_ []ports.DomainEventOwnerRecord, err error) {
	const operation = "ListByPrincipal"
	ctx, finish := startStorageSpan(ctx, "storage.list_by_principal.domain_event", operation)
	defer func() { finish(err) }()
	if a.db == nil {
		return nil, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	if query.StoredPrincipal == "" {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "principal cannot be empty")
	}
	if query.Limit < 1 {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "limit must be positive")
	}
	// Stored timestamps are whole microseconds, so no stored position has a remainder.
	if query.Before != nil && !query.Before.OccurredAt.Truncate(time.Microsecond).Equal(query.Before.OccurredAt) {
		return nil, storage.NewStorageError(operation, storage.ErrorKindValidation, nil, "position must be in whole microseconds")
	}
	if len(query.Events) == 0 {
		return nil, nil
	}
	execCtx, cancel := context.WithTimeout(ctx, a.timeouts.Read)
	defer cancel()
	if err := execCtx.Err(); err != nil {
		return nil, domainEventStorageError(operation, err, "failed to list domain events")
	}

	statement := listDomainEventsByPrincipalFirstPageQuery
	args := []any{query.StoredPrincipal, pq.Array(query.Events), query.Limit}
	if query.Before != nil {
		statement = listDomainEventsByPrincipalCursorPageQuery
		args = []any{query.StoredPrincipal, pq.Array(query.Events), query.Before.OccurredAt.UTC(), query.Before.ID, query.Limit}
	}
	rows, err := a.db.QueryContext(execCtx, statement, args...)
	if err != nil {
		return nil, domainEventStorageError(operation, err, "failed to list domain events")
	}
	defer func() { _ = rows.Close() }()

	var records []ports.DomainEventOwnerRecord
	for rows.Next() {
		var record ports.DomainEventOwnerRecord
		var document []byte
		if err := rows.Scan(&record.ID, &record.Event, &record.OccurredAt, &document); err != nil {
			return nil, domainEventStorageError(operation, err, "failed to scan domain event")
		}
		// json.Number keeps a stored number that float64 cannot hold.
		decoder := json.NewDecoder(bytes.NewReader(document))
		decoder.UseNumber()
		if err := decoder.Decode(&record.Attributes); err != nil {
			return nil, storage.NewStorageError(operation, storage.ErrorKindUnknown, err, "failed to decode domain event attributes")
		}
		if record.Attributes == nil {
			record.Attributes = map[string]any{}
		}
		record.OccurredAt = record.OccurredAt.UTC()
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, domainEventStorageError(operation, err, "failed to iterate domain events")
	}
	return records, nil
}

func domainEventStorageError(operation string, err error, message string) error {
	if isContextTimeoutOrCanceled(err) || isStatementTimeout(err) {
		return storage.NewStorageError(operation, storage.ErrorKindTimeout, err, "operation cancelled or timed out")
	}
	var pgErr *pgconn.PgError
	var connectErr *pgconn.ConnectError
	var netErr net.Error
	kind := storage.ErrorKindUnknown
	switch {
	case errors.As(err, &connectErr):
		kind = storage.ErrorKindConnection
	case errors.As(err, &pgErr):
		switch {
		case pgErr.Code == "23505":
			return storage.NewStorageError(operation, storage.ErrorKindConflict, err, "domain event already exists")
		case strings.HasPrefix(pgErr.Code, "08"), pgErr.Code == "57P01", pgErr.Code == "57P02", pgErr.Code == "57P03":
			kind = storage.ErrorKindConnection
		}
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, pgconn.ErrConnClosed),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.As(err, &netErr):
		kind = storage.ErrorKindConnection
	}
	return storage.NewStorageError(operation, kind, err, message)
}

var _ ports.DomainEventAppender = (*Adapter)(nil)
var _ ports.DomainEventRetention = (*Adapter)(nil)
var _ ports.DomainEventReferenceReader = (*Adapter)(nil)
var _ ports.DomainEventOwnerReader = (*Adapter)(nil)
