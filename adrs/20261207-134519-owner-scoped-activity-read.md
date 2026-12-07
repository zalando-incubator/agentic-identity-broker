# Owner-Scoped Activity Read of the Domain Event Ledger

**Status**: Proposed
**Date**: 2026-12-07
**Feature**: `20261202-084134-activity-read-path` (issues [#525](https://github.com/zalando-incubator/agentic-identity-broker/issues/525) and [#526](https://github.com/zalando-incubator/agentic-identity-broker/issues/526))
**Extends**: `20261118-125900-domain-events-as-typed-log-records` (Decisions 7 and 10) and `20261202-115313-domain-event-references` (Decision 9). It supersedes no decision.

## Context

The domain event ledger stores typed audit records. Nothing reads it. The activity feature adds the
first reader: a signed-in user reads their own events through `GET /api/me/activity`.

The ledger ADR leaves two contracts to that first reader:

- Decision 7: the ledger stores only policy-rendered principals. "A policy change can make
  historical identities incomparable; a future per-owner reader must resolve that policy contract
  before exposing rows."
- Decision 10: consumers "introduce read ports only for their production needs". A user-facing
  consumer requires a known current definition with `OwnerVisible()`, its own supported-event
  allow-list, and matching authenticated ownership.

The principal policy is one function in `internal/adapters/telemetry`. Today it returns the
principal unchanged, and no configuration key alters it. A row holds no mark of the policy that
rendered its principal. If a later policy pseudonymises principals, an old row and a new row for
the same person hold different values, and a value from one policy can equal a value of another
person under the other policy.

The end-user API has no paginated operation yet. Follow-up features add filters (#538) and a UI
(#527), so the paging contract must be fixed now (Constitution Principle X).

## Decision

1. **Ownership is exact equality with the rendered principal.** An occurrence belongs to the
   signed-in user when its stored `principal` equals the current policy's rendering of the
   authenticated `id.Principal`. The comparison is literal and case-sensitive. Nothing is trimmed,
   normalized, or matched as a pattern. A row without a principal has no owner. The `actor` column
   gives no ownership.

2. **The reader runs only under a policy that is declared owner-matchable.** A policy is
   owner-matchable when the same principal always renders to the same value and two different
   principals never render to the same value. The identity policy is declared owner-matchable. The
   declaration is a constant beside the policy in `internal/adapters/telemetry`, and a guard test
   fails when the policy changes while the declaration stays.

3. **A policy change makes activity unavailable.** A change of the principal policy sets the
   declaration to not owner-matchable in the same change. The reader then returns the unavailable
   result for every request. A later ADR must define how rows from before the change are matched,
   for example with a policy mark on each row or a cut-over time, before it declares the new policy
   owner-matchable. This ADR adds no column and no second stored identity.

4. **One narrow read port.** `ports.DomainEventOwnerReader.ListByPrincipal` returns one page of one
   owner's occurrences. The caller supplies the rendered principal, the eligible event identifiers,
   an exclusive position, and a limit. The port returns the ID, the event identifier, the event
   time, and the attribute document. It does not return `principal`, `actor`, `trace_id`, or
   `recorded_at`. Both storage adapters implement it. The PostgreSQL adapter uses the pool and the
   existing index `idx_domain_events_principal`. No migration is added.

5. **A separate consumer package decides disclosure.** `internal/domain/activity` owns the
   supported-event list and, for each event, the allowed attributes with their form checks. At
   construction it resolves each supported identifier against `domainevent.Definitions()` and keeps
   it only when the definition exists and is owner-visible. The storage query receives only these
   identifiers, so a row that is not eligible uses no page slot. The stored attribute document
   never leaves the package: a response holds only values that passed a form check.

6. **Keyset paging on `(occurred_at, id)`, newest first.** The order is `occurred_at DESC, id DESC`.
   A cursor is the position of the last entry of a page. The service reads one row more than the
   limit to decide whether a continuation exists.

7. **The cursor is a validated input, not trusted state.** A cursor encodes a version, the event
   time, and the ID of one position, in base64url. It is not signed and not encrypted. The broker
   re-applies ownership and eligibility on every request, so a forged cursor moves a reader only
   inside their own history. The broker rejects a value that does not parse strictly. JWE, the
   broker's mechanism for state that must be confidential or trusted, is not used: the cursor is
   neither, and a sealed cursor would stop working when the JWE key rotates between two pages.

8. **Pagination convention of the end-user API.** A paginated list takes `limit` and `cursor`
   query parameters and returns the entries under `data` with an optional `next_cursor`. The cursor
   is opaque to clients. `next_cursor` is present exactly when a further page exists. A limit out
   of range is rejected, not clamped. Later paginated operations of the end-user API use this
   convention.

9. **The operation rejects query parameters that it does not define.** A filter that a later
   version adds is then never silently dropped by a version that does not know it. This applies to
   `GET /api/me/activity`. Other operations keep their behavior.

10. **One flag controls the capability.** The reader serves activity only while
    `domain_events.enabled` is true. A disabled ledger records nothing and deletes nothing, so its
    rows can be older than the retention period. When the ledger is disabled or the policy is not
    owner-matchable, the operation returns `404` and no event data. The route is always registered
    behind the principal middleware, so a request without a user gets `401` first.

11. **Recorded names are returned unchanged.** The reader exposes `references` under Decision 9 of
    `20261202-115313-domain-event-references`: only supported types, only `type`, `id`, and
    `display_name`. It never looks up a name.

## Consequences

**Positive**

- The reader needs no schema change, no new index, and no new configuration key.
- A user can never receive a row whose stored principal differs from their rendered principal by
  one byte.
- Eligibility is decided before the query. Page size, order, and continuation are exact, and a
  hidden row leaves no trace in a response.
- A later event type needs one supported-event entry. Storage, ownership, and paging stay
  unchanged.
- The paging contract is fixed before filters and a UI depend on it.

**Negative**

- A change of the principal policy switches activity off for all users until a further decision
  exists. This is intended: an unavailable history is better than a wrong one.
- The owner-matchable declaration is a statement that a test can only spot-check. A policy that
  breaks the property for inputs outside the test table is not detected. A reviewer of a policy
  change must read Decision 3.
- Activity trusts the stability of the authenticated principal, as grants and sessions do. A
  deployment that gives one principal value to a second person exposes the first person's history
  to the second.
- The event filter is a residual filter on the principal index scan. A user with many rows that
  are not eligible costs a longer scan. Volumes are low today. Issue #540 measures high-volume
  events before it onboards them.
- An unsigned cursor lets a client construct a position that the broker did not issue. The client
  gains nothing by it.
- The strict query-parameter rule differs from the other end-user operations.

**Revisit when**

- The principal policy changes (Decision 3).
- A deployment needs activity while the ledger is disabled.
- A filter needs a cursor bound to its filter values (#538). The cursor version exists for this.
- A measured query needs an index other than `idx_domain_events_principal`.

## Alternatives Considered

- **Compare with the raw principal and ignore the policy.** Correct only by accident under the
  identity policy, and silently wrong after a policy change. Rejected.
- **Store a second, stable owner key in each row.** A raw identity side channel contradicts
  Decision 7 of the ledger ADR and needs a migration. Rejected for this feature.
- **Mark each row with the policy that rendered it.** A sound basis for matching across a policy
  change. It needs a migration and a change to the write path, with no benefit while one policy
  exists. Deferred to the ADR that changes the policy.
- **Filter eligibility after the query.** Hidden rows would use page slots, and a short page could
  reveal that hidden rows exist. Rejected.
- **Offset pagination.** A new event shifts every later page. Rejected.
- **A cursor sealed with JWE or signed with an HMAC.** No security gain, because the cursor carries
  no authority. It adds key handling and breaks paging on key rotation. Rejected.
- **An empty list when the ledger is disabled.** A client could not tell "not offered" from
  "nothing happened". Rejected in the feature's clarification of 2026-12-02.
- **Put the reader in `internal/domain/domainevent` or `internal/domain/consent`.** The definition
  package would learn about one consumer's projections, or every later event would depend on the
  consent package. Rejected.

## Compliance

- Principle I: the read path is deny by default. Ownership, policy, and eligibility must all pass.
  The unavailable result and the error results carry no event data.
- Principle II: this ADR fulfils contracts that two Accepted ADRs leave to the reader. It deviates
  from neither.
- Principle IV and X: `api/enduser/openapi.yaml` defines the operation before implementation, and
  the maintainer confirms it.
- Principle V: the implementing pull request adds **Activity Entry**, **Supported Activity
  Event**, and **Activity Cursor** to the `ARCHITECTURE.md` glossary.
- Principle VI: the HTTP handler calls the activity service. The service depends on
  `ports.DomainEventOwnerReader` and `ports.PrincipalPolicy`. `internal/domain/activity` is a
  consumer context of the ledger with its own rules for disclosure.
- Principle VII: no configuration parameter is added.
- Principle IX: the read port is in `internal/ports/storage.go`, with a PostgreSQL adapter that
  uses sqlx-compatible pooled queries and a memory adapter. No schema change.
- Principle XV: the storage method creates a `storage.*` span. The read writes no audit record,
  because it changes no state, and it never logs with a typed event definition.
