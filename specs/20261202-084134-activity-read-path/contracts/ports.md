# Contract: Ports, Service, and Handler

**Feature**: `20261202-084134-activity-read-path` | FR-001 to FR-022 | Research R1 to R10

## 1. Storage port (`internal/ports/storage.go`)

```go
// DomainEventPosition is a point in the ledger order (occurred_at, id).
type DomainEventPosition struct {
	OccurredAt time.Time
	ID         id.DomainEventID
}

// DomainEventOwnerQuery selects one page of the occurrences of one owner.
type DomainEventOwnerQuery struct {
	// Principal is the stored, policy-rendered owner value. It is compared literally.
	Principal string
	// Events are the event identifiers to include.
	Events []string
	// Before is an exclusive upper bound in the ledger order. Nil starts at the newest.
	Before *DomainEventPosition
	// Limit is the maximum number of records.
	Limit int
}

// DomainEventOwnerRecord is the part of an occurrence that an owner-facing reader uses.
type DomainEventOwnerRecord struct {
	ID         id.DomainEventID
	Event      string
	OccurredAt time.Time
	Attributes map[string]any
}

// DomainEventOwnerReader reads the occurrences of one owner, outside any transaction in ctx.
type DomainEventOwnerReader interface {
	// ListByPrincipal returns at most Limit records whose principal equals Principal and whose
	// event is in Events, ordered by OccurredAt descending and then ID descending. An empty
	// Principal or a Limit below 1 is a validation error. An empty Events returns no record.
	ListByPrincipal(ctx context.Context, query DomainEventOwnerQuery) ([]DomainEventOwnerRecord, error)
}
```

Contract for both adapters:

- A row without a principal never matches. An empty `Principal` is rejected, so it cannot select
  such rows.
- The comparison of `Principal` is bytewise. `%`, `_`, and case have no special meaning.
- `Before` excludes the position itself: a record is returned when
  `(OccurredAt, ID) < (Before.OccurredAt, Before.ID)`. IDs compare bytewise. On PostgreSQL,
  where stored `occurred_at` values are whole microseconds, a `Before.OccurredAt` with a
  sub-microsecond remainder compares `occurred_at < floor(Before.OccurredAt) + 1µs` without the
  ID tie-break, so that both adapters return identical rows for any cursor (research R7).
- `Attributes` is a decoded copy. A change to it does not change the stored row. A stored empty
  document gives an empty, non-nil map.
- All errors are `storage.StorageError` values. The read uses the configured read timeout.
- The method never joins a transaction that `ctx` carries.

| Adapter | Location | Notes |
|---|---|---|
| Memory | `internal/adapters/storage/memory/domain_event.go` | Under the ledger lock: select, order, cut at the position, limit, decode a copy (research R8). |
| PostgreSQL | `internal/adapters/storage/postgres/domain_event.go` | Pool query of research R7 with `startStorageSpan(ctx, "storage.list_by_principal.domain_event", "ListByPrincipal")`. Explicit columns `id, event, occurred_at, attributes`. |

`storage.Adapter` (`internal/adapters/storage/factory.go`) gets the accessor
`DomainEventOwners() ports.DomainEventOwnerReader`. Both adapters have a compile-time assertion.

## 2. Principal policy port (`internal/ports/principal_policy.go`)

```go
// PrincipalPolicy describes how the broker renders principals into log records and the ledger.
type PrincipalPolicy interface {
	// Render returns the value that every log sink and the ledger hold for principal.
	Render(principal id.Principal) string
	// OwnerMatchable reports whether Render is declared deterministic and one-to-one, so that a
	// stored value identifies exactly one principal.
	OwnerMatchable() bool
}
```

`internal/adapters/telemetry` implements it:

- `Render` calls the same `principalPolicy` function that the principal policy handler uses.
- `OwnerMatchable` returns the constant `principalPolicyOwnerMatchable`, declared next to
  `principalPolicy`. It is `true` for the identity policy.
- A guard test fails when `principalPolicyOwnerMatchable` is `true` and `principalPolicy` changes
  any value of a table of principals (mixed case, surrounding spaces, non-ASCII, `%`, `_`, long
  values) (SR-006).

ExtProc shares the telemetry package (`027-extproc-telemetry-shared-dependency`) and does not use
the new type.

## 3. Activity service (`internal/domain/activity`)

```go
type ListRequest struct {
	Principal id.Principal
	Limit     *int   // nil applies the default
	Cursor    string // empty starts at the newest
}

var (
	ErrUnavailable   = errors.New("activity is not available")
	ErrInvalidLimit  = errors.New("limit is out of range")
	ErrInvalidCursor = errors.New("cursor is not valid")
)

func NewService(
	reader ports.DomainEventOwnerReader,
	policy ports.PrincipalPolicy,
	definitions []domainevent.Definition,
	enabled bool,
) (*Service, error)

func (s *Service) Available() bool
func (s *Service) List(ctx context.Context, request ListRequest) (Page, error)
```

`List` runs these steps in order and stops at the first failure:

1. `ErrUnavailable` when the ledger is disabled or the policy is not owner-matchable.
2. A zero principal is an error. The handler has already returned `401` for it.
3. `ErrInvalidLimit` unless the limit is absent or from 1 to 100. Absent means 50.
4. `ErrInvalidCursor` unless the cursor is empty or parses strictly.
5. No eligible identifier gives an empty page without a storage call.
6. `ListByPrincipal` with the rendered principal, the eligible identifiers, the position, and
   limit + 1.
7. The first `limit` records are projected to entries. A further record sets `NextCursor` to the
   position of the last returned entry.

The package imports `internal/domain/domainevent`, `internal/domain/id`, and `internal/ports`. It
does not import an emitting package, an adapter, or `internal/app`.

## 4. HTTP handler (`internal/adapters/http/handlers/activity`)

`ListHandler.ServeHTTP` for `GET /api/me/activity`:

| Step | Result |
|---|---|
| No principal in the context | `401` (in production, `RequirePrincipalMiddleware` runs first and writes `{"error": "<reason>"}` with no `message`, or `400`/`503` for middleware errors; a direct handler call without a principal writes `401`, `unauthorized`, `authentication required`) |
| `!service.Available()` (or `ErrUnavailable` from `List`) | `404`, `not found`, `activity is not available` (runs before query validation so every authenticated request to an unavailable deployment gets `404`) |
| `url.ParseQuery(r.URL.RawQuery)` returns an error (invalid percent-encoding or `;` separator; `r.URL.Query()` MUST NOT be used) | `400`, `bad request`, `query parameter is not supported` |
| A query key other than `limit` or `cursor` | `400`, `bad request`, `query parameter is not supported` |
| `limit` is repeated, is empty, or does not match `^[1-9][0-9]{0,2}$`, or `ErrInvalidLimit` | `400`, `bad request`, `limit must be between 1 and 100` |
| `cursor` is repeated or empty, or `ErrInvalidCursor` | `400`, `bad request`, `cursor is not valid` |
| Any other error | `500`, `internal server error`, `an unexpected error occurred` |
| Success | `200` with the body of [activity-api.md](./activity-api.md) |

The handler holds no rule about ownership, eligibility, availability policy, or attributes; it
delegates availability to `service.Available()` before parsing `RawQuery`, and `Service.List`
retains the same `ErrUnavailable` check first as defense in depth. An error message never repeats
a value of the request, a cursor included. The message for an undefined query key or an
undecodable raw query never names the key or quotes the query. An empty `cursor` is rejected by
the handler, because the empty `ListRequest.Cursor` means "no cursor" (FR-017).

## 5. Wiring

- `internal/app/handlers.go`: `EnduserHandlers.Activity *activity.ListHandler`.
- `internal/app/builder.go`: construct the service with `b.storage.DomainEventOwners()`,
  `telemetry.PrincipalPolicy()`, `domainevent.Definitions()`, and `b.config.DomainEvents.Enabled`,
  after the domain services whose packages declare definitions. Fail the build when the storage
  accessor is nil.
- `internal/adapters/http/routing/enduser.go`: `authRouter.Get("/me/activity", ...)` inside the
  authenticated router, always registered.
