# Contract: Observability

**Feature**: `20261202-084134-activity-read-path` | FR-005, FR-020 | `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`

## Spans

| Span | Scope | Kind | Created by |
|---|---|---|---|
| `storage.list_by_principal.domain_event` | `storage` | Client | `startStorageSpan` in the PostgreSQL `ListByPrincipal` |

The span has the attributes of every storage span (`db.system`, `db.operation`). It has no
principal, no event identifier list, and no cursor.

The feature adds no domain span. One request makes one storage call, which the HTTP server span
and the storage span already show (OPENTELEMETRY.md section 3.1).

`docs/reference/telemetry-descriptions.yaml` gets a description of the span, and
`just telemetry-doc` regenerates `docs/reference/telemetry.md`.

## Metrics

None. The HTTP server metrics cover the operation.

## Log records

All records use a `*Context` method and a string `event`. None has a typed definition, so none
enters the ledger (FR-005).

| Message | Level | `event` | Attributes | Emitted when |
|---|---|---|---|---|
| `activity read failed` | `Error` | `activity.read.failed` | `error_kind` | The service returns an error other than the three typed errors |
| `activity is unavailable` | `Warn` | `activity.read.disabled` | `reason` = `principal_policy` | One time at start, when the ledger is enabled and the principal policy is not owner-matchable |

Rules:

- No record contains the cursor, the `limit` value, a query parameter name or value, an event ID,
  or any stored attribute.
- No record has a `principal` attribute. `SecurityContextMiddleware` finalizes the request
  security context at the perimeter for `GET /api/me/activity`, so the context handler adds the
  authenticated reader as `actor` rather than `anonymous` on `activity.read.failed`.
  `ListHandler` also calls `FinalizeRequestSecurityContext` as an idempotent safeguard matching
  the consent write handlers.
- `activity read failed` has no `error` value. A storage error can quote a row. `error_kind` is
  the `storage.ErrorKind`, or `unknown`.
- A rejected request (`400`), an unavailable result (`404`), and a successful read write no
  record. A read changes no state and is not an audit event (LOGGING.md section 8).

## Tests

- A span test asserts the name, the kind, and the error status of the storage span.
- A handler test asserts that a failed read logs `activity.read.failed` with the authenticated
  reader as `actor` (not `anonymous`), without the cursor, and without an `error` value.
- A handler test with a capturing `slog.Handler` asserts that no log record emitted on a
  successful, rejected, unavailable, or failed read carries a `domainevent.Definition` (FR-005).
- The E2E scenario US1.1 reads all rows of `domain_events` with the existing helper
  `helpers.CommittedDomainEvents` before and after two activity reads and asserts that the rows
  do not change (FR-005).
- The existing static guard test for typed definitions keeps passing as a supplementary check.
