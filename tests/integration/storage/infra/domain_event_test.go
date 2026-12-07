//go:build integration

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	testbootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

func newDomainEventStorage(t *testing.T) (*storageadapter.Adapter, *sqlx.DB) {
	t.Helper()
	pg := testbootstrap.RequireSharedPostgres(t)
	_, connectionString, cleanupDB := pg.SetupMigratedDatabase(t)
	t.Cleanup(cleanupDB)
	store, cleanupStore := newCIMDKeyDomainStorage(t, connectionString)
	t.Cleanup(cleanupStore)
	db, err := sqlx.Connect("pgx", connectionString)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return store, db
}

func postgresDomainEvent() *model.DomainEvent {
	return &model.DomainEvent{
		ID:         id.NewDomainEventID(),
		Event:      "test.ledger.recorded",
		OccurredAt: time.Date(2025, time.January, 2, 3, 4, 5, 123456789, time.UTC),
	}
}

type domainEventSQLRow struct {
	ID         string         `db:"id"`
	Event      string         `db:"event"`
	OccurredAt time.Time      `db:"occurred_at"`
	RecordedAt time.Time      `db:"recorded_at"`
	Principal  sql.NullString `db:"principal"`
	Actor      sql.NullString `db:"actor"`
	TraceID    sql.NullString `db:"trace_id"`
	Attributes []byte         `db:"attributes"`
}

func readDomainEventSQL(t *testing.T, db *sqlx.DB, eventID id.DomainEventID) domainEventSQLRow {
	t.Helper()
	var row domainEventSQLRow
	require.NoError(t, db.Get(&row, `SELECT id, event, occurred_at, recorded_at, principal, actor, trace_id, attributes
		FROM domain_events WHERE id = $1`, eventID))
	return row
}

func TestDomainEventPostgresAppend(t *testing.T) {
	store, db := newDomainEventStorage(t)
	ctx := context.Background()

	t.Run("JSONB and caller isolation", func(t *testing.T) {
		event := postgresDomainEvent()
		principal, actor := "policy:owner", "policy:operator"
		event.Principal, event.Actor = &principal, &actor
		event.TraceID = "0123456789abcdef0123456789abcdef"
		event.Attributes = map[string]any{
			"nested":  map[string]any{"items": []any{"original", map[string]any{"count": float64(2)}}},
			"enabled": true,
		}
		event.RecordedAt = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
		var before, after time.Time
		require.NoError(t, db.Get(&before, `SELECT clock_timestamp()`))
		require.NoError(t, store.DomainEvents().Append(ctx, event))
		require.NoError(t, db.Get(&after, `SELECT clock_timestamp()`))
		row := readDomainEventSQL(t, db, event.ID)
		assert.Equal(t, event.ID.String(), row.ID)
		assert.Equal(t, event.Event, row.Event)
		assert.True(t, event.RecordedAt.Equal(row.RecordedAt))
		assert.False(t, row.RecordedAt.Before(before))
		assert.False(t, row.RecordedAt.After(after))
		assert.Equal(t, sql.NullString{String: principal, Valid: true}, row.Principal)
		assert.Equal(t, sql.NullString{String: actor, Valid: true}, row.Actor)
		assert.Equal(t, sql.NullString{String: event.TraceID, Valid: true}, row.TraceID)
		var attributes map[string]any
		require.NoError(t, json.Unmarshal(row.Attributes, &attributes))
		assert.Equal(t, event.Attributes, attributes)
		principal, actor = "changed owner", "changed actor"
		event.Attributes["nested"].(map[string]any)["items"].([]any)[0] = "changed"
		row = readDomainEventSQL(t, db, event.ID)
		assert.Equal(t, "policy:owner", row.Principal.String)
		assert.Equal(t, "policy:operator", row.Actor.String)
		assert.JSONEq(t, `{"nested":{"items":["original",{"count":2}]},"enabled":true}`, string(row.Attributes))
	})

	t.Run("nil attributes and nullable principals", func(t *testing.T) {
		event := postgresDomainEvent()
		require.NoError(t, store.DomainEvents().Append(ctx, event))
		row := readDomainEventSQL(t, db, event.ID)
		assert.JSONEq(t, `{}`, string(row.Attributes))
		assert.False(t, row.Principal.Valid)
		assert.False(t, row.Actor.Valid)
		assert.Nil(t, event.Attributes)
	})

	t.Run("JSONB rejects escaped NUL", func(t *testing.T) {
		event := postgresDomainEvent()
		event.Attributes = map[string]any{"nested": []any{"a\x00b"}}
		var storageErr *storage.StorageError
		require.ErrorAs(t, store.DomainEvents().Append(ctx, event), &storageErr)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, storageErr, &pgErr)
		assert.Equal(t, "22P05", pgErr.Code)
		assert.True(t, event.RecordedAt.IsZero())
		var exists bool
		require.NoError(t, db.Get(&exists, `SELECT EXISTS (SELECT 1 FROM domain_events WHERE id = $1)`, event.ID))
		assert.False(t, exists)
	})

	t.Run("duplicate ID is conflict and preserves original", func(t *testing.T) {
		event := postgresDomainEvent()
		require.NoError(t, store.DomainEvents().Append(ctx, event))
		original := readDomainEventSQL(t, db, event.ID)
		event.Event = "test.ledger.duplicate"
		var storageErr *storage.StorageError
		require.ErrorAs(t, store.DomainEvents().Append(ctx, event), &storageErr)
		assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
		row := readDomainEventSQL(t, db, event.ID)
		assert.Equal(t, original.Event, row.Event)
		assert.True(t, original.RecordedAt.Equal(row.RecordedAt))
	})

	t.Run("committed context transaction is ignored by ledger operations", func(t *testing.T) {
		txCtx, err := store.BeginTX(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Rollback(txCtx) })
		require.NoError(t, store.Commit(txCtx))
		event := postgresDomainEvent()
		require.NoError(t, store.DomainEvents().Append(txCtx, event))
		_, err = store.DomainEventRetention().StorageTime(txCtx)
		require.NoError(t, err)
		row := readDomainEventSQL(t, db, event.ID)
		assert.Equal(t, event.Event, row.Event)
		deleted, err := store.DomainEventRetention().DeleteRecordedBefore(txCtx, event.OccurredAt, 1)
		require.NoError(t, err)
		assert.Zero(t, deleted)
	})
	t.Run("empty event validation", func(t *testing.T) {
		event := postgresDomainEvent()
		event.Event = ""
		var storageErr *storage.StorageError
		require.ErrorAs(t, store.DomainEvents().Append(ctx, event), &storageErr)
		assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
		var exists bool
		require.NoError(t, db.Get(&exists, `SELECT EXISTS (SELECT 1 FROM domain_events WHERE id = $1)`, event.ID))
		assert.False(t, exists)
	})

	t.Run("expired contexts are timeout", func(t *testing.T) {
		expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()
		var storageErr *storage.StorageError
		require.ErrorAs(t, store.DomainEvents().Append(expired, postgresDomainEvent()), &storageErr)
		assert.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
		deleted, err := store.DomainEventRetention().DeleteRecordedBefore(expired, time.Now(), 1000)
		require.ErrorAs(t, err, &storageErr)
		assert.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
		assert.Zero(t, deleted)
	})

	for _, occurredAt := range []time.Time{
		time.Date(2025, time.January, 2, 3, 4, 5, 123456789, time.UTC),
		time.Date(2025, time.January, 2, 3, 4, 5, 999999999, time.UTC),
		time.Date(2025, time.January, 2, 3, 4, 5, 123456789, time.FixedZone("offset", 5*3600+1800)),
		time.Date(2025, time.January, 2, 3, 4, 5, 999999999, time.FixedZone("offset", -7*3600)),
	} {
		t.Run("precision "+occurredAt.Format(time.RFC3339Nano), func(t *testing.T) {
			event := postgresDomainEvent()
			event.OccurredAt = occurredAt
			require.NoError(t, store.DomainEvents().Append(ctx, event))
			row := readDomainEventSQL(t, db, event.ID)
			assert.True(t, occurredAt.UTC().Truncate(time.Microsecond).Equal(row.OccurredAt), "PostgreSQL must truncate, not round, occurrence timestamps")
			assert.Equal(t, occurredAt, event.OccurredAt, "only RecordedAt may be assigned back")
			assert.True(t, event.RecordedAt.Equal(row.RecordedAt))
		})
	}

	for _, test := range []struct {
		name       string
		event      string
		attributes string
		constraint string
	}{
		{"empty event CHECK", "", `{}`, "chk_domain_events_event_not_empty"},
		{"object attributes CHECK", "test.ledger.recorded", `[]`, "chk_domain_events_attributes_object"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := db.Exec(`INSERT INTO domain_events (id, event, occurred_at, attributes) VALUES ($1, $2, $3, $4::jsonb)`,
				id.NewDomainEventID(), test.event, time.Now(), test.attributes)
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			assert.Equal(t, "23514", pgErr.Code)
			assert.Equal(t, test.constraint, pgErr.ConstraintName)
		})
	}
}

func TestDomainEventPostgresAppendHonorsWriteTimeout(t *testing.T) {
	pg := testbootstrap.RequireSharedPostgres(t)
	_, connectionURL, cleanup := pg.SetupMigratedDatabase(t)
	t.Cleanup(cleanup)
	store, err := postgres.NewAdapter(&ports.StorageConfig{
		Backend:  "postgres",
		Postgres: ports.PostgresConfig{ConnectionURL: connectionURL},
		Timeouts: ports.StorageTimeouts{Write: 150 * time.Millisecond},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NoError(t, store.Initialize(t.Context()))
	t.Cleanup(func() { require.NoError(t, store.Close(context.Background())) })
	db, err := sqlx.Connect("pgx", connectionURL)
	require.NoError(t, err)
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `LOCK TABLE domain_events IN SHARE MODE`)
	require.NoError(t, err)

	var storageErr *storage.StorageError
	require.ErrorAs(t, store.Append(ctx, postgresDomainEvent()), &storageErr)
	require.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
	require.NoError(t, ctx.Err(), "append must use its own shorter deadline")
}

func TestDomainEventPostgresRetentionOrderAndLimit(t *testing.T) {
	store, db := newDomainEventStorage(t)
	const period = 24 * time.Hour
	var before, after time.Time
	require.NoError(t, db.Get(&before, `SELECT statement_timestamp()`))
	storageNow, err := store.DomainEventRetention().StorageTime(t.Context())
	require.NoError(t, err)
	require.NoError(t, db.Get(&after, `SELECT statement_timestamp()`))
	require.False(t, storageNow.Before(before))
	require.False(t, storageNow.After(after))
	cutoff := storageNow.Add(-period)
	ids := []id.DomainEventID{
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000001")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000002")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000003")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000004")),
		id.DomainEventID(uuid.MustParse("00000000-0000-4000-8000-000000000005")),
	}
	for index, recordedAt := range []time.Time{cutoff.Add(-time.Microsecond), cutoff.Add(-time.Microsecond), cutoff, cutoff.Add(time.Microsecond), cutoff.Add(-time.Hour)} {
		_, err := db.Exec(`INSERT INTO domain_events (id, event, occurred_at, recorded_at) VALUES ($1, 'test.ledger.recorded', $2, $2)`, ids[index], recordedAt)
		require.NoError(t, err)
	}
	for _, expectedID := range []id.DomainEventID{ids[4], ids[0], ids[1]} {
		deleted, err := store.DomainEventRetention().DeleteRecordedBefore(context.Background(), cutoff, 1)
		require.NoError(t, err)
		assert.EqualValues(t, 1, deleted)
		var exists bool
		require.NoError(t, db.Get(&exists, `SELECT EXISTS (SELECT 1 FROM domain_events WHERE id = $1)`, expectedID))
		assert.False(t, exists, "oldest row, then lowest ID, must be deleted")
	}
	deleted, err := store.DomainEventRetention().DeleteRecordedBefore(t.Context(), cutoff, 1000)
	require.NoError(t, err)
	assert.Zero(t, deleted)
	var remaining []string
	require.NoError(t, db.Select(&remaining, `SELECT id FROM domain_events ORDER BY id`))
	assert.Equal(t, []string{ids[2].String(), ids[3].String()}, remaining)

	deleted, err = store.DomainEventRetention().DeleteRecordedBefore(t.Context(), cutoff.Add(time.Nanosecond), 1000)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	remaining = nil
	require.NoError(t, db.Select(&remaining, `SELECT id FROM domain_events ORDER BY id`))
	assert.Equal(t, []string{ids[3].String()}, remaining)
}

func TestDomainEventPostgresConcurrentRetentionShortBatch(t *testing.T) {
	store, db := newDomainEventStorage(t)
	cutoff := time.Date(2025, time.March, 4, 5, 6, 7, 0, time.UTC)
	_, err := db.Exec(`INSERT INTO domain_events (id, event, occurred_at, recorded_at)
		SELECT gen_random_uuid(), 'test.ledger.expired', $1::timestamptz, $1::timestamptz - interval '2 hours' + n * interval '1 microsecond'
		FROM generate_series(1, 2500) AS n`, cutoff)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO domain_events (id, event, occurred_at, recorded_at)
		SELECT gen_random_uuid(), 'test.ledger.newer', $1::timestamptz, $1::timestamptz + n * interval '1 second'
		FROM generate_series(0, 2) AS n`, cutoff)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	var blockerPID int
	require.NoError(t, tx.GetContext(ctx, &blockerPID, `SELECT pg_backend_pid()`))
	var lockedIDs []string
	require.NoError(t, tx.SelectContext(ctx, &lockedIDs, `SELECT id FROM domain_events WHERE recorded_at < $1 ORDER BY recorded_at, id LIMIT 1000 FOR UPDATE`, cutoff))
	require.Len(t, lockedIDs, 1000)

	type deleteResult struct {
		count int64
		err   error
	}
	finished := make(chan deleteResult, 1)
	joined := false
	go func() {
		count, deleteErr := store.DomainEventRetention().DeleteRecordedBefore(ctx, cutoff, 1000)
		finished <- deleteResult{count: count, err: deleteErr}
	}()
	t.Cleanup(func() {
		cancel()
		_ = tx.Rollback()
		if !joined {
			select {
			case <-finished:
			case <-time.After(6 * time.Second):
				t.Error("retention goroutine did not stop after cancellation and rollback")
			}
		}
	})

	var pollErr error
	blocked := false
	require.Eventually(t, func() bool {
		pollErr = db.GetContext(ctx, &blocked, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND $1 = ANY(pg_blocking_pids(pid))
			AND query ILIKE '%DELETE FROM domain_events%' AND wait_event_type = 'Lock'
		)`, blockerPID)
		return pollErr == nil && blocked
	}, 3*time.Second, 10*time.Millisecond, "delete must wait on the transaction holding the first 1000 rows; last poll error: %v", pollErr)

	query, args, err := sqlx.In(`DELETE FROM domain_events WHERE id IN (?)`, lockedIDs)
	require.NoError(t, err)
	result, err := tx.ExecContext(ctx, tx.Rebind(query), args...)
	require.NoError(t, err)
	deleted, err := result.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1000, deleted)
	require.NoError(t, tx.Commit())

	select {
	case result := <-finished:
		joined = true
		require.NoError(t, result.err)
		require.Zero(t, result.count, "a delete whose selected rows were concurrently removed returns a short batch")
	case <-ctx.Done():
		t.Fatal("retention delete did not finish after the blocking transaction committed")
	}
	var expired, newer int64
	require.NoError(t, db.Get(&expired, `SELECT COUNT(*) FROM domain_events WHERE recorded_at < $1`, cutoff))
	require.NoError(t, db.Get(&newer, `SELECT COUNT(*) FROM domain_events WHERE recorded_at >= $1`, cutoff))
	assert.EqualValues(t, 1500, expired, "a short concurrent batch does not establish an empty backlog")
	assert.EqualValues(t, 3, newer)

	for _, want := range []int64{1000, 500, 0} {
		deleted, err := store.DomainEventRetention().DeleteRecordedBefore(ctx, cutoff, 1000)
		require.NoError(t, err)
		assert.Equal(t, want, deleted)
	}
	require.NoError(t, db.Get(&expired, `SELECT COUNT(*) FROM domain_events WHERE recorded_at < $1`, cutoff))
	require.NoError(t, db.Get(&newer, `SELECT COUNT(*) FROM domain_events WHERE recorded_at >= $1`, cutoff))
	assert.Zero(t, expired)
	assert.EqualValues(t, 3, newer, "recovery must preserve cutoff-equal and newer rows")
}

func TestDomainEventPostgresGetReferences(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	ctx := t.Context()

	serviceID := id.NewServiceID()
	psID := id.NewPermissionSetID()
	agentID := id.NewAgentID()

	service := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceID,
		DisplayName: "Work Calendar",
		ClientID:    "calendar-client",
		Secret:      model.NewEncryptedSecret([]byte("opaque-ciphertext")),
		IssuerURI:   "https://calendar.example.com",
		Endpoints: model.OAuth2Endpoints{
			TokenEndpoint:     "https://calendar.example.com/token",
			AuthorizeEndpoint: "https://calendar.example.com/authorize",
		},
		Scopes: []model.OAuthScope{{ScopeValue: "read", Description: "Read access"}},
	}
	require.NoError(t, store.Services().Create(ctx, service))

	catalog := capabilitytest.New()
	ps := &storage.PermissionSet{
		ID:          psID,
		Name:        "Calendar read",
		Description: "Read calendar events",
		Capabilities: catalog.Entries(psID,
			capabilitytest.ServiceScope{ServiceID: serviceID, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeMandatory}),
	}
	require.NoError(t, catalog.Seed(ctx, store.CapabilityGroups()))
	require.NoError(t, store.PermissionSets().Create(ctx, ps))

	agent := &storage.Agent{
		ID:                 agentID,
		DisplayName:        "Travel Assistant",
		Description:        "Books travel",
		ConsentGranularity: storage.ConsentGranularityServices,
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: psID, RequirementType: storage.RequirementTypeMandatory},
		},
	}
	require.NoError(t, store.Agents().Create(ctx, agent))

	t.Run("all three types with missing IDs omitted", func(t *testing.T) {
		refs, err := store.DomainEventReferences().GetReferences(ctx, ports.DomainEventReferenceLookup{
			AgentIDs:         []id.AgentID{agentID, id.NewAgentID()},
			PermissionSetIDs: []id.PermissionSetID{psID, id.NewPermissionSetID()},
			ServiceIDs:       []id.ServiceID{serviceID, id.NewServiceID()},
		})
		require.NoError(t, err)
		assert.Equal(t, []map[string]string{
			{"type": "agent", "id": agentID.String(), "display_name": "Travel Assistant"},
			{"type": "permission_set", "id": psID.String(), "display_name": "Calendar read"},
			{"type": "service", "id": serviceID.String(), "display_name": "Work Calendar"},
		}, domainevent.NewReferences(refs).LogValue().Any())
	})

	t.Run("partial lookup with empty and nil slices", func(t *testing.T) {
		refs, err := store.DomainEventReferences().GetReferences(ctx, ports.DomainEventReferenceLookup{
			AgentIDs:   []id.AgentID{agentID},
			ServiceIDs: []id.ServiceID{},
		})
		require.NoError(t, err)
		assert.Equal(t, []map[string]string{
			{"type": "agent", "id": agentID.String(), "display_name": "Travel Assistant"},
		}, domainevent.NewReferences(refs).LogValue().Any())
	})

	t.Run("empty lookup returns nil", func(t *testing.T) {
		refs, err := store.DomainEventReferences().GetReferences(ctx, ports.DomainEventReferenceLookup{})
		require.NoError(t, err)
		assert.Nil(t, refs)
	})

	t.Run("reflects latest operator-defined names after rename", func(t *testing.T) {
		agent.DisplayName = "Flight Assistant"
		require.NoError(t, store.Agents().Update(ctx, agent))
		ps.Name = "Calendar full"
		declaring, err := store.Agents().Get(ctx, agentID)
		require.NoError(t, err)
		references := []storage.AgentReference{{AgentID: agentID, UpdatedAt: declaring.UpdatedAt}}
		require.NoError(t, store.PermissionSets().Update(ctx, ps, references))
		service.DisplayName = "Corporate Calendar"
		require.NoError(t, store.Services().Update(ctx, service, nil))

		refs, err := store.DomainEventReferences().GetReferences(ctx, ports.DomainEventReferenceLookup{
			AgentIDs:         []id.AgentID{agentID},
			PermissionSetIDs: []id.PermissionSetID{psID},
			ServiceIDs:       []id.ServiceID{serviceID},
		})
		require.NoError(t, err)
		assert.Equal(t, []map[string]string{
			{"type": "agent", "id": agentID.String(), "display_name": "Flight Assistant"},
			{"type": "permission_set", "id": psID.String(), "display_name": "Calendar full"},
			{"type": "service", "id": serviceID.String(), "display_name": "Corporate Calendar"},
		}, domainevent.NewReferences(refs).LogValue().Any())
	})

	t.Run("committed context transaction is ignored", func(t *testing.T) {
		txCtx, err := store.BeginTX(ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Rollback(txCtx) })
		require.NoError(t, store.Commit(txCtx))

		refs, err := store.DomainEventReferences().GetReferences(txCtx, ports.DomainEventReferenceLookup{
			AgentIDs:         []id.AgentID{agentID},
			PermissionSetIDs: []id.PermissionSetID{psID},
			ServiceIDs:       []id.ServiceID{serviceID},
		})
		require.NoError(t, err)
		assert.Equal(t, []map[string]string{
			{"type": "agent", "id": agentID.String(), "display_name": agent.DisplayName},
			{"type": "permission_set", "id": psID.String(), "display_name": ps.Name},
			{"type": "service", "id": serviceID.String(), "display_name": service.DisplayName},
		}, domainevent.NewReferences(refs).LogValue().Any())
	})
}

func TestDomainEventPostgresGetReferencesHonorsReadTimeout(t *testing.T) {
	pg := testbootstrap.RequireSharedPostgres(t)
	_, connectionURL, cleanup := pg.SetupMigratedDatabase(t)
	t.Cleanup(cleanup)
	store, err := postgres.NewAdapter(&ports.StorageConfig{
		Backend:  "postgres",
		Postgres: ports.PostgresConfig{ConnectionURL: connectionURL},
		Timeouts: ports.StorageTimeouts{Read: 250 * time.Millisecond},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NoError(t, store.Initialize(t.Context()))
	t.Cleanup(func() { require.NoError(t, store.Close(context.Background())) })
	db, err := sqlx.Connect("pgx", connectionURL)
	require.NoError(t, err)
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `LOCK TABLE agents IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)

	var storageErr *storage.StorageError
	refs, err := store.GetReferences(ctx, ports.DomainEventReferenceLookup{
		AgentIDs: []id.AgentID{id.NewAgentID()},
	})
	require.ErrorAs(t, err, &storageErr)
	require.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
	assert.Nil(t, refs)
	require.NoError(t, ctx.Err(), "reference lookup must use its own shorter deadline")
}
