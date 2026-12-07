# Contract: Definition Type, Ports, and Handler

**Feature**: `20261118-125900-domain-event-ledger` | FR-001 to FR-006, FR-008 to FR-011 | Research R2 to R4, R7 to R13

## 1. `internal/domain/domainevent`

The API is in [data-model.md](../data-model.md#domain-event-definition). Contract:

- `MustDefine` is called only in package-level `var` declarations of the emitting service package.
- A definition is passed to the logger as the value of the key `event` and nowhere else.
- `Definition` implements `slog.LogValuer` and `fmt.Stringer`. Both return the identifier.
- The package imports only the standard library and `internal/domain/id` for typed event references.

A guard test (`internal/adapters/telemetry`, beside `TestLoggedPrincipalsAreTyped`) type-checks
every `log/slog` call in `internal/` and `cmd/`, except ExtProc. It fails when a `domainevent.Definition`
is logged under a key other than `event`. LOGGING.md section 9 documents it.

## 2. Storage ports (`internal/ports/storage.go`)

```go
// DomainEventAppender stores domain events.
type DomainEventAppender interface {
	// Append stores one event and sets its RecordedAt. It never joins a transaction carried by
	// ctx. A duplicate ID returns StorageError{Kind: Conflict}.
	Append(ctx context.Context, event *model.DomainEvent) error
}

// DomainEventRetention deletes domain events.
type DomainEventRetention interface {
	// StorageTime samples the clock that assigns RecordedAt, outside any transaction in ctx.
	StorageTime(ctx context.Context) (time.Time, error)
	// DeleteRecordedBefore deletes up to limit events with RecordedAt before cutoff, oldest
	// first, and returns the number deleted.
	DeleteRecordedBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// DomainEventReferenceReader reads current operator-defined display names across
// entity types in one storage read, bypassing domain caches and without
// decrypting credentials. Missing IDs are omitted.
type DomainEventReferenceReader interface {
	GetReferences(ctx context.Context, lookup DomainEventReferenceLookup) ([]domainevent.Reference, error)
}
```

| Adapter | Location | Notes |
|---|---|---|
| Memory | `internal/adapters/storage/memory/domain_event.go`, `domain_event_references.go` | Stores an owned JSON snapshot of the attributes and copies the principal and actor strings. `DomainEventReferenceReader` resolves display names from the in-memory agent, permission-set, and service repositories. |
| PostgreSQL | `internal/adapters/storage/postgres/domain_event.go` | All methods use `a.db`, not `storageExecutor(ctx)` (research R4). `StorageTime` samples `statement_timestamp()` with the read timeout. `DeleteRecordedBefore` uses `DELETE ... WHERE id IN (SELECT id ... ORDER BY recorded_at, id LIMIT $2)`. `GetReferences` resolves agent, permission-set, and service names in one `UNION ALL` query with the read timeout. Each method uses `startStorageSpan` ([observability.md](./observability.md#spans)). |

No port has an update operation (FR-010). The only delete operation is the one of retention.

`storage.Adapter` (`internal/adapters/storage/factory.go`) gets the accessors `DomainEvents()
ports.DomainEventAppender`, `DomainEventRetention() ports.DomainEventRetention`, and
`DomainEventReferences() ports.DomainEventReferenceReader`.
Both adapters have compile-time assertions. All errors are `storage.StorageError` values.
Operations respect the configured storage timeouts.

Timestamp precision follows [the data model](../data-model.md#timestamp-precision). `Append`
preserves the caller's `OccurredAt` and sets `RecordedAt`. Memory retains occurrence nanoseconds;
the PostgreSQL row contains `OccurredAt.UTC().Truncate(time.Microsecond)` through pgx encoding.
Adapter tests must supply sub-microsecond input, not pre-truncated fixtures, to verify this boundary.

Decoded stdout JSON and stored attributes match for values that PostgreSQL can store as JSONB.
JSONB rejects U+0000 in strings and keys, unpaired surrogate escapes, numbers outside PostgreSQL's `numeric` range, and characters the database encoding cannot represent.
PostgreSQL rejects the append without writing a row. The handler reports the failed append and still forwards the original log record.
The memory adapter does not enforce PostgreSQL's JSONB limits. Adapter tests cover an escaped U+0000 in a nested string.

## 3. Ledger handler (`internal/adapters/telemetry/ledger_handler.go`)

```go
// NewLedgerHandler returns a slog.Handler that stores each record whose "event" attribute is a
// domainevent.Definition. fallback receives the failure record with the request context. It must
// not contain this handler, and it must start with a context handler: this handler adds no
// trace_id, actor, or calling_peer.
func NewLedgerHandler(appender ports.DomainEventAppender, fallback slog.Handler,
	writeTimeout time.Duration) slog.Handler
```

The handler obtains `otel.Meter("domain_events")` itself (OPENTELEMETRY.md section 1).
Tests install an SDK meter provider with a manual reader through the OTel globals, restore the
previous provider in cleanup, and do not run those global-mutating cases in parallel.

| Method | Contract |
|---|---|
| `Enabled` | True for `slog.LevelInfo` and above (FR-008). |
| `Handle` | No definition in the record or in the accumulated attributes: return nil. Otherwise build the event (research R7), call `Append` with `context.WithoutCancel(ctx)` and `writeTimeout`, record the duration, and on error follow research R8. Always return nil. |
| `WithAttrs` | Return a handler that includes the attributes, under the current group. |
| `WithGroup` | Nest later attributes under the group. A definition inside a group is not eligible. An inherited definition can still qualify if it remains the effective top-level `event` (FR-001, FR-012). |

For duplicate keys in the same JSON object, the last attribute wins, matching the value obtained
by decoding the operational JSON record. Process inherited attributes in attachment order,
then record attributes in record order, with each attribute under its applicable group.
Apply this rule before recognizing or promoting reserved fields: a final string or zero
definition under top-level `event` overrides an earlier typed event and causes no append.
A final valid definition replaces an earlier identifier and yields only one append. A group
remains scoped; a grouped `event` cannot replace a top-level `event`. Handler tests cover these
cases and duplicate principal and ordinary attribute keys across `WithAttrs` and the record.

Promotion reads top-level reserved fields by default. On an eligible grouped record, the ledger also promotes `actor` and `trace_id` that the context handler added.
These values take precedence over root values in their columns. The grouped document stays unchanged and retains the same fields as stdout JSON.
The context handler identifies which fields it added, but passes no raw identity to the ledger. Grouped call-site fields alone do not qualify for promotion.

Builder wiring (`internal/app/builder.go`), when `domain_events.enabled` is true:

```go
fallback := telemetry.NewContextHandler(telemetry.NewPrincipalPolicyHandler(baseHandler))
ledger := telemetry.NewLedgerHandler(b.storage.DomainEvents(), fallback, timeout)
fanout := telemetry.NewMultiHandler(baseHandler, ledger)
b.logger = slog.New(telemetry.NewContextHandler(telemetry.NewPrincipalPolicyHandler(fanout)))
```

When it is false, the chain is the chain on `main` today. The builder fails at start when the flag
is true and the storage adapter has no appender.

The failure record takes the path `ledger → context handler → principal policy → sinks`. The
context handler reads the request context, so the record has the same `trace_id` and `actor` as
the record that could not be stored. Context values survive `context.WithoutCancel`.

The principal policy handler must preserve a `domainevent.Definition` under `event` without calling
`Resolve`; otherwise its existing `render` resolves the marker to a string before the ledger
can recognise it. It still renders all principals, including groups and `WithAttrs`, before
fan-out. The ledger stores only those rendered strings, including `operator_principal` in the
attribute document. It never reconstructs an `id.Principal` or reads a raw identity from context.

No ledger-row read port, filter, cursor, or ledger read accessor is part of this feature. Tests observe storage
with explicit-column SQL, adapter-private state, or test-local append capture (research R11).
Future owner-facing readers must apply the definition visibility rule in ADR 20261118-125900-domain-events-as-typed-log-records, Decision 10.

## 4. Retention service (`internal/domain/domainevent/retention`)

```go
// NewService returns the retention service. It needs no ledger handler and no definition.
func NewService(repo ports.DomainEventRetention, cfg ports.DomainEventsRetentionConfig,
	logger *slog.Logger) (*Service, error)

// Run deletes expired events immediately and then at each interval, until ctx is cancelled.
// It returns only after the current delete has finished.
func (s *Service) Run(ctx context.Context)
```

The service is in its own package, so that `internal/domain/domainevent` imports only the standard
library and `internal/domain/id` (research R13). It follows `oauth2server.SessionCleanup`.
Each run samples `StorageTime` once and subtracts the configured period to fix its cutoff.
It calls `DeleteRecordedBefore(cutoff, batch_size)` until a call returns a short batch or an error, or the context ends.
If the clock sample fails, the run deletes nothing. Runs do not overlap. The first run starts immediately.
A failed run logs one `Error` record ([observability.md](./observability.md)) and retries at the next scheduled interval.
The service does not log retention-driven deletion.

SC-005 defines the healthy-operation age bound. Startup or re-enable can expose overdue rows.
Without concurrent retention deletes, the first successful recovery run removes every row older than its fixed cutoff.
With concurrent replicas, a short batch can end one run while expired rows remain for another run to delete.
If the competing run fails before it clears the backlog, later scheduled runs resume cleanup.
A successful run on one replica does not prove that recovery across the deployment is complete.
The healthy-operation bound resumes after overdue rows are cleared and subsequent runs meet SC-005's healthy-operation conditions.
Rows that expire after a run's cutoff are eligible for a later run.
Failures, downtime, and recovery have no fixed maximum row age. The service continues to retry while enabled.

The builder starts the service when `domain_events.enabled` is true, for every storage
adapter, and stops it on shutdown. When the flag is false, the builder does not create the
service (FR-009, SR-003).
