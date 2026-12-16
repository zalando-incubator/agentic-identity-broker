# Owner Matching and Pagination for the Activity Read

**Status**: Accepted
**Date**: 2026-12-16
**Feature**: `20261202-084134-activity-read-path` (issues #525 and #526)
**Extends**: `20261118-125900-domain-events-as-typed-log-records` Decision § 7, which requires a per-owner reader to resolve the principal-policy contract before it exposes rows. Every decision of that ADR stays in force.

## Context

The ledger stores only principals that the central principal policy rendered. A row holds no mark of the policy that rendered it. A policy change can therefore make a stored value equal to the value of another person. `20261118-125900-domain-events-as-typed-log-records` § 7 leaves this contract to the first per-owner reader.

`GET /api/me/activity` (End-User API 2.4.0) is that reader. It is also the first paginated operation of the End-User API. Later activity work adds filters (issue #538) and more events, and other end-user lists can grow large. Each of them needs the same paging form, or clients must learn one form per operation.

## Decision

1. **Owner matching.** A ledger row belongs to a user only when its stored principal is equal to the principal policy's rendering of the authenticated principal (`ports.PrincipalPolicy.Render`). The comparison is exact and bytewise. A row without a principal belongs to no user. The actor gives no ownership.
2. **Owner-matchable declaration.** The principal policy declares whether it is deterministic and one-to-one (`ports.PrincipalPolicy.OwnerMatchable`). The telemetry adapter holds the declaration in the constant `principalPolicyOwnerMatchable`, next to the policy. The activity read is available only while `domain_events.enabled` is true and the declaration is true. Otherwise every authenticated request gets `404`, before query validation.
3. **Policy change.** A change of the principal policy sets the declaration to `false` in the same change. Activity is then unavailable for every user. The change that sets the declaration to `true` again must first decide two things:
   - how rows that the earlier policy rendered are matched;
   - how an older build is kept from reading rows of the new policy after a rollback.

   The guard test `TestPrincipalPolicyGuardRejectsAPolicyThatIsNotTheIdentity` fails when the policy changes a principal while the declaration is `true`. It checks a table of principals only, so the reviewer of a policy change applies this rule.
4. **Pagination convention.** A paginated End-User API operation uses this form:
   - the query parameters `limit` and `cursor`;
   - the entries under `data`;
   - an optional `next_cursor`, present exactly when a further page exists.

   The cursor is opaque to clients. A `limit` out of range, an empty or repeated parameter, and a query parameter that the operation does not define are rejected with `400`, not clamped or ignored. The order is a keyset order with a unique last key, so an entry stored during paging does not shift later pages. A client discards a cursor when it changes a parameter other than `limit`. A later version of an operation can bind its cursor to filter values. The default and the maximum of `limit` are set per operation.

## Consequences

- A principal policy that pseudonymises or redacts makes activity unavailable until a decision under point 3 exists. Such a decision can add a policy mark to each row, which needs a migration.
- Issue #538 adds filters within the form of point 4. The rejection of undefined parameters keeps an older broker from answering a filtered request with unfiltered history.
- Existing end-user list operations without pages are unchanged. An operation that gains pages uses point 4. A different paging form needs a superseding ADR.
- `ARCHITECTURE.md` section 4.3 states these rules for readers of the design and refers to this ADR.

## Alternatives Considered

- **Keep both rules in `ARCHITECTURE.md` only.** Rejected. The owner-matchable rule binds every later change of the principal policy, a security control. Principle II protects such a rule only as an ADR.
- **Store a policy mark on each row.** Not chosen now. It needs a migration and a backfill decision, and the current policy is the identity. Point 3 leaves it open for the first policy change.
- **Derive the declaration from the policy at run time.** Not possible in general: Go cannot compare two functions, and a sample of principals cannot prove that a policy is one-to-one.
- **Offset pagination.** Rejected. A new entry shifts every later page, so a client repeats or skips entries, and the database scans all skipped rows.
- **Clamp an out-of-range `limit`.** Rejected. A clamped value hides a client error, and the response no longer matches the request.

## Compliance

- Principle I: the read fails closed. Without the declaration, every authenticated request gets `404` and no row.
- Principle II: this ADR records the contract that `20261118-125900-domain-events-as-typed-log-records` § 7 requires.
- Principles IV and X: End-User API 2.4.0 defines the operation in `api/enduser/openapi.yaml`, and the maintainer confirmed the contract before implementation.
- Principle VI: the domain service `internal/domain/activity` applies points 1, 2 and 4. The handler parses the request and maps the result.
