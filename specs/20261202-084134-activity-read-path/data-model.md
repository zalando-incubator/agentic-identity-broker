# Data Model: Activity Read Path

**Feature**: `20261202-084134-activity-read-path` | **Spec**: [spec.md](./spec.md) | **Research**: [research.md](./research.md)

The feature stores nothing. It reads the table `domain_events` of migration
`053_create_domain_events` and adds no table, column, index, or migration (DB-001).

## Domain concepts

| Concept | Kind | Package | Description |
|---|---|---|---|
| Activity Entry | Value object | `internal/domain/activity` | The owner-facing view of one Domain Event Occurrence. Exists only in a response. |
| Supported Activity Event | Value object | `internal/domain/activity` | An event identifier with the projection that states its allowed attributes. |
| Activity Cursor | Value object | `internal/domain/activity` | A position in the `(occurred_at, id)` order. Holds no identity. |
| Owner-Matchable Principal Policy | Declared property | `internal/ports` (`PrincipalPolicy.OwnerMatchable`) | A principal policy that is declared deterministic and one-to-one, so that a stored principal identifies exactly one principal. Activity is served only under such a policy. |
| Event Reference | Value object (existing) | `internal/domain/domainevent` | Type, ID, and recorded display name of a related object. Read here, never created. |
| Domain Event Occurrence | Entity (existing) | `internal/domain/model` | The stored row. Read here, never changed. |

No new entity and no new typed ID. `id.DomainEventID` identifies an entry.

## Columns that the read path uses

| Column | Use |
|---|---|
| `principal` | Ownership filter. Never returned. |
| `event` | Eligibility filter. Returned as `event`. |
| `occurred_at` | Order and position. Returned as `occurred_at`. |
| `id` | Tie-break and position. Returned as `id`. |
| `attributes` | Input of the projection. Never returned as a whole. |
| `actor`, `trace_id`, `recorded_at` | Not selected. |

## Activity Entry

```go
package activity

type Entry struct {
	ID         id.DomainEventID
	Event      string
	OccurredAt time.Time
	Attributes map[string]any // only values that the event's projection allowed
}

type Page struct {
	Entries    []Entry // never nil
	NextCursor string  // empty on the last page
}
```

Invariants:

- `Event` is an eligible identifier.
- `Attributes` is never nil and holds no key that the projection of `Event` does not allow.
- `Entries` holds at most the effective limit, in `occurred_at` descending, then `id` descending.
- `NextCursor` is set exactly when a further eligible occurrence exists for the owner.

## Supported Activity Event and eligibility

```go
type projection func(stored map[string]any) map[string]any

var supportedEvents = map[string]projection{
	"consent.grant.revoked": projectGrantRevoked,
}
```

At construction the service receives the current definitions (`domainevent.Definitions()` in the
builder). An identifier is eligible when all three conditions hold (FR-009):

1. It is a key of `supportedEvents`.
2. A definition with that name is in the supplied definitions.
3. That definition's `OwnerVisible()` is true.

The eligible set is fixed for the life of the process. Only eligible identifiers reach the storage
query.

## Projection of `consent.grant.revoked`

| Stored attribute | Form check | Result when the check fails |
|---|---|---|
| `agent_id` | String in the canonical UUID form (see the definition that follows) | Attribute omitted |
| `grant_id` | String in the canonical UUID form | Attribute omitted |
| `granted_permission_sets` | List. Each element is an object with a UUID `permission_set_id`. | Whole attribute omitted |
| `references` | List. Each element is checked on its own, see below. | Element omitted; attribute omitted when no element remains |
| every other key | — | Never copied |

The canonical UUID form is the form that the broker writes: 36 characters in the groups
8-4-4-4-12, with lowercase hexadecimal digits. Every UUID check of this file uses it. A value in
another form that `uuid.Parse` accepts (uppercase digits, braces, a `urn:uuid:` prefix) fails the
check. The projection returns a valid string unchanged.

The projection builds new values. For `granted_permission_sets` it writes only the
`permission_set_id` of each element. It copies no other member of a stored element. The stored
element has `granted_capability_ids` since the capability model (ADR
`20261127-190555-capability-model`) and `included_service_ids` in an older occurrence. One rule
serves both stored forms.

### References (FR-022)

An element of `references` is returned when all of these hold:

- It is an object with the members `type`, `id`, and `display_name`. Other members are not copied
  and do not omit the element.
- `type` is `agent`, `permission_set`, or `service`.
- `id` is a string in the canonical UUID form.
- `display_name` is a string of valid UTF-8 with at most 255 bytes.

At most 64 elements are returned, in stored order. The stored list is already sorted by `type`
and `id` and has no duplicates (ADR `20261202-115313-domain-event-references`, Decision 5). The
reader does not sort, deduplicate, truncate a name, or look one up. `references_truncated` is
never copied.

## Activity Cursor

```go
type position struct {
	OccurredAt time.Time
	ID         id.DomainEventID
}
```

Wire form: 25 bytes in base64url without padding, 34 characters.

| Bytes | Content |
|---|---|
| 0 | Version, `0x01` |
| 1–8 | `OccurredAt.UnixMicro()`, big-endian, signed |
| 9–24 | The ID |

Rules:

- The cursor of a page is the position of its last entry, taken from the values that storage
  returned (FR-016).
- Parsing rejects any value that is not exactly 34 characters of canonical base64url with
  version `0x01` and a microsecond count of zero or more (FR-017). It never falls back to
  "no cursor".
- A parsed position is always in whole microseconds, as every stored `occurred_at` is.
- A cursor that points past the oldest occurrence, or to an occurrence that no longer exists, is
  valid and gives the rows after that position.
- A cursor holds no principal, no eligibility, and no limit. A request can change `limit` between
  pages.

## Ownership

```text
stored principal == PrincipalPolicy.Render(authenticated principal)
```

The service computes the right side once for each request and passes it to the read port as a
string. The port compares it literally. A request is served only when
`PrincipalPolicy.OwnerMatchable()` is true and the ledger is enabled; otherwise the service
returns `ErrUnavailable` before it reads (FR-007, FR-019).

## Timestamp precision

PostgreSQL stores `occurred_at` in whole microseconds. The cursor carries microseconds, so a
cursor holds exactly the stored instant of an entry, and no cursor has a sub-microsecond
remainder. A negative microsecond count is rejected, because no occurrence is older than the Unix
epoch and such an instant can be outside the range of `timestamptz`. The response writes
`occurred_at` with `time.RFC3339Nano` in UTC, which gives at most six fractional digits.

## State

An Activity Entry has no state and no lifecycle. An entry appears when the ledger stores its
occurrence and disappears when retention deletes it.

## Volume

One event type, well below one event for each user and day. A page returns at most 101 rows from
storage. The event filter is a residual filter on the principal index scan, so the scan can
examine more rows for a user who has rows that are not eligible (research R14). The
estimate of the ledger feature, about 4.5 million rows in 90 days after later events are
onboarded, does not change the cost of a page, which follows the principal index in order.
