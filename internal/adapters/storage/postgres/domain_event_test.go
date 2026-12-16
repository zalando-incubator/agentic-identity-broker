package postgres

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func postgresSpanDomainEvent() *model.DomainEvent {
	principal := "rendered:owner"
	return &model.DomainEvent{
		ID:         id.NewDomainEventID(),
		Event:      "test.ledger.recorded",
		OccurredAt: time.Date(2025, time.January, 2, 3, 4, 5, 123456789, time.UTC),
		Principal:  &principal,
	}
}

func TestDomainEventAppendStorageSpans(t *testing.T) {
	recordedAt := time.Date(2025, time.March, 4, 5, 6, 7, 123456000, time.UTC)
	for _, test := range []struct {
		name      string
		config    signingKeyRepoTestConfig
		invalid   bool
		wantError bool
		status    codes.Code
		errorType string
		outcome   string
	}{
		{name: "success", config: signingKeyRepoTestConfig{queryColumns: []string{"recorded_at"}, queryRows: [][]driver.Value{{recordedAt}}}},
		{name: "duplicate", config: signingKeyRepoTestConfig{queryErr: &pgconn.PgError{Code: "23505"}}, wantError: true, outcome: "conflict"},
		{name: "deadline", config: signingKeyRepoTestConfig{queryErr: context.DeadlineExceeded}, wantError: true, status: codes.Error, errorType: "timeout"},
		{name: "connection", config: signingKeyRepoTestConfig{queryErr: driver.ErrBadConn}, wantError: true, status: codes.Error, errorType: "connection"},
		{name: "trigger rejection", config: signingKeyRepoTestConfig{queryErr: &pgconn.PgError{Code: "P0001"}}, wantError: true, status: codes.Error, errorType: "unknown"},
		{name: "validation", invalid: true, wantError: true, outcome: "validation"},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			adapter := newUnitTestSigningKeyRepo(t, test.config).adapter
			event := postgresSpanDomainEvent()
			if test.invalid {
				event.Event = ""
			}
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled,
			})
			err := adapter.Append(trace.ContextWithSpanContext(context.Background(), parent), event)
			if test.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.True(t, recordedAt.Equal(event.RecordedAt))
			}
			span := requireOneStorageSpan(t, recorder, "storage.append.domain_event")
			assertStorageSpanResult(t, span, test.status, test.errorType, test.outcome)
			assert.Equal(t, "Append", spanAttributes(span)["db.operation"])
			assert.Equal(t, parent.SpanID(), span.Parent().SpanID())
			for _, attribute := range span.Attributes() {
				assert.NotContains(t, string(attribute.Key), "principal")
				assert.NotEqual(t, "rendered:owner", attribute.Value.AsString())
			}
		})
	}
}

func TestDomainEventStorageTimeUsesDatabaseClock(t *testing.T) {
	recorder := recordStorageSpans(t)
	databaseTime := time.Date(2025, time.March, 4, 5, 6, 7, 123456000, time.UTC)
	adapter := newUnitTestSigningKeyRepo(t, signingKeyRepoTestConfig{
		queryColumns: []string{"statement_timestamp"}, queryRows: [][]driver.Value{{databaseTime}},
	}).adapter
	actual, err := adapter.StorageTime(t.Context())
	require.NoError(t, err)
	assert.True(t, databaseTime.Equal(actual))
	span := requireOneStorageSpan(t, recorder, "storage.current_time.domain_event")
	assert.Equal(t, "StorageTime", spanAttributes(span)["db.operation"])
	assertStorageSpanResult(t, span, codes.Unset, "", "")
}

func TestDomainEventDeleteStorageSpans(t *testing.T) {
	for _, test := range []struct {
		name      string
		config    signingKeyRepoTestConfig
		wantError bool
		status    codes.Code
		errorType string
	}{
		{name: "success", config: signingKeyRepoTestConfig{rowsAffected: 7}},
		{name: "deadline", config: signingKeyRepoTestConfig{execErr: context.DeadlineExceeded}, wantError: true, status: codes.Error, errorType: "timeout"},
		{name: "connection", config: signingKeyRepoTestConfig{execErr: driver.ErrBadConn}, wantError: true, status: codes.Error, errorType: "connection"},
		{name: "trigger rejection", config: signingKeyRepoTestConfig{execErr: &pgconn.PgError{Code: "P0001"}}, wantError: true, status: codes.Error, errorType: "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			adapter := newUnitTestSigningKeyRepo(t, test.config).adapter
			deleted, err := adapter.DeleteRecordedBefore(context.Background(), time.Now(), 1000)
			if test.wantError {
				require.Error(t, err)
				assert.Zero(t, deleted)
			} else {
				require.NoError(t, err)
				assert.EqualValues(t, 7, deleted)
			}
			span := requireOneStorageSpan(t, recorder, "storage.delete_recorded_before.domain_event")
			assertStorageSpanResult(t, span, test.status, test.errorType, "")
			assert.Equal(t, "DeleteRecordedBefore", spanAttributes(span)["db.operation"])
			assert.False(t, span.Parent().IsValid(), "background retention has no request parent")
			for _, attribute := range span.Attributes() {
				assert.NotContains(t, string(attribute.Key), "principal")
			}
		})
	}
}

func TestDomainEventStorageErrorClassification(t *testing.T) {
	cfg, err := pgconn.ParseConfig("host=127.0.0.1 user=broker sslmode=disable")
	require.NoError(t, err)
	cfg.DialFunc = func(context.Context, string, string) (net.Conn, error) {
		return nil, &pgconn.PgError{Code: "28P01"}
	}
	_, startupErr := pgconn.ConnectConfig(t.Context(), cfg)
	require.ErrorAs(t, startupErr, new(*pgconn.ConnectError))
	require.ErrorAs(t, startupErr, new(*pgconn.PgError))
	for _, test := range []struct {
		name  string
		cause error
		kind  storage.ErrorKind
	}{
		{name: "trigger rejection", cause: &pgconn.PgError{Code: "P0001"}, kind: storage.ErrorKindUnknown},
		{name: "check violation", cause: &pgconn.PgError{Code: "23514"}, kind: storage.ErrorKindUnknown},
		{name: "unexpected error", cause: errors.New("unexpected driver result"), kind: storage.ErrorKindUnknown},
		{name: "duplicate ID", cause: &pgconn.PgError{Code: "23505"}, kind: storage.ErrorKindConflict},
		{name: "deadline", cause: context.DeadlineExceeded, kind: storage.ErrorKindTimeout},
		{name: "canceled", cause: context.Canceled, kind: storage.ErrorKindTimeout},
		{name: "statement timeout", cause: &pgconn.PgError{Code: "57014", Message: "canceling statement due to statement timeout"}, kind: storage.ErrorKindTimeout},
		{name: "bad connection", cause: driver.ErrBadConn, kind: storage.ErrorKindConnection},
		{name: "closed connection", cause: pgconn.ErrConnClosed, kind: storage.ErrorKindConnection},
		{name: "EOF", cause: io.EOF, kind: storage.ErrorKindConnection},
		{name: "unexpected EOF", cause: io.ErrUnexpectedEOF, kind: storage.ErrorKindConnection},
		{name: "network failure", cause: &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}, kind: storage.ErrorKindConnection},
		{name: "startup rejection", cause: startupErr, kind: storage.ErrorKindConnection},
		{name: "connection exception", cause: &pgconn.PgError{Code: "08006"}, kind: storage.ErrorKindConnection},
		{name: "admin shutdown", cause: &pgconn.PgError{Code: "57P01"}, kind: storage.ErrorKindConnection},
		{name: "crash shutdown", cause: &pgconn.PgError{Code: "57P02"}, kind: storage.ErrorKindConnection},
		{name: "cannot connect", cause: &pgconn.PgError{Code: "57P03"}, kind: storage.ErrorKindConnection},
	} {
		t.Run(test.name, func(t *testing.T) {
			cause := fmt.Errorf("wrapped: %w", test.cause)
			err := domainEventStorageError("Append", cause, "append failed")
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, test.kind, storageErr.Kind)
			assert.Equal(t, "Append", storageErr.Operation)
			assert.ErrorIs(t, err, test.cause)
		})
	}
}

func TestDomainEventGetReferencesSingleQueryAndSpans(t *testing.T) {
	agentID := id.NewAgentID()
	psID := id.NewPermissionSetID()
	serviceID := id.NewServiceID()
	for _, test := range []struct {
		name        string
		lookup      ports.DomainEventReferenceLookup
		config      signingKeyRepoTestConfig
		wantQueries int
		wantRefs    []map[string]string
		wantError   bool
		status      codes.Code
		errorType   string
	}{
		{
			name:   "empty lookup skips query",
			lookup: ports.DomainEventReferenceLookup{},
		},
		{
			name: "all entity types in one query",
			lookup: ports.DomainEventReferenceLookup{
				AgentIDs:         []id.AgentID{agentID},
				PermissionSetIDs: []id.PermissionSetID{psID},
				ServiceIDs:       []id.ServiceID{serviceID},
			},
			config: signingKeyRepoTestConfig{
				queryColumns: []string{"type", "id", "display_name"},
				queryRows: [][]driver.Value{
					{"agent", agentID.String(), "Travel Assistant"},
					{"permission_set", psID.String(), "Calendar read"},
					{"service", serviceID.String(), "Work Calendar"},
				},
			},
			wantQueries: 1,
			wantRefs: []map[string]string{
				{"type": "agent", "id": agentID.String(), "display_name": "Travel Assistant"},
				{"type": "permission_set", "id": psID.String(), "display_name": "Calendar read"},
				{"type": "service", "id": serviceID.String(), "display_name": "Work Calendar"},
			},
		},
		{
			name:        "deadline",
			lookup:      ports.DomainEventReferenceLookup{AgentIDs: []id.AgentID{agentID}},
			config:      signingKeyRepoTestConfig{queryErr: context.DeadlineExceeded},
			wantQueries: 1,
			wantError:   true,
			status:      codes.Error,
			errorType:   "timeout",
		},
		{
			name:        "connection",
			lookup:      ports.DomainEventReferenceLookup{AgentIDs: []id.AgentID{agentID}},
			config:      signingKeyRepoTestConfig{queryErr: &pgconn.PgError{Code: "08006"}},
			wantQueries: 1,
			wantError:   true,
			status:      codes.Error,
			errorType:   "connection",
		},
		{
			name:   "unexpected reference type",
			lookup: ports.DomainEventReferenceLookup{AgentIDs: []id.AgentID{agentID}},
			config: signingKeyRepoTestConfig{
				queryColumns: []string{"type", "id", "display_name"},
				queryRows:    [][]driver.Value{{"unknown", agentID.String(), "Bad"}},
			},
			wantQueries: 1,
			wantError:   true,
			status:      codes.Error,
			errorType:   "unknown",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			var queries []string
			cfg := test.config
			cfg.recordedQueries = &queries
			adapter := newUnitTestSigningKeyRepo(t, cfg).adapter
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{3}, SpanID: trace.SpanID{4}, TraceFlags: trace.FlagsSampled,
			})
			refs, err := adapter.GetReferences(trace.ContextWithSpanContext(t.Context(), parent), test.lookup)
			if test.wantError {
				require.Error(t, err)
				assert.Nil(t, refs)
			} else {
				require.NoError(t, err)
				if len(test.wantRefs) == 0 {
					assert.Empty(t, refs)
				} else {
					assert.Equal(t, test.wantRefs, domainevent.NewReferences(refs).LogValue().Any())
				}
			}
			require.Len(t, queries, test.wantQueries)
			if test.wantQueries == 1 {
				assert.Contains(t, queries[0], "FROM agents")
				assert.Contains(t, queries[0], "FROM permission_sets")
				assert.Contains(t, queries[0], "FROM thirdparty_oauth2_services")
				assert.NotContains(t, queries[0], "agent_client_uris")
				assert.NotContains(t, queries[0], "permission_set_service_scopes")
				assert.NotContains(t, queries[0], "service_protected_resources")
				assert.NotContains(t, queries[0], "icon_svg")
				assert.NotContains(t, queries[0], "client_secret_encrypted")
			}
			span := requireOneStorageSpan(t, recorder, "storage.get_references.domain_event")
			assertStorageSpanResult(t, span, test.status, test.errorType, "")
			assert.Equal(t, "GetReferences", spanAttributes(span)["db.operation"])
			assert.Equal(t, parent.SpanID(), span.Parent().SpanID())
			for _, attribute := range span.Attributes() {
				assert.NotContains(t, string(attribute.Key), "principal")
			}
		})
	}
}

func TestDomainEventListByPrincipalStorageSpans(t *testing.T) {
	eventID := id.NewDomainEventID()
	occurredAt := time.Date(2026, time.December, 2, 10, 20, 0, 456000000, time.UTC)
	before := &ports.DomainEventPosition{OccurredAt: occurredAt.Add(time.Hour), ID: id.NewDomainEventID()}
	columns := []string{"id", "event", "occurred_at", "attributes"}
	for _, test := range []struct {
		name        string
		query       ports.DomainEventOwnerQuery
		config      signingKeyRepoTestConfig
		wantQueries int
		wantRecords []ports.DomainEventOwnerRecord
		wantError   bool
		status      codes.Code
		errorType   string
		outcome     string
	}{
		{
			name:  "first page",
			query: ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}, Limit: 2},
			config: signingKeyRepoTestConfig{queryColumns: columns, queryRows: [][]driver.Value{
				{eventID.String(), "test.ledger.recorded", occurredAt, []byte(`{"agent_id":"a"}`)},
			}},
			wantQueries: 1,
			wantRecords: []ports.DomainEventOwnerRecord{{
				ID: eventID, Event: "test.ledger.recorded", OccurredAt: occurredAt, Attributes: map[string]any{"agent_id": "a"},
			}},
		},
		{
			name:        "cursor page",
			query:       ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}, Before: before, Limit: 2},
			config:      signingKeyRepoTestConfig{queryColumns: columns},
			wantQueries: 1,
		},
		{
			name:  "empty event list skips the query",
			query: ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Limit: 2},
		},
		{
			name:      "empty principal",
			query:     ports.DomainEventOwnerQuery{Events: []string{"test.ledger.recorded"}, Limit: 2},
			wantError: true,
			outcome:   "validation",
		},
		{
			name:      "limit below one",
			query:     ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}},
			wantError: true,
			outcome:   "validation",
		},
		{
			name: "position with a sub-microsecond remainder",
			query: ports.DomainEventOwnerQuery{
				StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}, Limit: 2,
				Before: &ports.DomainEventPosition{OccurredAt: occurredAt.Add(time.Nanosecond), ID: eventID},
			},
			wantError: true,
			outcome:   "validation",
		},
		{
			name:        "deadline",
			query:       ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}, Limit: 2},
			config:      signingKeyRepoTestConfig{queryErr: context.DeadlineExceeded},
			wantQueries: 1,
			wantError:   true,
			status:      codes.Error,
			errorType:   "timeout",
		},
		{
			name:        "connection",
			query:       ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}, Before: before, Limit: 2},
			config:      signingKeyRepoTestConfig{queryErr: &pgconn.PgError{Code: "08006"}},
			wantQueries: 1,
			wantError:   true,
			status:      codes.Error,
			errorType:   "connection",
		},
		{
			name:  "stored document that is not an object",
			query: ports.DomainEventOwnerQuery{StoredPrincipal: "rendered:owner", Events: []string{"test.ledger.recorded"}, Limit: 2},
			config: signingKeyRepoTestConfig{queryColumns: columns, queryRows: [][]driver.Value{
				{eventID.String(), "test.ledger.recorded", occurredAt, []byte(`[`)},
			}},
			wantQueries: 1,
			wantError:   true,
			status:      codes.Error,
			errorType:   "unknown",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			var queries []string
			cfg := test.config
			cfg.recordedQueries = &queries
			adapter := newUnitTestSigningKeyRepo(t, cfg).adapter
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{5}, SpanID: trace.SpanID{6}, TraceFlags: trace.FlagsSampled,
			})
			records, err := adapter.ListByPrincipal(trace.ContextWithSpanContext(t.Context(), parent), test.query)
			if test.wantError {
				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, "ListByPrincipal", storageErr.Operation)
				assert.Nil(t, records)
			} else {
				require.NoError(t, err)
				require.Len(t, records, len(test.wantRecords))
				for i, want := range test.wantRecords {
					assert.Equal(t, want.ID, records[i].ID)
					assert.Equal(t, want.Event, records[i].Event)
					assert.True(t, want.OccurredAt.Equal(records[i].OccurredAt))
					assert.Equal(t, want.Attributes, records[i].Attributes)
				}
			}
			require.Len(t, queries, test.wantQueries)
			if test.wantQueries == 1 {
				assert.Contains(t, queries[0], "SELECT id, event, occurred_at, attributes")
				assert.Contains(t, queries[0], "FROM domain_events")
				assert.Contains(t, queries[0], "ORDER BY occurred_at DESC, id DESC")
				assert.Equal(t, test.query.Before != nil, strings.Contains(queries[0], "(occurred_at, id) <"))
				assert.NotContains(t, queries[0], "IS NULL")
				assert.NotContains(t, queries[0], "rendered:owner")
			}
			span := requireOneStorageSpan(t, recorder, "storage.list_by_principal.domain_event")
			assertStorageSpanResult(t, span, test.status, test.errorType, test.outcome)
			assert.Equal(t, "ListByPrincipal", spanAttributes(span)["db.operation"])
			assert.Equal(t, parent.SpanID(), span.Parent().SpanID())
			for _, attribute := range span.Attributes() {
				assert.NotContains(t, string(attribute.Key), "principal")
				assert.NotEqual(t, "rendered:owner", attribute.Value.AsString())
			}
		})
	}
}
