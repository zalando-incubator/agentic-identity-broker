# Domain Event References with Display-Name Snapshots

**Status**: Accepted
**Date**: 2026-12-02
**Issue**: [#612](https://github.com/zalando-incubator/agentic-identity-broker/issues/612)
**Extends**: `20261118-125900-domain-events-as-typed-log-records` (Decision 4). It supersedes no decision.

## Context

The domain event ledger (`20261118-125900-domain-events-as-typed-log-records`) stores each typed
audit record as one row. The row has an `attributes` JSONB document. The first ledger event,
`consent.grant.revoked`, identifies its related objects by ID only: `agent_id`, `grant_id`, and
`granted_permission_sets` with `permission_set_id` and `included_service_ids`.

The activity API (#526) serves these rows to the resource owner. The activity page (#528) must
stay understandable after an operator renames or deletes a related object. The consent API cannot
resolve a deleted object, and a name that is resolved at read time shows the current name, not the
name at the time of the event. Issue #612 asks the ledger to record the operator-defined display
names of related objects when the event occurs. It also asks for canonical keys and size limits that
every later event type uses in the same way.

`coding-standards/LOGGING.md` section 6.3 permits operator-defined labels, for example a service
`display_name` and permission set names. Section 5.1 rule 9 and section 6.1 forbid end-user profile
data. The CIMD `client_name` and DCR client metadata come from documents that the broker does not
control. They are not operator-defined labels.

The ledger table needs no new column for names. Decision 4 of the ledger ADR keeps all attributes
that are not filtered or sorted on in the `attributes` document. The open question is the shape of
the names inside that document.

### Prior art: Okta System Log

The Okta System Log `LogEvent` ([System Log API](https://developer.okta.com/docs/api/openapi/okta-management/management/tags/systemlog/other/listlogevents),
[event hook payload](https://developer.okta.com/docs/concepts/event-hooks/)) records related
objects as entries of one generic shape:

- `actor` is one object, and `target` is an array of objects. Each object has `id`, `type`,
  `alternateId`, `displayName`, and `detailEntry`. A target can also have `changeDetails`.
- Okta tells consumers to select a target by `type`, not by position: "Target types … are not
  always in the same array location."
- `debugContext.debugData` is a free-form map. Okta states that "both key names and values may
  change from release to release" and that it is not a data contract.
- `eventType` and `version` identify the event contract.

The Okta documentation that was read does not state that `displayName` is a snapshot at event time.
This ADR does not rely on Okta for that property. The ledger's immutability (Decision 9 of the
ledger ADR) provides it.

What transfers from Okta:

- One reference shape for all event types, instead of one flat key for each entity type and role.
- References as a list, so that an event with many related objects of one type needs no new keys.
- Selection by `type` and `id`. The order of the list has no meaning.

What does not transfer:

- `actor`. Okta records the user's login (`alternateId`, often an email) and full name
  (`displayName`). LOGGING.md section 5.1 rule 9 forbids both. The ledger already stores
  `principal` and `actor` as policy-rendered principals.
- `detailEntry` and `debugData`. A free-form map conflicts with LOGGING.md section 6 and with the
  attribute allow-list of the activity API.
- Okta's targets replace IDs. Here, the `<entity>_id` keys of LOGGING.md section 2.3 are a contract
  for dashboards. The ledger also indexes `attributes->>'agent_id'`. The IDs stay where they are.
- Flat targets lose relationships, for example which services a permission set includes. Here,
  event-specific attributes such as `granted_permission_sets` keep the structure. References only
  map an ID to a name.
- The term "target". In `consent.grant.revoked` the grant is the target. The agent, permission sets,
  and services are related objects.

## Decision

1. **An Event Reference names one related object.** It has exactly these members:

   | Member | Value |
   |---|---|
   | `type` | Closed enumeration: `agent`, `service`, `permission_set` |
   | `id` | The object's typed entity ID as a string |
   | `display_name` | The operator-defined name of the object when the emitting service reads it (Decision 6) |

   The `display_name` member has the same key for every type, although the permission set field is
   `Name`. A new type is added to the enumeration in `internal/domain/domainevent` before an event
   uses it.

2. **References go under the canonical key `references`.** An event that records the names of
   related objects adds `references` with a list of Event References. Existing `<entity>_id` keys
   and event-specific attributes stay unchanged. The list names objects. It is not a relationship
   model: a relationship between objects, such as the services that a permission set includes,
   stays in an event-specific attribute.

3. **A reference can be the only place that identifies an object.** A record keeps its own
   `<entity>_id` key only for an affected resource (LOGGING.md section 8) and for an ID that readers
   group or filter by. Other related objects, for example a service account that an event involves,
   need no `<entity>_id` key, no event-specific attribute, and no ledger column. The reference
   carries their ID. A reader that filters on a reference uses JSONB containment, for example
   `attributes @> '{"references":[{"type":"service","id":"…"}]}'`, and adds a GIN index in its own
   migration when it needs one. The tests of each event assert the exact set of references, so that
   a record names only objects that the event concerns.

4. **Names come only from operator-defined fields.**

   | Type | Source |
   |---|---|
   | `agent` | `storage.Agent.DisplayName` |
   | `service` | `model.ThirdpartyOAuth2ProviderEntity.DisplayName` |
   | `permission_set` | `storage.PermissionSet.Name` |

   A CIMD `client_name`, DCR client metadata, profile data, and other user- or client-supplied text
   are never a source.

5. **Size limits are fixed.**

   - A `display_name` holds at most 255 bytes, the limit of the source validators. A longer stored
     value is truncated at a UTF-8 character boundary.
   - A record holds at most 64 references. Duplicate `type` and `id` pairs are removed.
   - The list is sorted by `type`, then `id`, so the output is deterministic. Consumers must not
     depend on the position.
   - If more than 64 references remain, the record keeps the first 64 and adds
     `references_truncated` with the value `true`.

6. **The emitting domain service resolves the names in one read.** It reads current operator-defined
   names through the `ports.DomainEventReferenceReader` port during the operation, at the latest
   before it writes the audit record. The PostgreSQL adapter reads only IDs and operator-defined
   display names in one query across all requested entity types, bypassing domain caches and without
   decrypting credentials or loading child tables. The in-memory adapter, for development and tests,
   reads the entities through its existing repositories. The ledger handler does not resolve names, so that stdout,
   OpenTelemetry, and the ledger row carry the same fact (Decision 1 of the ledger ADR). A related
   object that is already deleted gives no entry for that object. A read that fails omits all
   references for that record. For grant revocation, the read runs after commit under a 250 ms
   deadline detached from caller cancellation. The response waits for the read, but read failure
   does not change the result and the service does not retry it. A failed read produces one `Warn`
   diagnostic record with an `error_kind`. If no sink accepts the audit level, the service skips
   the read.

7. **One type renders all sinks.** `internal/domain/domainevent` provides the reference value and
   a collection that applies Decisions 1 and 5. The collection implements `slog.LogValuer` and
   resolves to a list of string maps, not structs. The OpenTelemetry slog bridge renders a struct
   in a slice as a formatted string. A map renders as a structured log attribute. JSON stdout
   (`log.format=json`) and the ledger encode the same list as JSON. Text stdout formats the list as text.
   This decision covers `references` only. The bridge also renders other attributes of the same
   record without structure, for example typed IDs as byte lists and `granted_permission_sets`
   entries as Go syntax. This ADR does not change that. Issue
   [#643](https://github.com/zalando-incubator/agentic-identity-broker/issues/643) tracks it.

8. **A recorded name never changes.** The ledger row is immutable (Decision 9 of the ledger ADR). A
   later rename or deletion of the object does not change the entry. Rows stored before this
   decision have no references. They are not backfilled, because a backfill would record a current
   name as a historical name. Consumers keep their ID-only fallback for these rows.

9. **Consumers allow-list references by type.** A user-facing consumer such as the activity API
   exposes `references` only as an explicitly allowed attribute. It returns only entries of the
   types it supports and only the three members of Decision 1. It renders `display_name` as plain
   text. A reference grants no visibility. Decision 10 of the ledger ADR still decides which rows
   a user can read.

10. **`consent.grant.revoked` is the first event.** Its record references the agent, each granted
    permission set, and each service in `included_service_ids`.

The ledger table, its indexes, and the `DomainEventAppender` port do not change.
`DomainEventReferenceReader` is a narrow read-only port in `internal/ports/storage.go`, implemented
by both PostgreSQL and in-memory adapters. A reader that filters on references later adds its own
index in its own migration (Decision 4 of the ledger ADR).

### Example

A `consent.grant.revoked` ledger row `attributes` document after this decision:

```json
{
  "agent_id": "0193a4c2-7d51-7c3e-9b2a-5f0e1d2c3b4a",
  "grant_id": "0193a4c2-8e62-7d4f-8c3b-6a1f2e3d4c5b",
  "granted_permission_sets": [
    {
      "permission_set_id": "0193a4c2-9f73-7e50-9d4c-7b2a3f4e5d6c",
      "included_service_ids": ["0193a4c2-a084-7f61-8e5d-8c3b4a5f6e7d"]
    }
  ],
  "references": [
    {"type": "agent", "id": "0193a4c2-7d51-7c3e-9b2a-5f0e1d2c3b4a", "display_name": "Travel Assistant"},
    {"type": "permission_set", "id": "0193a4c2-9f73-7e50-9d4c-7b2a3f4e5d6c", "display_name": "Calendar read"},
    {"type": "service", "id": "0193a4c2-a084-7f61-8e5d-8c3b4a5f6e7d", "display_name": "Google Calendar"}
  ],
  "revoked_at": "2026-12-02T11:53:13.123456789Z",
  "updated_at": "2026-11-30T08:12:44.987654321Z",
  "valid_until": null
}
```

## Consequences

**Positive**

- Every event that records names uses the same shape. A consumer renders related objects with one
  code path and selects them by `type`.
- A new related entity type, for example a service account, needs a new `type` value only. It
  needs no new attribute key and no ledger column.
- The activity page stays understandable after a rename or deletion, and it shows the name that
  the emitting service read when it wrote the record.
- No migration and no change to the ledger handler. One narrow read-only port
  (`DomainEventReferenceReader`) resolves all referenced entity types. Its PostgreSQL adapter uses a
  single query without loading child tables or encrypted credentials.
- The existing `<entity>_id` contract, the agent index, and current dashboards stay valid.
- A consumer allow-lists one attribute with a closed `type` set, not one key for each entity type
  and role.

**Negative**

- Each onboarded event costs one extra read on the request path. `consent.grant.revoked` reads
  agent, permission-set, and service names in one query after the deletion commits, because the
  deletion returns the grant.
- The ID of an object that also has its own key or event attribute appears twice in a record.
- An object that only a reference identifies is not covered by the expression indexes on
  `<entity>_id` keys. A reader that filters on it needs a GIN index (Decision 3).
- A rename between the commit and the name read records the new name. The window is one request.
- A failed name read leaves references out of the record. The consumer cannot tell a deleted object
  from a failed read and shows its fallback for both.
- Operator-defined names enter the ledger and stay until retention deletes the row. If an operator
  puts personal data into a name, the ledger keeps it for the retention period. LOGGING.md section
  6.3 already permits these labels in every sink.
- References carry no role. If an event later relates two objects of the same type in different
  roles, for example a source and a destination service, the roles stay in the event-specific
  attributes, and the reference only names them.

**Revisit when**

- An event needs a reference type whose name is not an operator-defined label.
- An event needs more than 64 references in normal use.
- A consumer needs a member other than `type`, `id`, and `display_name`, for example a
  `canonical_id`. Add it to Decision 1 in a new ADR. Do not add a free-form detail map.

## Alternatives Considered

- **Flat keys for each entity type**, for example `agent_display_name` and
  `permission_set_display_names`. Rejected. Each new entity type and each new role needs new keys
  and new allow-list entries. A list of names must be matched to a list of IDs by position.
- **A map from ID to name**, for example `{"display_names": {"<uuid>": "Travel Assistant"}}`.
  Rejected. It loses the type. Data in JSON keys is harder to validate and to allow-list, and every
  ID becomes an OpenTelemetry attribute key.
- **Full Okta `LogEvent` shape** with `actor`, `target`, `alternateId`, `detailEntry`, and
  `debugData`. Rejected for the reasons in Context. Only the reference shape transfers.
- **Enrichment in the ledger handler.** The handler resolves names from IDs before the insert.
  Rejected. The ledger row would differ from the stdout and OpenTelemetry record, which contradicts
  Decision 1 of the ledger ADR. The telemetry adapter would also need storage ports of other bounded
  contexts.
- **A name history table read at query time.** Each rename appends a row, and the activity API
  joins the name valid at `occurred_at`. Rejected. It adds storage, ports, and migrations for every
  named entity. It must keep the names of deleted objects, which needs its own retention. The ledger
  row would no longer be self-contained.
- **Resolution at read time only.** Rejected. It cannot name a deleted object and shows the current
  name, which #612 rules out.

## Compliance

- Principle I: References add no new data class. Their members are LOGGING.md section 6.3 data.
  They do not include profile data or client-supplied text (Decision 4).
- Principle II: This ADR extends `20261118-125900-domain-events-as-typed-log-records` without
  deviating from it. It does not supersede a decision.
- Principle V: The implementing pull request adds **Event Reference** to the `ARCHITECTURE.md`
  glossary.
- Principle VI: Domain services resolve names through `ports.DomainEventReferenceReader`. The
  telemetry adapter gets no new dependency.
- Principle IX: No schema change. `DomainEventReferenceReader` is defined in
  `internal/ports/storage.go` and implemented by both PostgreSQL and in-memory adapters.
- Principle XV: The implementing pull request amends `coding-standards/LOGGING.md` section 2.3 with
  the `references` key and the Event Reference shape.
