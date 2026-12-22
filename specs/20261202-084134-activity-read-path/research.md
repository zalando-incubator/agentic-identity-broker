# Research: Activity Read Path

**Feature**: `20261202-084134-activity-read-path` | **Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

The Technical Context of the plan has no open `NEEDS CLARIFICATION`. This file records the design
decisions and the sources that were read on 2026-12-07 at commit `017246a` of `main`. The
decisions were revised on 2026-12-11 at commit `a1ae731` of `main`, which removed the in-memory
storage, added the capability model, and raised the End-User API to `2.3.0`.

## R1 — Where the reader lives

**Decision**: A new domain package `internal/domain/activity` with one service.

**Rationale**: ADR `20261118-125900-domain-events-as-typed-log-records`, Decision 10, separates
consumers from the ledger: "Sentences and SSF mappings belong to the consumer and are keyed by
identifier." Activity is a consumer context with its own rules: which events it supports, which
attributes leave the broker, and how a history is paged. Issues #537 and #538 extend the same
package. `internal/domain/domainevent` imports only the standard library and `internal/domain/id`
and must not learn about one consumer.

**Alternatives considered**: `internal/domain/domainevent/activity` beside `retention` (rejected:
retention is part of the ledger foundation, activity is a consumer); `internal/domain/consent`
(rejected: every later event type would depend on the consent package).

## R2 — Read port

**Decision**: `ports.DomainEventOwnerReader` with one method, `ListByPrincipal`, in
`internal/ports/storage.go`. The contract is in [contracts/ports.md](./contracts/ports.md).

**Rationale**: Issue #525 names the operation. The port takes the rendered principal as a string,
because storage must not know the principal policy. It returns a narrow record with `ID`, `Event`,
`OccurredAt`, and `Attributes`. `model.DomainEvent` is not reused: the reader would have to leave
`Principal`, `Actor`, `TraceID`, and `RecordedAt` empty, and a partly filled entity misleads its
next user. The narrow record also keeps the SQL projection explicit and minimal (root `AGENTS.md`,
"Explicit SQL columns").

**Alternatives considered**: add the method to `DomainEventAppender` (rejected: Interface
Segregation, ADR `004-storage-layer-architecture`); return `model.DomainEvent` (rejected above);
return the attribute document as raw JSON bytes (rejected: the service needs a map, and decoding
in the adapter keeps one decoding rule, per ports.md section 1).

## R3 — How the service learns the stored form of a principal

**Decision**: A new port `ports.PrincipalPolicy` in `internal/ports/principal_policy.go`:
`Render(id.Principal) string` and `OwnerMatchable() bool`. `internal/adapters/telemetry`
implements it over the existing `principalPolicy` function. A constant beside that function
declares the property. The builder passes the implementation to the activity service.

**Rationale**: The policy lives in `internal/adapters/telemetry/principal_handler.go`
(`var principalPolicy = identityPrincipalPolicy`). A domain package cannot import an adapter
(Principle VI). The ledger stores the output of this one function (LOGGING.md section 5.1,
rule 4), so the reader must use the same function to compare.

A check for each request, "the rendering equals the input", is not enough. A policy that
lower-cases principals returns the input for `alice@example.com` and would still hand her the rows
of `Alice@example.com`. The property is a property of the policy, not of one value. It is therefore
declared, and a guard test pins the declaration to the identity policy (SR-006).

**Rule for a later policy change**: A change of the principal policy ships in two releases.
Release 1 sets the declaration to not owner-matchable and changes nothing else. Activity is then
unavailable for every user (R9). Release 1 runs on every replica before release 2 changes the
policy. A row holds no mark of the policy that rendered its principal, so rows from before and
after the change cannot be matched safely: a value from one policy can equal the value of another
person under the other policy. Replicas share the ledger, so a release that turns off only its own
read leaves an older replica reading rows of the new policy. No rollback to a build before release
1 is permitted while such rows exist. The change that declares the new policy owner-matchable must
first decide how old rows are matched. An unavailable history is better than a wrong one.
`ARCHITECTURE.md` section 4.3 and a comment at the constant state this rule.

**Rule for a principal-source change**: Owner matching also assumes that a principal value
identifies the same person while rows with that value exist. A change of the configured principal
source (the pre-authentication header, or the JWT issuer and `principal_expression`) can break this
without a policy change. Before such a change, the operator confirms that each value still
identifies the same person, or deletes the stored data of each value that the new source can give
to another person. Grants and sessions depend on the same rule.

History: the maintainer added the two-release rule and the principal-source rule on 2026-12-17,
after two architecture findings in the CodeRabbit reviews of the pull request.

The declaration is a statement that a test can only spot-check. A policy that breaks the property
for inputs outside the guard's table is not detected, so a reviewer of a policy change must read
the rule.

**Alternatives considered**: pass a `func(id.Principal) (string, bool)` (rejected: an interface is
the repository's form for a boundary, and the two questions are separate); render in the HTTP
handler (rejected: conditional logic belongs to the domain service); compare with the raw
principal and ignore the policy (rejected: correct only by accident under the identity policy, and
silently wrong after a policy change); store a second, stable owner key in each row (rejected: a
raw identity side channel contradicts Decision 7 of
`20261118-125900-domain-events-as-typed-log-records` and needs a migration); mark each row with
the policy that rendered it (deferred to the change that introduces a second policy: it needs a
migration and a write-path change, with no benefit while one policy exists).

## R4 — Eligibility

**Decision**: The activity service computes the eligible identifiers once, at construction. The
builder passes `domainevent.Definitions()`. For each supported activity event, the identifier is
eligible when a definition with that name exists and `OwnerVisible()` is true. The storage query
receives only eligible identifiers.

**Rationale**: FR-009 and FR-015 require that a hidden occurrence uses no page slot and leaves no
trace. A filter after the query cannot give that. Definitions are registered by package-level
`MustDefine` calls, which run before the builder. Passing the definitions as a constructor
argument lets unit tests cover the unknown and the not-owner-visible branch without a test-only
production API.

The supported-event list is keyed by the identifier string, not by an import of
`consent.GrantRevoked`. That keeps `activity` independent of the emitting packages, as the ledger
ADR prescribes for consumers.

**Alternatives considered**: resolve on each request (rejected: definitions cannot change after
start); import the emitting package's definition (rejected: couples the consumer to every
producer).

## R5 — Projection and form checks

**Decision**: Each supported event has a projection function from the stored attribute map to the
entry's attribute map. It copies only allowed keys, and only after a form check. Details are in
[data-model.md](./data-model.md#projection-of-consentgrantrevoked).

- `agent_id`, `grant_id`: a string in the canonical 36-character UUID form with lowercase digits,
  as the broker writes it. Otherwise omitted.
- `granted_permission_sets`: checked as a whole. Every element must have a UUID
  `permission_set_id`, and no other content is copied. One malformed element omits the whole
  attribute.
- `references`: checked for each element (FR-022). A malformed or unsupported element is omitted,
  and the others stay.

**Rationale**: A partial `granted_permission_sets` would tell a user that less access was revoked
than was. A missing attribute is honest. References only name objects, so a missing name is
harmless and the client has a fallback for it.

**Capability model**: Since ADR `20261127-190555-capability-model` a stored element is
`{permission_set_id, granted_capability_ids}`. An occurrence from before that change has
`{permission_set_id, included_service_ids}`. The entry returns `permission_set_id` only, for both
forms. The end-user API shows no capability to a user (End-User API `2.3.0` adds capabilities
only to the AuthZEN permit), so a capability ID in an entry is an identifier that the user cannot
resolve or see elsewhere. The stored record has no capability name. The services that lost
access are in the `service` references, which consent derives from the granted capabilities at
event time. A later version can add an optional capability member to an element without a
breaking change (API-004).

**Alternatives considered for the capability model**: return `granted_capability_ids` (rejected:
it discloses identifiers that no end-user operation shows, with no name to show for them);
return `included_service_ids` for older occurrences only (rejected: two entry forms for one
event, for the few rows of the days between the ledger and the capability model); derive service
IDs for each permission set when activity is read (rejected: FR-022 forbids a lookup at read
time, and the capability definitions can change after the event).

**Alternatives considered**: copy allowed keys without a form check (rejected: SR-004, a row
written by another build could carry any JSON); typed structs with `json.Unmarshal` (rejected: an
unknown extra member inside an allowed object would need `DisallowUnknownFields` and would then
drop valid data when a producer adds a member).

## R6 — Cursor format

**Decision**: A cursor is 25 bytes in base64url without padding (34 characters): one version byte
`0x01`, the event time as a big-endian signed 64-bit count of microseconds since the Unix epoch,
and the 16 bytes of the ID. Parsing is strict: exact length, canonical base64url, known version,
and a microsecond count of zero or more. The cursor is not signed and not encrypted.

**Rationale**: FR-017 requires an opaque position. Ownership and eligibility are re-applied on
every request (FR-008), so a forged cursor gives no access. The root `AGENTS.md` rule "Extend, do
not duplicate" names JWE as the mechanism for ephemeral state. JWE protects state that must be
confidential or trusted. A cursor is neither: it is validated input, like `limit`. A sealed cursor
would also fail between two pages when the JWE key rotates. Microseconds are the precision of
the stored `occurred_at`, so every cursor holds an instant that a row can have, and the adapter
needs no rule for a bound between two stored instants. A negative count is rejected: no
occurrence is older than the Unix epoch, and an instant far before it is outside the range of
`timestamptz`. The largest count is inside that range. The version byte lets #538 bind a cursor
to filter values later.

**Alternatives considered**: JWE or HMAC (rejected above); a JSON payload in
base64 (rejected: longer, and tempts clients to read it); the bare ID (rejected: the keyset needs
the event time, and a lookup by ID fails after retention deleted the row); nanoseconds in the
cursor (rejected: only the removed in-memory storage kept nanoseconds, and PostgreSQL then needs
a third statement for a bound that no stored row can equal).

**Consequence for the spec**: An unsigned cursor validates syntax and version only, matching
FR-017 and US3.6 ("a cursor value that the broker cannot read").

## R7 — PostgreSQL query and index

**Decision**: Use two explicit statements (never `$3 IS NULL OR ...`, which can stop PostgreSQL
from pushing the cursor tuple into an `Index Cond`):

First page (`Before == nil`):

```sql
SELECT id, event, occurred_at, attributes
FROM domain_events
WHERE principal = $1
  AND event = ANY($2::text[])
ORDER BY occurred_at DESC, id DESC
LIMIT $3
```

Cursor page (`Before != nil`):

```sql
SELECT id, event, occurred_at, attributes
FROM domain_events
WHERE principal = $1
  AND event = ANY($2::text[])
  AND (occurred_at, id) < ($3::timestamptz, $4::uuid)
ORDER BY occurred_at DESC, id DESC
LIMIT $5
```

The adapter rejects a `Before.OccurredAt` with a sub-microsecond remainder as a validation error
before it queries. The service never sends one, because a parsed cursor is in whole microseconds
(R6).

The query runs on the pool with the read timeout. An integration test reads the plan with
`EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)` on a populated, analyzed table (following
`internal/adapters/storage/postgres/user_session_test.go:948-963`) and asserts for both the first
page and a cursor page that the plan uses `idx_domain_events_principal`, has no `Sort` node, and
for a cursor page seeks past the cursor bound in the scan's `Index Cond`
(`ROW(occurred_at, id) < ROW(`) rather than scanning from the newest row and filtering (DB-002).

**Rationale**: Migration `053_create_domain_events` creates
`idx_domain_events_principal ON domain_events (principal, occurred_at DESC, id DESC)`. Separating
the first-page and cursor statements matches `listExpiringSessionsFirstPageQuery` /
`listExpiringSessionsAfterCursorQuery` and lets PostgreSQL use `(occurred_at, id) < ($3, $4)` as
an `Index Cond` boundary. Every stored `timestamptz` value is in whole microseconds, and so is
every cursor, so the row comparison is exact. The event filter is a residual filter on the scan.
`uuid` values compare bytewise in PostgreSQL. `principal` is
`TEXT` with the database collation; PostgreSQL does not allow a nondeterministic collation as a
database default, so `=` is bytewise equality.

**Alternatives considered**: a single `$3 IS NULL OR (occurred_at, id) < ($3, $4)` query (rejected:
the `OR` with a nullable parameter lets the planner scan from the newest row and apply the cursor
as a filter); a new index on `(principal, event, occurred_at DESC, id DESC)` (rejected: DB-001,
and no measured need); `storageExecutor(ctx)` (rejected: a read of the ledger never joins a
caller's transaction, as the other ledger methods).

## R8 — One storage adapter and the shared fake

**Decision**: Only the PostgreSQL adapter implements `ListByPrincipal`. The accessor
`DomainEventOwners()` is added to `storage.Adapter`, to the interface `app.Storage`, and to the
shared fake `tests/storagefake`. The default reader of the fake returns no record.

**Rationale**: ADR `20261204-150000-postgres-only-storage` removed the in-memory storage, and
Principle IX requires the PostgreSQL adapter only. Decision 3 of that ADR gives the tests that
wire a whole `app.Storage` without PostgreSQL one shared fake, which changes with each new
repository on `app.Storage`. Domain and handler unit tests use local doubles of the two ports,
as that decision requires. The fake does not copy the paging behavior of the adapter: the
PostgreSQL integration tests are the only tests of that behavior.

**Alternatives considered**: a paging implementation in `tests/storagefake` (rejected: a second
implementation of the read rules that no production code uses).

## R9 — Availability

**Decision**: The service exposes `Available() bool` and returns `ErrUnavailable` from `List` when
`domain_events.enabled` is false or `PrincipalPolicy.OwnerMatchable()` is false. The handler checks
`service.Available()` immediately after verifying the principal and before parsing `RawQuery`, so
every authenticated request to an unavailable deployment gets `404` (including requests with
invalid or unsupported query parameters). `Service.List` keeps the `ErrUnavailable` check first as
defense in depth. The route is always registered inside the authenticated router. The builder logs
one `Warn` record (`activity.read.disabled`) at start when the ledger is enabled and the policy is
not owner-matchable.

**Rationale**: FR-007 and FR-019 require one unavailable result for every authenticated request in
both cases, and `404` is the sole availability signal. Registration behind
`RequirePrincipalMiddleware` gives `401` before `404`, so an unauthenticated caller learns nothing
about the deployment. A service that is always constructed keeps the builder free of conditional
route wiring.

**Alternatives considered**: do not register the route when disabled (rejected: chi's default
`404` has another body, and the SPA fallback must not answer under `/api`).

## R10 — HTTP handler

**Decision**: A new package `internal/adapters/http/handlers/activity` with `ListHandler`. After
confirming the principal in context, it checks `service.Available()`, parses `r.URL.RawQuery`
strictly with `url.ParseQuery`, calls the service, and writes the response. It holds no business
rule.

- `r.URL.Query()` MUST NOT be used because it silently drops malformed pairs (such as
  `?limit=5&x=%`, `?limit=5;x=1`, or `?limit=%ZZ`). A `url.ParseQuery(r.URL.RawQuery)` error
  returns `400` with `query parameter is not supported` and no event data.
- Only `limit` and `cursor` are accepted. Any other key is `400` with a message that does not
  name the key.
- A repeated or an empty `limit` or `cursor` is `400` with the message of that parameter. An empty
  value is a value that FR-014 or FR-017 rejects, so it does not get the message for a key that
  is not defined.
- `limit` must match `^[1-9][0-9]{0,2}$` (canonical decimal without a sign or leading zeros;
  FR-014). The service checks the range 1 to 100 and applies the default 50.
- The service returns typed errors: `ErrInvalidLimit`, `ErrInvalidCursor`, `ErrUnavailable`. On
  any other error, `SecurityContextMiddleware` has already captured the authenticated reader as
  `actor` at the perimeter (`ListHandler` also calls `FinalizeRequestSecurityContext` as an
  idempotent safeguard), and the handler logs `activity.read.failed` with `error_kind` and writes
  `500` with the generic body.

**Rationale**: `UserInfoHandler` for `/api/me` is in `handlers/consent`, whose package comment is
"consent management APIs". Activity is not consent, and #538 will grow the handler. The handler
follows the JSON pattern of `handlers/approval` (`writeJSON`, `writeError`).

## R11 — Response format

**Decision**: `occurred_at` is written with `time.RFC3339Nano` in UTC, which drops trailing zeros.
The body is `{"data": [...], "next_cursor": "..."}` with `next_cursor` omitted on the last page.
`data` is always a list, never `null`. `attributes` is always an object. Error bodies use the
existing `{"error", "message"}` form with the codes `bad request`, `not found`, and
`internal server error`.

**Rationale**: The `data` envelope and the error form are those of the consent operations. The
API's `info.version` rises from `2.3.0` to `2.4.0`: the change is additive. Version `2.3.0` is
the contract of the capability model (issue #579).

**Pagination convention**: This is the first paginated operation of the end-user API. Later
paginated operations of that API use the same form: the query parameters `limit` and `cursor`, the
entries under `data`, and an optional `next_cursor` that is present exactly when a further page
exists. The cursor is opaque to clients. A limit out of range is rejected, not clamped.
`ARCHITECTURE.md` states the convention. Offset pagination was rejected: a new event shifts every
later page.

**Note for the API confirmation**: `granted_permission_sets` in an activity entry has the form of
the stored audit record, a list of objects. Each object has `permission_set_id` only (R5).
The consent operations use the same name for a map keyed by permission set ID. The entry keeps the
stored form, because FR-011 serves stored attributes under their canonical keys. The maintainer
confirms this with the contract (API-005).

## R12 — Observability

**Decision**: One new span, `storage.list_by_principal.domain_event`, from `startStorageSpan`. No
domain span, no metric, no audit record. The handler logs a failed read at `Error` with
`error_kind`. Details are in [contracts/observability.md](./contracts/observability.md).

**Rationale**: OPENTELEMETRY.md section 3.1 requires a span for each storage repository method and
allows a domain span only for an operation that an operator must see separately. One request makes
one storage call. LOGGING.md section 8 requires an audit record for a state change and for a
security-critical operation; reading one's own history is neither, and FR-005 forbids a ledger
row.

## R13 — Tests

**Decision**:

- E2E: one Ginkgo file, one `It` for each of the 18 acceptance scenarios. Each test gets its own
  migrated PostgreSQL database, as the existing ledger E2E file does
  (`bootstrap.NewPostgresFixture`, `fixtures.DomainEventConfig`). Rows that a real revocation
  cannot produce are seeded through the production port `DomainEvents().Append`. Assertions that
  need a stored value read the table with the existing helper `helpers.CommittedDomainEvents`.
- Adapter (DB-003): the cases of [contracts/ports.md](./contracts/ports.md) section 1 run against
  PostgreSQL in `tests/integration/storage/infra/`, with the query plan and the read timeout.
- Paging at scale (SC-003, SC-004): the service on the PostgreSQL adapter, in the same directory.
- Unit tests for the service, the cursor, the projection, the handler, the policy guard, and the
  builder wiring. They use local doubles of the two ports and the shared fake `tests/storagefake`.

**Rationale**: The E2E and integration suites start embedded PostgreSQL through
`tests/postgrestest` and need no Docker (ADR `20261210-160625-embedded-postgres-test-servers`).
The fixture `fixtures.DomainEventConfig` already takes the ledger switch as a parameter, so the
feature adds no configuration fixture. The E2E file needs no new production symbol to compile:
it uses HTTP, `DomainEvents().Append`, and the SQL helper.

## R14 — Performance

**Decision**: No latency gate in this feature.

**Rationale**: A response holds at most 100 entries, and the query follows an index in order. The
only event is low volume. The ledger plan's SC-004 measured the write path; a read gate has no
baseline to protect yet. The event filter is a residual filter on the principal index scan (R7),
so a user with many rows that are not eligible costs a longer scan. Issue #540 measures
high-volume events before it onboards them. An index other than `idx_domain_events_principal`
needs a measured query first.

## R15 — Documents that change

| Document | Change |
|---|---|
| `api/enduser/openapi.yaml` | New operation, schemas, and examples; version `2.4.0` |
| `docs/api/enduser-api.md` | Section "Activity": what a user gets and how to page |
| `docs/configuration.md`, `examples/config/domain-events.yaml`, `cmd/agentic-identity-broker/root.go`, chart `values.yaml`, `values.schema.json` (description only), and `README.md` | The description of `domain_events.enabled` also names the activity API, and `charts/agentic-identity-broker/README.md` replaces its sentence "There is no principal-erasure operation or ledger-read API." No key, default, schema constraint, or template changes |
| `ARCHITECTURE.md` | Section 4.3 naming `internal/domain/activity` and `internal/adapters/http/handlers/activity` with the rule for a principal policy change (R3, forward and rollback), glossary terms, pagination convention (R11), and the End-User API `2.4.0` paragraph in section 5. The Domain Event Ledger glossary entry and section 4.3 say today that the ledger has no reader. Both change. |
| `AGENTS.md`, `internal/AGENTS.md`, `internal/ports/AGENTS.md`, `internal/adapters/AGENTS.md` | Glossary, package map, port catalogue. The ledger rows of `internal/ports/AGENTS.md` ("No ledger read or update port") and `internal/adapters/AGENTS.md` ("Keep ledger ports … write-only") change together with the port, before the adapters. |
| `docs/reference/telemetry-descriptions.yaml`, `docs/reference/telemetry.md` | The new span, then `just telemetry-doc` |

## R16 — One ADR for owner matching and pagination

**Decision**: The feature adds one ADR, `20261216-071624-activity-owner-matching-and-pagination`. It
records the rule for a principal policy change (R3) and the pagination convention of the end-user
API (R11). It extends Decision 7 of `20261118-125900-domain-events-as-typed-log-records`.

**Rationale**: The feature follows two Accepted ADRs and deviates from neither.
`20261118-125900-domain-events-as-typed-log-records` already binds a consumer of the ledger
(Decision 10: a known owner-visible definition, the consumer's own allow-list, matching
ownership), and `20261202-115313-domain-event-references` already binds the disclosure of
references (Decision 9). The remaining choices (read port, package, keyset paging, cursor format,
strict query parameters, `404`) are feature design, recorded in the spec and in this file.

Two rules reach beyond this feature. Decision 7 requires that a per-owner reader resolves the
principal-policy contract before it exposes rows, and the rule for a policy change binds every
later change of that security control. The pagination convention binds every later paginated
end-user operation. Principle II protects such rules only as an ADR, so the ADR records both.
`ARCHITECTURE.md` states them for readers of the design.

**History**: The plan first chose no ADR (2026-12-07). The architecture review of pull request 675
(findings F1 and F5) showed that both rules were then protected only by `ARCHITECTURE.md` and a
code comment. The maintainer chose one ADR for both on 2026-12-16.

**Alternatives considered**: an ADR for all design decisions of the feature (rejected: it repeated
the spec and the Accepted ADRs); no ADR, with the rules in `ARCHITECTURE.md` only (the first
choice; rejected after the review); an ADR for the policy rule only, with the convention stated as
specific to this operation (rejected: a second paginated operation would then need its own
decision).
