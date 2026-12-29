//go:build integration

package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"math/big"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	testbootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

const ownerReaderEvent = "test.owner.recorded"

var ownerReaderInstant = time.Date(2026, time.December, 2, 10, 20, 0, 456000000, time.UTC)

func appendOwnerEvent(t *testing.T, store *storageadapter.Adapter, event string, principal, actor *string, occurredAt time.Time, attributes map[string]any) id.DomainEventID {
	t.Helper()
	occurrence := &model.DomainEvent{
		ID:         id.NewDomainEventID(),
		Event:      event,
		OccurredAt: occurredAt,
		Principal:  principal,
		Actor:      actor,
		Attributes: attributes,
	}
	require.NoError(t, store.DomainEvents().Append(t.Context(), occurrence))
	return occurrence.ID
}

func ownerRecordIDs(records []ports.DomainEventOwnerRecord) []id.DomainEventID {
	ids := make([]id.DomainEventID, len(records))
	for i, record := range records {
		ids[i] = record.ID
	}
	return ids
}

func sortedDescending(ids []id.DomainEventID) []id.DomainEventID {
	sorted := slices.Clone(ids)
	slices.SortFunc(sorted, func(a, b id.DomainEventID) int { return bytes.Compare(b[:], a[:]) })
	return sorted
}

func ownerQuery(principal string) ports.DomainEventOwnerQuery {
	return ports.DomainEventOwnerQuery{StoredPrincipal: principal, Events: []string{ownerReaderEvent}, Limit: 100}
}

func TestDomainEventOwnerReaderComparesPrincipalLiterally(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	principals := []string{
		"alice@example.com",
		"Alice@example.com",
		" alice@example.com ",
		"alice@example.com ",
		"alice%",
		"alice_",
		"alicex",
		"%",
		"_",
	}
	stored := make(map[string]id.DomainEventID, len(principals))
	for _, principal := range principals {
		stored[principal] = appendOwnerEvent(t, store, ownerReaderEvent, &principal, nil, ownerReaderInstant, nil)
	}

	for _, principal := range principals {
		t.Run(principal, func(t *testing.T) {
			records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ownerQuery(principal))
			require.NoError(t, err)
			require.Equal(t, []id.DomainEventID{stored[principal]}, ownerRecordIDs(records))
		})
	}

	t.Run("unknown principal", func(t *testing.T) {
		records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ownerQuery("alice"))
		require.NoError(t, err)
		require.Empty(t, records)
	})
}

func TestDomainEventOwnerReaderMatchesThePrincipalColumnOnly(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	alice, bob := "alice@example.com", "bob@example.com"
	appendOwnerEvent(t, store, ownerReaderEvent, nil, nil, ownerReaderInstant, nil)
	appendOwnerEvent(t, store, ownerReaderEvent, nil, &alice, ownerReaderInstant, nil)
	appendOwnerEvent(t, store, ownerReaderEvent, &bob, &alice, ownerReaderInstant, nil)
	own := appendOwnerEvent(t, store, ownerReaderEvent, &alice, &bob, ownerReaderInstant, nil)

	records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ownerQuery(alice))
	require.NoError(t, err)
	require.Equal(t, []id.DomainEventID{own}, ownerRecordIDs(records))
}

func TestDomainEventOwnerReaderFiltersEvents(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	alice := "alice@example.com"
	first := appendOwnerEvent(t, store, "test.owner.first", &alice, nil, ownerReaderInstant, nil)
	appendOwnerEvent(t, store, "test.owner.second", &alice, nil, ownerReaderInstant.Add(time.Second), nil)
	third := appendOwnerEvent(t, store, "test.owner.third", &alice, nil, ownerReaderInstant.Add(2*time.Second), nil)

	t.Run("listed events", func(t *testing.T) {
		records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ports.DomainEventOwnerQuery{
			StoredPrincipal: alice, Events: []string{"test.owner.first", "test.owner.third", "test.owner.absent"}, Limit: 100,
		})
		require.NoError(t, err)
		require.Equal(t, []id.DomainEventID{third, first}, ownerRecordIDs(records))
		assert.Equal(t, "test.owner.third", records[0].Event)
		assert.Equal(t, "test.owner.first", records[1].Event)
	})

	t.Run("identifier is compared literally", func(t *testing.T) {
		records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ports.DomainEventOwnerQuery{
			StoredPrincipal: alice, Events: []string{"test.owner.%", "TEST.OWNER.FIRST"}, Limit: 100,
		})
		require.NoError(t, err)
		require.Empty(t, records)
	})

	for name, events := range map[string][]string{"nil event list": nil, "empty event list": {}} {
		t.Run(name, func(t *testing.T) {
			records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ports.DomainEventOwnerQuery{
				StoredPrincipal: alice, Events: events, Limit: 100,
			})
			require.NoError(t, err)
			require.Empty(t, records)
		})
	}
}

func TestDomainEventOwnerReaderOrderPositionAndLimit(t *testing.T) {
	store, db := newDomainEventStorage(t)
	alice := "alice@example.com"
	var oldest, middle, newest []id.DomainEventID
	for range 3 {
		oldest = append(oldest, appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant, nil))
		middle = append(middle, appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant.Add(time.Microsecond), nil))
		newest = append(newest, appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant.Add(time.Hour), nil))
	}
	ordered := slices.Concat(sortedDescending(newest), sortedDescending(middle), sortedDescending(oldest))
	instants := map[id.DomainEventID]time.Time{}
	for _, eventID := range oldest {
		instants[eventID] = ownerReaderInstant
	}
	for _, eventID := range middle {
		instants[eventID] = ownerReaderInstant.Add(time.Microsecond)
	}
	for _, eventID := range newest {
		instants[eventID] = ownerReaderInstant.Add(time.Hour)
	}
	list := func(t *testing.T, before *ports.DomainEventPosition, limit int) []ports.DomainEventOwnerRecord {
		t.Helper()
		query := ownerQuery(alice)
		query.Before, query.Limit = before, limit
		records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), query)
		require.NoError(t, err)
		return records
	}

	t.Run("descending instants, then descending IDs", func(t *testing.T) {
		records := list(t, nil, 100)
		require.Equal(t, ordered, ownerRecordIDs(records))
		for _, record := range records {
			assert.True(t, instants[record.ID].Equal(record.OccurredAt), "occurred_at of %s", record.ID)
			assert.Equal(t, ownerReaderEvent, record.Event)
		}
	})

	t.Run("limit", func(t *testing.T) {
		require.Equal(t, ordered[:4], ownerRecordIDs(list(t, nil, 4)))
		require.Equal(t, ordered[:1], ownerRecordIDs(list(t, nil, 1)))
	})

	t.Run("position is exclusive at every row", func(t *testing.T) {
		for i, eventID := range ordered {
			position := &ports.DomainEventPosition{OccurredAt: instants[eventID], ID: eventID}
			require.Equal(t, ordered[i+1:], ownerRecordIDs(list(t, position, 100)), "position %d", i)
		}
	})

	t.Run("position and limit", func(t *testing.T) {
		position := &ports.DomainEventPosition{OccurredAt: instants[ordered[1]], ID: ordered[1]}
		require.Equal(t, ordered[2:5], ownerRecordIDs(list(t, position, 3)))
	})

	t.Run("position below the oldest row", func(t *testing.T) {
		position := &ports.DomainEventPosition{OccurredAt: ownerReaderInstant.Add(-time.Microsecond), ID: ordered[0]}
		require.Empty(t, list(t, position, 100))
	})

	t.Run("position above the newest row", func(t *testing.T) {
		position := &ports.DomainEventPosition{OccurredAt: ownerReaderInstant.Add(2 * time.Hour), ID: id.DomainEventID{}}
		require.Equal(t, ordered, ownerRecordIDs(list(t, position, 100)))
	})

	t.Run("largest and smallest position of a cursor", func(t *testing.T) {
		largest := &ports.DomainEventPosition{OccurredAt: time.UnixMicro(math.MaxInt64), ID: id.DomainEventID(uuid.Max)}
		require.Equal(t, ordered, ownerRecordIDs(list(t, largest, 100)))
		smallest := &ports.DomainEventPosition{OccurredAt: time.UnixMicro(0), ID: id.DomainEventID{}}
		require.Empty(t, list(t, smallest, 100))
	})

	t.Run("position at a row that no longer exists", func(t *testing.T) {
		carol := "carol@example.com"
		var own []id.DomainEventID
		for offset := range 3 {
			instant := ownerReaderInstant.Add(time.Duration(offset) * time.Minute)
			own = append(own, appendOwnerEvent(t, store, ownerReaderEvent, &carol, nil, instant, nil))
		}
		slices.Reverse(own)
		removed := own[1]
		result, err := db.ExecContext(t.Context(), `DELETE FROM domain_events WHERE id = $1`, removed)
		require.NoError(t, err)
		affected, err := result.RowsAffected()
		require.NoError(t, err)
		require.EqualValues(t, 1, affected)
		query := ownerQuery(carol)
		records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), query)
		require.NoError(t, err)
		require.Equal(t, []id.DomainEventID{own[0], own[2]}, ownerRecordIDs(records))
		query.Before = &ports.DomainEventPosition{OccurredAt: ownerReaderInstant.Add(time.Minute), ID: removed}
		records, err = store.DomainEventOwners().ListByPrincipal(t.Context(), query)
		require.NoError(t, err)
		require.Equal(t, []id.DomainEventID{own[2]}, ownerRecordIDs(records))
	})
}

func TestDomainEventOwnerReaderValidatesInput(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	alice := "alice@example.com"
	appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant, nil)
	appendOwnerEvent(t, store, ownerReaderEvent, nil, nil, ownerReaderInstant, nil)

	for name, change := range map[string]func(*ports.DomainEventOwnerQuery){
		"empty principal": func(q *ports.DomainEventOwnerQuery) { q.StoredPrincipal = "" },
		"limit of zero":   func(q *ports.DomainEventOwnerQuery) { q.Limit = 0 },
		"negative limit":  func(q *ports.DomainEventOwnerQuery) { q.Limit = -1 },
		"position with a nanosecond remainder": func(q *ports.DomainEventOwnerQuery) {
			q.Before = &ports.DomainEventPosition{OccurredAt: ownerReaderInstant.Add(time.Hour + time.Nanosecond), ID: id.NewDomainEventID()}
		},
		"position with a sub-microsecond remainder": func(q *ports.DomainEventOwnerQuery) {
			q.Before = &ports.DomainEventPosition{OccurredAt: ownerReaderInstant.Add(time.Hour + 999*time.Nanosecond), ID: id.NewDomainEventID()}
		},
		"empty principal with an empty event list": func(q *ports.DomainEventOwnerQuery) { q.StoredPrincipal, q.Events = "", nil },
	} {
		t.Run(name, func(t *testing.T) {
			query := ownerQuery(alice)
			change(&query)
			records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), query)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
			assert.Equal(t, "ListByPrincipal", storageErr.Operation)
			assert.Nil(t, records)
		})
	}
}

func TestDomainEventOwnerReaderDecodesAttributes(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	alice := "alice@example.com"
	empty := appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant, nil)
	nested := appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant.Add(time.Second), map[string]any{
		"agent_id": "0f9d4c2e-1111-4222-8333-444455556666",
		"nested":   map[string]any{"items": []any{"original", map[string]any{"count": float64(2)}}},
		"nothing":  nil,
	})
	read := func(t *testing.T) []ports.DomainEventOwnerRecord {
		t.Helper()
		records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ownerQuery(alice))
		require.NoError(t, err)
		require.Equal(t, []id.DomainEventID{nested, empty}, ownerRecordIDs(records))
		return records
	}

	records := read(t)
	require.NotNil(t, records[1].Attributes, "a stored empty document is an empty map")
	require.Empty(t, records[1].Attributes)
	want := map[string]any{
		"agent_id": "0f9d4c2e-1111-4222-8333-444455556666",
		"nested":   map[string]any{"items": []any{"original", map[string]any{"count": json.Number("2")}}},
		"nothing":  nil,
	}
	require.Equal(t, want, records[0].Attributes)

	records[0].Attributes["agent_id"] = "changed"
	records[0].Attributes["nested"].(map[string]any)["items"].([]any)[0] = "changed"
	records[1].Attributes["added"] = true
	again := read(t)
	require.Equal(t, want, again[0].Attributes)
	require.Empty(t, again[1].Attributes)
}

func TestDomainEventOwnerReaderKeepsNumbersExact(t *testing.T) {
	store, _ := newDomainEventStorage(t)
	alice := "alice@example.com"
	// float64 cannot hold the first value exactly and cannot hold the second value at all.
	appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant, map[string]any{
		"beyond_float_precision": json.Number("9007199254740993"),
		"beyond_float_range":     json.Number("1e309"),
	})

	records, err := store.DomainEventOwners().ListByPrincipal(t.Context(), ownerQuery(alice))
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, json.Number("9007199254740993"), records[0].Attributes["beyond_float_precision"])
	stored, isNumber := records[0].Attributes["beyond_float_range"].(json.Number)
	require.True(t, isNumber, "%T", records[0].Attributes["beyond_float_range"])
	got, parsed := new(big.Int).SetString(stored.String(), 10)
	require.True(t, parsed, stored.String())
	require.Zero(t, new(big.Int).Exp(big.NewInt(10), big.NewInt(309), nil).Cmp(got), stored.String())
}

func TestDomainEventOwnerReaderHonorsReadTimeout(t *testing.T) {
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
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx, err := db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `LOCK TABLE domain_events IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)

	for name, before := range map[string]*ports.DomainEventPosition{
		"first page":  nil,
		"cursor page": {OccurredAt: ownerReaderInstant, ID: id.NewDomainEventID()},
	} {
		t.Run(name, func(t *testing.T) {
			query := ownerQuery("alice@example.com")
			query.Before = before
			records, err := store.ListByPrincipal(ctx, query)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			require.Equal(t, storage.ErrorKindTimeout, storageErr.Kind)
			assert.Nil(t, records)
			require.NoError(t, ctx.Err(), "the owner read must use its own shorter deadline")
		})
	}
}

func TestDomainEventOwnerReaderIgnoresTransactionInContext(t *testing.T) {
	store, db := newDomainEventStorage(t)
	alice := "alice@example.com"
	committed := appendOwnerEvent(t, store, ownerReaderEvent, &alice, nil, ownerReaderInstant, nil)
	read := func(t *testing.T, ctx context.Context) {
		t.Helper()
		records, err := store.DomainEventOwners().ListByPrincipal(ctx, ownerQuery(alice))
		require.NoError(t, err)
		require.Equal(t, []id.DomainEventID{committed}, ownerRecordIDs(records))
	}

	t.Run("open transaction", func(t *testing.T) {
		txCtx, err := store.BeginTX(t.Context())
		require.NoError(t, err)
		defer func() { require.NoError(t, store.Rollback(txCtx)) }()
		read(t, txCtx)
		var statements []string
		require.NoError(t, db.SelectContext(t.Context(), &statements, `SELECT query FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND state = 'idle in transaction'`))
		require.Len(t, statements, 1, "the context must carry an open transaction")
		assert.NotContains(t, statements[0], "domain_events", "the read must not run on the connection of the transaction")
	})

	t.Run("committed transaction", func(t *testing.T) {
		txCtx, err := store.BeginTX(t.Context())
		require.NoError(t, err)
		require.NoError(t, store.Commit(txCtx))
		read(t, txCtx)
	})

	t.Run("rolled back transaction", func(t *testing.T) {
		txCtx, err := store.BeginTX(t.Context())
		require.NoError(t, err)
		require.NoError(t, store.Rollback(txCtx))
		read(t, txCtx)
	})
}

type ownerExplainPlan struct {
	NodeType   string             `json:"Node Type"`
	IndexName  string             `json:"Index Name"`
	IndexCond  string             `json:"Index Cond"`
	ActualRows float64            `json:"Actual Rows"`
	Plans      []ownerExplainPlan `json:"Plans"`
}

func (p *ownerExplainPlan) walk(visit func(*ownerExplainPlan)) {
	visit(p)
	for i := range p.Plans {
		p.Plans[i].walk(visit)
	}
}

// lastOwnerStatement returns the text of the statement that the adapter's pool sent last.
func lastOwnerStatement(t *testing.T, db *sqlx.DB) string {
	t.Helper()
	var statement string
	require.NoError(t, db.GetContext(t.Context(), &statement, `SELECT query FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid() AND query LIKE '%FROM domain_events%'
		ORDER BY query_start DESC LIMIT 1`))
	return statement
}

func TestDomainEventOwnerReaderQueryPlan(t *testing.T) {
	store, db := newDomainEventStorage(t)
	ctx := t.Context()
	const indexName = "idx_domain_events_principal"
	const owner = "owner-7@example.com"
	events := []string{ownerReaderEvent, "test.owner.other"}

	// 20 000 rows: 40 owners with 500 rows each, three event identifiers, and equal instants in pairs.
	_, err := db.ExecContext(ctx, `
		INSERT INTO domain_events (id, event, occurred_at, principal, attributes)
		SELECT gen_random_uuid(),
			(ARRAY['test.owner.recorded', 'test.owner.other', 'test.owner.hidden'])[1 + n % 3],
			$1::timestamptz - (n / 80) * interval '1 minute',
			'owner-' || (n % 40) || '@example.com',
			'{"agent_id": "0f9d4c2e-1111-4222-8333-444455556666"}'::jsonb
		FROM generate_series(1, 20000) AS n
	`, ownerReaderInstant)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `ANALYZE domain_events`)
	require.NoError(t, err)

	const limit = 51
	firstPage, err := store.DomainEventOwners().ListByPrincipal(ctx, ports.DomainEventOwnerQuery{StoredPrincipal: owner, Events: events, Limit: limit})
	require.NoError(t, err)
	require.Len(t, firstPage, limit)
	firstStatement := lastOwnerStatement(t, db)
	last := firstPage[limit-1]
	position := &ports.DomainEventPosition{OccurredAt: last.OccurredAt, ID: last.ID}
	cursorPage, err := store.DomainEventOwners().ListByPrincipal(ctx, ports.DomainEventOwnerQuery{StoredPrincipal: owner, Events: events, Before: position, Limit: limit})
	require.NoError(t, err)
	require.Len(t, cursorPage, limit)
	cursorStatement := lastOwnerStatement(t, db)
	require.NotEqual(t, firstStatement, cursorStatement, "the adapter uses one statement per page kind")

	for _, page := range []struct {
		name      string
		statement string
		args      []any
		cursor    bool
	}{
		{name: "first page", statement: firstStatement, args: []any{owner, pq.Array(events), limit}},
		{name: "cursor page", statement: cursorStatement, args: []any{owner, pq.Array(events), position.OccurredAt, position.ID, limit}, cursor: true},
	} {
		t.Run(page.name, func(t *testing.T) {
			var raw []byte
			require.NoError(t, db.GetContext(ctx, &raw, `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) `+page.statement, page.args...))
			var explain []struct {
				Plan ownerExplainPlan `json:"Plan"`
			}
			require.NoError(t, json.Unmarshal(raw, &explain))
			require.Len(t, explain, 1)
			var scan *ownerExplainPlan
			explain[0].Plan.walk(func(node *ownerExplainPlan) {
				assert.NotContains(t, node.NodeType, "Sort", "the index gives the order: %s", raw)
				if node.IndexName == indexName && (node.NodeType == "Index Scan" || node.NodeType == "Index Only Scan") {
					scan = node
				}
			})
			require.NotNil(t, scan, "the plan must scan %s: %s", indexName, raw)
			assert.Contains(t, scan.IndexCond, "principal = ", "the scan is bound to one owner: %s", raw)
			assert.InDelta(t, limit, scan.ActualRows, 0, "the scan returns no row beyond the limit: %s", raw)
			if page.cursor {
				assert.Contains(t, scan.IndexCond, "ROW(occurred_at, id) < ROW(", "a cursor page seeks past the cursor position: %s", raw)
			}
		})
	}
}
