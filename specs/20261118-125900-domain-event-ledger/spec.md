# Feature Specification: Domain Event Ledger

**Feature**: `20261118-125900-domain-event-ledger`

**Created**: 2026-11-12

**Status**: Original design approved by jbspeakr on 2026-11-12. Review revisions and revised storage scope explicitly approved by the user in this conversation on 2026-11-18, as recorded in [plan.md](./plan.md#approval-items).

**Input**: Issue #188, "Activity API for the broker UI", reduced to its storage foundation. This
feature delivers the ledger, its retention, and the first stored event. Further events, the
activity API, the activity page, and the SSF transmitter are separate features that build on it.

## Scope

In scope:

- The domain event definition type and the ledger handler in the logger chain (ADR 20261118-125900-domain-events-as-typed-log-records).
- One ledger table with a flexible attribute document, repository ports, and both storage adapters.
- Append and retention ledger ports only. Ledger-row read ports belong to the future features that consume them.
- Retention: the broker deletes rows that are older than a configured period. It does not depend
  on any event type.
- The first domain event selected for the ledger: `consent.grant.revoked`.

Out of scope:

- Adding other domain events to the ledger. Later features select them separately.
- Erasure of the events of one principal on request. Retention limits how long a row stays.
- An API or UI that reads the ledger (issue #188 presentation requirements).
- SSF streams, Security Event Tokens, and their delivery guarantee.
- Events from ExtProc and agentgateway.
- A transactional guarantee between a state change and its ledger row (ADR 20261118-125900-domain-events-as-typed-log-records, Decision 5).

## Clarifications

### Session 2026-11-12

- Q: Should deletion of ledger rows under the configured retention policy be logged? → A: No; retention-driven deletion does not produce a log record. Retention failure logs remain unchanged.
- Q: Does retention-driven deletion need a deleted-row counter? → A: No; retention-driven deletion does not produce a counter metric. Retention failure logs remain unchanged.


## Delivery

The feature is delivered on one branch and in one pull request. The
pull request holds the documents and the code. [tasks.md](./tasks.md) gives the order of work.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A logged domain event is stored (Priority: P1)

An operator enables the ledger. A user revokes a grant. The broker stores one ledger row that says
who was affected, who acted, what happened, when, and which request it belonged to. The operator
did nothing else, and the service that revoked the grant only wrote its audit record.

**Why this priority**: Every consumer (activity page, SSF) needs stored events. Without this story
there is nothing to read.

**Independent Test**: Enable the ledger, revoke a grant through the end-user API, and read the
ledger table. The test needs no consumer API.

**Acceptance Scenarios**:

1. **Given** the ledger is enabled and Alice has created a grant for an agent, **When** Alice
   revokes the grant, **Then** the ledger has exactly one row for `consent.grant.revoked`.
   The row has Alice as principal and actor, the broker's trace ID for the request, and the agent ID and grant ID as attributes.
   The row names the agent, granted permission sets, and included services in `references`.
   Later renames and deletions leave the row unchanged, as required by [20261202-115313-domain-event-references](../../adrs/20261202-115313-domain-event-references.md).
   The grant creation audit record has no typed definition and adds no row.
2. **Given** the ledger is enabled and Alice has revoked her grant for an agent, **When** Alice
   revokes the grant again and receives `404`, **Then** the ledger still has exactly one row.
3. **Given** the ledger is disabled, **When** Alice revokes a grant, **Then** the revocation
   succeeds, the audit record with event `consent.grant.revoked` is logged, and the ledger has no
   row.
4. **Given** the ledger is enabled and the ledger write fails, **When** Alice revokes a grant,
   **Then** the revocation succeeds with `204`, the audit record is logged, the failure counter
   increases by one, and one `Error` record reports the failed write.
5. **Given** the ledger is enabled, Alice has a grant and a refresh session, and refresh cleanup fails,
   **When** Alice revokes the grant, **Then** the API returns `500`, the grant stays deleted, and
   the uncleaned refresh session row remains. Exactly one `consent.grant.revoked` row contains
   `refresh_cleanup=failed`, request identities, and the deleted grant's full audit snapshot:
   `valid_until`, `updated_at`, `granted_permission_sets`, and `revoked_at`.
   A repeated DELETE returns `404` and adds no ledger row.

---

### User Story 2 - An operator limits how long events are kept (Priority: P2)

An operator must not keep personal data longer than needed. The broker removes ledger rows that
are older than the retention period. The operator sets the period. Retention is part of the
ledger foundation: it works the same for every event type. It runs when the ledger is enabled.
One flag switches both.

**Why this priority**: The ledger holds principals. It must not store rows without retention
(ADR 20261118-125900-domain-events-as-typed-log-records, Decision 7).

**Independent Test**: Store two events, make one older than the retention period, wait for one
retention run, and read the ledger.

**Acceptance Scenarios**:

1. **Given** one broker replica and a ledger with one row older than the retention period and one newer row,
   **When** a retention run completes, **Then** the ledger holds only the newer row and no log
   record reports the deletion.

---

### Edge Cases

- The request context is cancelled after the commit and before the log call returns: the ledger
  write still completes or times out by its own timeout.
- The log call uses the context of a committed storage transaction: the ledger write uses the
  connection pool, not that transaction.
- `log.level` is `warn` or `error`: a domain event logged at `Info` is still stored.
- A logger was derived with `With(...)`: attributes added that way are part of the row.
- A record carries a nested group or a `slog.LogValuer` attribute: the row holds the resolved value.
- An operator event has no resource owner: the row has no principal and is never returned by a
  per-user query.
- A grant is deleted and the cleanup of its refresh sessions then fails: the deletion is
  committed, so the audit record of that branch is a `consent.grant.revoked` domain event.
  Grant deletion ends refresh authority: local refresh checks the active grant before issuing
  tokens, even when cleanup leaves session rows behind. `refresh_cleanup=failed` reports failed
  row cleanup, not continuing authorization. The operation still returns the cleanup error
  ([continuing consent](../../docs/configuration.md#continuing-consent-for-local-refresh)).
- The ledger is disabled after it stored rows: retention does not run, and the rows stay until
  the ledger is enabled again or an operator deletes them. The operations documentation states
  this.
- Several replicas run retention at the same time: each delete is idempotent and uses the storage clock.
  Rows at or newer than a run's fixed cutoff stay. A short batch can end one replica's run while expired rows remain.
  If the competing run fails before it clears the backlog, later scheduled runs resume cleanup.
- The ledger write times out: the result is unknown. The failure is counted, and the row can
  exist.
- The process stops between the commit and the ledger write: the row is missing. This is the
  accepted limit of ADR 20261118-125900-domain-events-as-typed-log-records.

## Concrete Example Journeys *(mandatory)*

The examples use trace IDs from valid `traceparent` headers. They assume that `telemetry.enabled`
and `telemetry.traces.enabled` are `true` and that `telemetry.traces.propagators` includes `tracecontext`.
When tracing is off, the broker generates a trace ID for the request instead.

### Journey 1 — Alice revokes a grant and the ledger records it (User Story 1, Scenarios 1 and 2)

**Cast**: Alice (`alice@example.com`, asserted by the SSO proxy as `X-Remote-User`); agent *Data
Analysis Assistant* (`550e8400-e29b-41d4-a716-446655440000`); Alice's grant for that agent
(`990e8400-e29b-41d4-a716-446655440020`) with permission set *GitHub Read Access*
(`770e8400-e29b-41d4-a716-446655440001`), including the GitHub service
(`880e8400-e29b-41d4-a716-446655440002`). All times are 2026-11-12 UTC. All IDs are synthetic.

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true   # default false; when false the ledger handler is not installed
```

All keys are in [contracts/configuration.md](./contracts/configuration.md).

**Step 2 — 10:15:00: Alice revokes the grant**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01

HTTP/1.1 204 No Content
```

**Step 3 — 10:15:00: the consent service writes its audit record after the delete commits**

The record on stdout, as LOGGING.md prescribes. It is the same with the ledger on or off.

```json
{
  "time": "2026-11-12T10:15:00.123456789Z",
  "level": "INFO",
  "msg": "grant revoked",
  "event": "consent.grant.revoked",
  "principal": "alice@example.com",
  "agent_id": "550e8400-e29b-41d4-a716-446655440000",
  "grant_id": "990e8400-e29b-41d4-a716-446655440020",
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
      "included_service_ids": ["880e8400-e29b-41d4-a716-446655440002"]
    }
  ],
  "references": [
    {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Data Analysis Assistant"},
    {"type": "permission_set", "id": "770e8400-e29b-41d4-a716-446655440001", "display_name": "GitHub Read Access"},
    {"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "GitHub"}
  ],
  "revoked_at": "2026-11-12T10:15:00.123Z",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "actor": "alice@example.com"
}
```

`valid_until` and `updated_at` are omitted here for brevity.

**Step 4 — 10:15:00: the ledger handler stores the same record**

| Column | Value |
|---|---|
| `id` | `019a7f3e-5b7b-7c1e-9d2a-3f4b5c6d7e8f` (UUIDv7, minted by the handler) |
| `event` | `consent.grant.revoked` |
| `occurred_at` | `2026-11-12T10:15:00.123456Z` |
| `principal` | `alice@example.com` |
| `actor` | `alice@example.com` |
| `trace_id` | `4bf92f3577b34da6a3ce929d0e0e4736` |
| `attributes` | `{"agent_id": "550e8400-…", "grant_id": "990e8400-…", "granted_permission_sets": [{"permission_set_id": "770e8400-…", "included_service_ids": ["880e8400-…"]}], "references": [{"type": "agent", "id": "550e8400-…", "display_name": "Data Analysis Assistant"}, {"type": "permission_set", "id": "770e8400-…", "display_name": "GitHub Read Access"}, {"type": "service", "id": "880e8400-…", "display_name": "GitHub"}], "revoked_at": "2026-11-12T10:15:00.123Z"}` |

`occurred_at` preserves the record's instant at PostgreSQL's microsecond precision: `.123456789Z`
becomes `.123456Z` by truncation, not rounding. See [timestamp precision](./data-model.md#timestamp-precision).

When an operator later renames the agent to *Research Assistant* and deletes it, the stored row
still contains *Data Analysis Assistant* and the original agent ID.

**Step 5 — 10:16:00: Alice revokes the grant again**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
traceparent: 00-5c0d7a2e9b8f4e3d8a1b2c3d4e5f6a7b-1a2b3c4d5e6f7a8b-01

HTTP/1.1 404 Not Found
Content-Type: application/json

{"error": "not found", "message": "no active grant exists for this agent"}
```

No grant exists, so the consent service changes no state and logs no audit record. The ledger
handler receives nothing to store.

**Observable result**: The ledger has one row for the revocation. Its event and attributes match the decoded stdout JSON.
When OTLP log export is enabled, the OpenTelemetry record has the same event identifier, resource identifiers, trace ID, and policy-rendered identities.
The bridge exports `granted_permission_sets` as formatted strings rather than JSON objects. The second revocation adds no row.

### Journey 2 — An old event expires (User Story 2, Scenario 1)

**Cast**: the operator of the broker; Alice's row from Journey 1
(`019a7f3e-5b7b-7c1e-9d2a-3f4b5c6d7e8f`, stored 2026-11-12 10:15:00 UTC); a second row for Bob
(`bob@example.com`, `019ae5d2-1c00-7a3b-8e4f-5a6b7c8d9e0f`, stored 2027-02-10 09:00:00 UTC).

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true
  retention:
    period: 2160h    # 90 days; a row older than this is deleted
    interval: 1h     # time between retention runs in each replica
    batch_size: 1000 # maximum rows per delete statement
```

**Step 2 — 2027-02-10 10:00:00: the ledger before the run**

| `id` | `event` | `principal` | `recorded_at` | Age |
|---|---|---|---|---|
| `019a7f3e-…` | `consent.grant.revoked` | `alice@example.com` | `2026-11-12T10:15:00Z` | 90 days minus 15 minutes |
| `019ae5d2-…` | `consent.grant.revoked` | `bob@example.com` | `2027-02-10T09:00:00Z` | 1 hour |

The run at 10:00:00 deletes nothing: no row is older than 90 days.

**Step 3 — 2027-02-10 11:00:00: the next run**

Alice's row is now 90 days and 45 minutes old. The run deletes it without logging the deletion.

**Observable result**: The ledger holds only Bob's row. No log record reports the deletion, and
retention-driven deletion produces no counter metric.

### Journey 3 — Alice revokes a grant while the ledger is disabled (User Story 1, Scenario 3)

**Cast**: as in Journey 1.

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: false   # the default; the ledger handler is not installed and retention does not run
```

**Step 2 — 10:15:00: Alice revokes the grant**

The request and the `204 No Content` response are those of Journey 1, Step 2.

**Step 3 — 10:15:00: the consent service writes its audit record**

The stdout record is the record of Journey 1, Step 3, with `"event": "consent.grant.revoked"`.

**Observable result**: The table `domain_events` has no row. No `domain_events.*` metric is
recorded.

### Journey 4 — The ledger write fails (User Story 1, Scenario 4)

**Cast**: as in Journey 1, with a new grant of Alice for the same agent
(`990e8400-e29b-41d4-a716-446655440021`), created after the revocation of Journey 1. A user has at
most one grant per agent. PostgreSQL rejects every insert into `domain_events`.

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true
  write_timeout: 1s
```

**Step 2 — 10:20:00: Alice revokes the grant**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
traceparent: 00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01

HTTP/1.1 204 No Content
```

**Step 3 — 10:20:00: the audit record and the failure record on stdout**

The audit record is the record of Journey 1, Step 3, with this request's grant ID and trace ID.
The ledger handler then logs one failure record to the operational sinks:

```json
{
  "time": "2026-11-12T10:20:00.131Z",
  "level": "ERROR",
  "msg": "domain event write failed",
  "event": "domain_event.ledger.write_failed",
  "failed_event": "consent.grant.revoked",
  "error_kind": "unknown",
  "duration_ms": 3,
  "trace_id": "0af7651916cd43dd8448eb211c80319c",
  "actor": "alice@example.com"
}
```

The record has no `principal`, no `error`, and none of the attributes of the failed event.
`error_kind` is the `storage.ErrorKind` of the failed insert; the adapter classifies an
unexpected database error as `unknown`.

**Step 4 — the metrics**

| Instrument | Attributes | Change |
|---|---|---|
| `domain_events.write_failures` | `error_kind="unknown"` | +1 |
| `domain_events.write.duration` | `outcome="failed"` | one measurement |

**Observable result**: The revocation succeeded and the grant is gone. The ledger has no row for
it.

### Journey 5 — Grant deletion commits but refresh cleanup fails

**Scenario**: [User Story 1, Scenario 5](#user-story-1---a-logged-domain-event-is-stored-priority-p1).

**Cast and initial state**: Alice and the agent, permission set, and GitHub service from Journey 1.
This independent example starts with an empty ledger and grant `990e8400-e29b-41d4-a716-446655440022`.
The grant has `valid_until=2027-02-12T10:24:00Z` and `updated_at=2026-11-12T10:24:00Z`.
A local refresh session refers to Alice, that agent, and that grant.
Refresh cleanup fails before it deletes the session row. Ledger writes succeed.
All times are 2026-11-12 UTC, and all IDs are synthetic.

**Step 1 — Broker configuration (excerpt)**

```yaml
domain_events:
  enabled: true
oauth2_authorization_server:
  mode: local
```

**Step 2 — 10:25:00: Alice revokes the grant**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
traceparent: 00-7ad1672827de54ee9559fc322d9142ad-c8be7c827a314442-01

HTTP/1.1 500 Internal Server Error
Content-Type: application/json

{"error": "internal server error", "message": "an unexpected error occurred"}
```

Before this response, the grant deletion commits and refresh cleanup returns an error.
The service emits one `consent.grant.revoked` audit record with `refresh_cleanup=failed` and then returns the cleanup error.
The `500` does not roll back the deletion.

**Step 3 — 10:25:00: the ledger stores the committed deletion**

Database inspection shows exactly one row. There is no ledger-reading API.
The row contains the request identities and the full deletion audit snapshot:

```json
{
  "id": "01a1cf4a-10dc-7c1e-9d2a-3f4b5c6d7e90",
  "event": "consent.grant.revoked",
  "occurred_at": "2026-11-12T10:25:00.124Z",
  "recorded_at": "2026-11-12T10:25:00.125Z",
  "principal": "alice@example.com",
  "actor": "alice@example.com",
  "trace_id": "7ad1672827de54ee9559fc322d9142ad",
  "attributes": {
    "agent_id": "550e8400-e29b-41d4-a716-446655440000",
    "grant_id": "990e8400-e29b-41d4-a716-446655440022",
    "valid_until": "2027-02-12T10:24:00Z",
    "updated_at": "2026-11-12T10:24:00Z",
    "granted_permission_sets": [
      {
        "permission_set_id": "770e8400-e29b-41d4-a716-446655440001",
        "included_service_ids": ["880e8400-e29b-41d4-a716-446655440002"]
      }
    ],
    "references": [
      {"type": "agent", "id": "550e8400-e29b-41d4-a716-446655440000", "display_name": "Data Analysis Assistant"},
      {"type": "permission_set", "id": "770e8400-e29b-41d4-a716-446655440001", "display_name": "GitHub Read Access"},
      {"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "GitHub"}
    ],
    "revoked_at": "2026-11-12T10:25:00.123456789Z",
    "refresh_cleanup": "failed"
  }
}
```

The audit timestamps use UTC RFC3339Nano. `revoked_at` is an audit observation, not the exact commit time.
The grant is absent, but the refresh session row remains.
That row grants no refresh authority: local refresh requires an active grant before token issuance.
Existing access tokens remain valid until expiry. Alice's connected GitHub OAuth2 session is not terminated by grant revocation.

**Step 4 — 10:26:00: Alice repeats the DELETE**

```http
DELETE /api/consent/agents/550e8400-e29b-41d4-a716-446655440000/grants HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com
traceparent: 00-8be2783938ef65ffa66a0d433ea253be-d9cf8d938b425553-01

HTTP/1.1 404 Not Found
Content-Type: application/json

{"error": "not found", "message": "no active grant exists for this agent"}
```

**Observable result**: The grant stays absent. The retry performs no refresh cleanup and emits no revocation audit record.
The uncleaned refresh session row remains, and the ledger still contains exactly the one row from Step 3.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: When the ledger is enabled, the broker MUST store one ledger row for each record that meets both conditions:
  the record is logged at `Info` or above, and its effective top-level `event` attribute is a domain event definition.
  No other record enters the ledger. An `event` inside an attribute group is not top-level.
  In each object, the last duplicate key wins. Inherited attributes precede record attributes, as [the handler contract](./contracts/ports.md) specifies.
- **FR-002**: A domain event definition MUST render in every log sink as its LOGGING.md
  section 2.2 identifier.
- **FR-003**: A ledger row MUST contain a unique time-ordered ID, the event identifier, the record
  time, the time of storage, the principal when the record has one, the actor and trace ID when
  the request context has them, and all other effective record attributes after duplicate-key resolution.
  An eligible grouped record promotes context-supplied `actor` and `trace_id` without removing them from the attribute group.
  The actor passes through the principal policy before promotion.
  The handler and memory adapter preserve record-time nanoseconds; PostgreSQL stores that instant
  truncated to microseconds, as defined in [timestamp precision](./data-model.md#timestamp-precision).
- **FR-004**: Storing a new event type or a new attribute MUST NOT need a schema migration or a
  change to an API contract.
- **FR-005**: The ledger write MUST NOT run in the storage transaction of the state change and
  MUST NOT use a transaction that the context carries.
- **FR-006**: A failed or timed-out ledger write MUST NOT change the result of the operation that
  logged the event. It MUST increase a failure counter and produce one `Error` log record that
  does not enter the ledger handler again.
- **FR-007**: The ledger MUST be controlled by one configuration flag that is off by default.
  When it is off, the broker stores no ledger rows and the logger chain is the chain without
  this feature.
- **FR-008**: The broker MUST log domain events selected for the ledger at `Info` or above. When the ledger is enabled,
  the broker MUST store these events independently of the operational sinks' configured `log.level` threshold.
- **FR-009**: The broker MUST delete ledger rows whose storage time is older than a configurable
  retention period, with a default of 90 days. Retention MUST run when FR-007 enables the
  ledger and MUST NOT run when the ledger is disabled. No separate key switches retention.
  Each run MUST use the clock that assigns the storage time and keep the same strict cutoff for every batch.
  Retention-driven deletion MUST NOT produce a log record or a counter metric. Retention
  failure logs remain unchanged.
- **FR-010**: A stored ledger row MUST NOT be updated by any operation. A row is removed only by FR-009.
- **FR-011**: Both storage adapters (memory and PostgreSQL) MUST implement the ledger repository.
- **FR-012**: The consent service package MUST declare `consent.grant.revoked` once. It MUST log it as a top-level `event` exactly once per committed grant deletion.
  A rejected or unchanged operation MUST NOT log `consent.grant.revoked`. The event MUST include the full grant snapshot:
  `principal`, `agent_id`, `grant_id`, `valid_until`, `updated_at`, `granted_permission_sets`, and `revoked_at`.
  If refresh cleanup fails, the event MUST add `refresh_cleanup=failed` without changing the operation's result.

### Domain Model

Domain Event Definition (value object), Domain Event Occurrence (append-only entity), Domain Event ID
(typed ID), and the ledger repository. Invariants are in [data-model.md](./data-model.md).

### Configuration Requirements

One flag enables the ledger (default off), with a write timeout and three retention settings.
All five settings support files, environment variables, and CLI flags, in that precedence order from lowest to highest.
Keys, defaults, flag names, and a YAML example are in [contracts/configuration.md](./contracts/configuration.md).

### API Requirements

- End-user API: no change.
- Admin API: no change.

### Database Requirements

- One new table, added by one migration with up and down scripts and migration tests (Principle IX).
- Promoted columns: ID, event identifier, record time, storage time, principal, actor, trace ID.
  All other attributes are one JSON document.
- Retain the storage-time index for retention and add indexes for principal and agent history,
  each ordered by record time and ID. Index the canonical `agent_id` JSON attribute without
  promoting it to a column. These indexes add no production reader port or endpoint.
- Table, column, and index names are in [data-model.md](./data-model.md).

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: A ledger row MUST NOT contain data that LOGGING.md section 6.1 prohibits. A ledger
  handler test MUST log a domain event with a credential attribute and assert that the
  credential is absent from the stored row. When an onboarded path handles a credential, a test
  on that path MUST also assert that the credential is absent from its stored row. The grant
  revocation path of this feature handles no credential.
- **SR-002**: The ledger MUST store only central principal-policy output for `principal`, `actor`,
  and `operator_principal`, identical to other sinks. It MUST NOT persist raw identities through
  another path. A future owner-facing reader MUST specify safe ownership matching across policy
  changes before exposing rows.
- **SR-003**: The ledger MUST NOT store rows without retention (ADR 20261118-125900-domain-events-as-typed-log-records, Decision 7). FR-009
  makes retention run whenever the ledger is enabled. The retention period MUST have an upper
  limit in the configuration validation. The operations documentation MUST state the period, how
  to change it, and that rows stay when the ledger is disabled after it stored rows.
- **SR-004**: This feature MUST NOT add an endpoint that reads the ledger.

### Key Entities

- **Domain Event Definition**: The single declaration of a domain event: its identifier and
  authoritative owner-visibility permission. Used as the `event` value of a log record. A future
  owner-facing consumer MUST require a known owner-visible definition, a supported projection,
  and matching authenticated ownership; its allow-list cannot override a visibility denial.
- **Domain Event**: One stored occurrence: ID, identifier, times, principal, actor, trace ID,
  attributes.
- **Domain Event Ledger**: The table of domain events and its repository.

*These terms and their relationship to domain events belong in the `ARCHITECTURE.md` glossary alongside implementation (T052), not before it.*

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: The onboarding of `consent.grant.revoked` changes at most three production code
  files, all in the consent service package. Besides them it changes only tests and documents,
  and no migration, schema, API contract, or builder wiring.
- **SC-002**: With the ledger disabled, every existing test passes. The only changed assertions
  in existing tests are those on the audit record of the grant revocation, whose key changes
  from `action` to `event`.
- **SC-003**: In the E2E suite, a grant revocation produces exactly one ledger row, and a rejected
  revocation produces none.
- **SC-004**: On the PostgreSQL adapter, the 99th percentile of the grant revocation request
  with the ledger on is at most 5 ms above the 99th percentile with the ledger off. The
  measurement protocol is in [plan.md](./plan.md#sc-004-measurement-protocol).
- **SC-005**: During healthy continuous operation, a row MUST be deleted within one retention
  interval plus the duration of its deleting run after its storage age exceeds the retention period.
  Healthy operation means every run succeeds, completes before the next scheduled start, and starts no more than one interval apart.
  Startup, re-enable, a shorter retention period, and failed runs can leave overdue rows.
  Startup and re-enable MUST trigger an immediate run. A failed run MUST be retried at the next scheduled interval.
  Without concurrent retention deletes, the first successful recovery run MUST delete every row older than its start-time cutoff.
  With concurrent replicas, a short batch can end one run while another run still has expired rows to delete.
  If that competing run fails, later scheduled runs MUST resume cleanup of the remaining backlog.
  A successful run on one replica does not prove that recovery across the deployment is complete.
  The healthy-operation bound resumes after overdue rows are cleared, provided subsequent runs meet the healthy-operation conditions.
  No fixed maximum age applies during downtime, disabled operation, failed runs, or recovery.

## Assumptions

- Audit records are logged after the mutation commits, as LOGGING.md section 8 requires. The
  grant revocation call site follows this today.
- The activity page tolerates a missing row in the crash window that ADR 20261118-125900-domain-events-as-typed-log-records accepts, because the
  Delegations and Sessions pages show current state from the source tables.
- Retention runs in the broker process on a timer, as the existing OAuth2 record cleanup does.
  It needs no separate workload.
- Grant revocation is low volume. High-volume events such as token issuance are onboarded only
  after SC-004 is measured.
