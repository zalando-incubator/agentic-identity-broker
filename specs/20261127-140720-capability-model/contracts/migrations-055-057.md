# Contract: Migrations `055`–`057` (capability model)

**Files**: `migrations/055_capability_catalogue.{up,down}.sql`, `migrations/056_permission_set_capabilities.{up,down}.sql`, `migrations/057_user_grant_capabilities.{up,down}.sql` | **Spec**: US2.1, US2.2, DB-005, FR-018–FR-020, DB-001–DB-004 | **Research**: R9, R10

Each migration runs both directions in one transaction (Principle IX). None carries `-- migrate:no-transaction`. Every query lists explicit columns. The target schema is in [data-model.md](../data-model.md).

The upgrade is split into three migrations so that it lands with the stacked pull requests that use it: `055` with the capability catalogue, `056` with capability-based permission sets, `057` with capability-based grants. Version `054` is unused: Feature 055 withdrew its migration `054` before merge, and some development databases may have applied it.

| Migration | Up | Down |
|---|---|---|
| `055_capability_catalogue` | Up step 1 for `capability_groups`, `capabilities` and `capability_service_scopes` | Drops those tables |
| `056_permission_set_capabilities` | The grant guard of up step 5, evaluated against `permission_set_service_scopes` before any change, then up steps 1 (`permission_set_capabilities`) to 4, and the drop of `permission_set_service_scopes` | Down guards 1–5, down step 2, then drops `permission_set_capabilities` and deletes every capability group |
| `057_user_grant_capabilities` | Up step 5 with its `057` guard, then the view of up step 6 | Down guards 6 and 7, down step 3, then drops the view |

Because `056` checks the grant guard first, an upgrade that would abort stops at `055` with no permission set converted.

`056` and `057` set `lock_timeout` to five seconds in both directions. A pod of the previous version that still reads `permission_set_service_scopes` or holds a grant row then makes the migration give up instead of queueing every later reader of those tables behind it. The migration changes nothing, and a retry after the pod's transaction ends succeeds.

## Up

1. **Create tables**: Create the four tables and indexes from data-model.md. `permission_set_service_scopes` stays in place until step 6.
2. **Groups**: Insert one `capability_groups` row per `permission_sets` row:
   - `id`: `gen_random_uuid()`;
   - `canonical_id`: the set's `canonical_id`, or none when a group created through the Admin API already uses it (set canonical IDs are unique, so migrated group canonical IDs are too);
   - `name`, `description`: the set's;
   - `created_at`, `updated_at`: the migration time.
3. **Capabilities**: Insert one `capabilities` row per `permission_set_service_scopes` row `(ps, svc)`, joined to its group:
   - `position`: `row_number()` over `(PARTITION BY ps ORDER BY svc)`, starting at 0;
   - `name`: `thirdparty_oauth2_services.display_name`;
   - `description`: `'Migrated from permission set ' || permission_sets.name`;
   - `read_only`: `FALSE`;
   - `canonical_id`: as specified below.

   A temporary mapping table `capability_migration_map(permission_set_id, service_id, capability_id)` records the pairs and is dropped at the end of migration `056`.
4. **Scopes and set entries**: `capability_service_scopes` gets `(capability_id, svc, scopes)`, copied from the row. `permission_set_capabilities` gets `(ps, capability_id, position, requirement_type)`, also copied from the row.
5. **Grants**: Rewrite `user_grants.granted_permission_sets`. Every element `{permission_set_id, included_service_ids}` becomes `{permission_set_id, granted_capability_ids}`: the capabilities of the entry's set whose services are all included, ordered by their first included service and then by position. For migrated data this maps each included service to its one capability, in `included_service_ids` order. `updated_at` stays unchanged, because the grant's meaning is the same and `GrantDetails.updated_at` feeds `ExchangeResultBinding`.
   - **Guard**: If any included service has no mapping row (a stored grant referencing a service its set no longer defines), the migration raises an exception and aborts. Silently dropping the reference would narrow, and silently keeping it would be impossible. The exception message names the count only, never principals. FR-018 requires this abort, and the upgrade guide gives the detection query and the remediation: revoke the affected grants before upgrading.
   - **Guard in `057`**: Migration `057` applies the same refusal when an included service has no capability of the set whose services are all included. Between `056` and `057`, an operator can give a set a capability that also needs a service the grant leaves out. Converting such a grant would silently drop its access to the included service, and choosing that broader capability would add access. Migrated data never meets this condition.
6. **View and drop**: Create the `user_grant_included_services` view from data-model.md, then drop `permission_set_service_scopes`.
7. **Agents**: Leave `agents.permission_sets` unchanged (FR-007).

### Generated capability canonical IDs (FR-019)

Every migrated capability has one candidate:

```text
candidate = coalesce(ps.canonical_id, ps.id::text) || '-' || coalesce(svc.canonical_id, svc.id::text)
```

- **Fallback rule**: A capability uses `'cap-' || md5(ps.id::text || ':' || svc.id::text)` instead when its candidate meets any of these conditions:
  - is longer than 128 characters;
  - fails `candidate COLLATE "C" ~ '^[A-Za-z0-9._-]{1,128}$'`;
  - matches the UUID pattern of migration 040;
  - occurs more than once among all candidates;
  - is already the canonical ID of a capability created through the Admin API.
- **Uniqueness**: The fallback is 36 characters, not UUID-shaped, and unique per `(ps, svc)`.
- **Taken fallback**: If an existing capability already uses the fallback, or any candidate equals it, the capability uses `'cap-' || replace(capability_uuid::text, '-', '')` instead. The capability UUID is generated during the migration, so no existing value can predict it.
- **Constraint**: The `uq_capabilities_canonical_id` constraint guarantees uniqueness. If it were ever violated, migration `056` would roll back.

Journey 2 example: the set `ops-tools` and the services `github-production` and `slack` produce `ops-tools-github-production` and `ops-tools-slack`.

## Down

1. **Guards**: Each guard below raises `RAISE EXCEPTION` if the data cannot return to its pre-upgrade shape without changing what a grant allows. The exception aborts the transaction before any change:
   - a capability has more or fewer than one `capability_service_scopes` row;
   - a capability is included by a number of permission sets other than one;
   - a permission set includes two capabilities for the same service;
   - an `agents.permission_sets` element has a `capabilities` member;
   - a permission set has no capability entries;
   - a grant entry references a capability ID that does not exist or is not included by that entry's set;
   - a grant entry lacks a capability of its set whose services the entry's capabilities all cover, unless the agent's entry for that set lists capabilities and omits it. After step 3 the entry would include those services, and the pre-`057` model would grant that capability too.

   The messages name counts and the condition, never principals or scopes.
2. **Recreate the service-scope table**: Recreate `permission_set_service_scopes` with its migration-020 shape, including the `requirement_type` default. Fill it from `permission_set_capabilities` joined to `capability_service_scopes`, with `(set, service, scopes, requirement_type)`.
3. **Grants**: Rewrite each grant element to `{permission_set_id, included_service_ids}`, where each capability ID maps to its single service in the stored order. `updated_at` stays unchanged.
4. **Drop**: Drop the `user_grant_included_services` view, then `permission_set_capabilities`, `capability_service_scopes`, `capabilities` and `capability_groups`.

### What the down migration loses

Capability names, descriptions, `read_only` flags, generated canonical IDs and groups are lost. None of these affects a grant's effective scopes. Re-running `up` regenerates the same canonical IDs from the same data, but with new UUIDs.

## Integration tests (`tests/integration/migrations/capability_model_migration_test.go`)

These tests follow the pattern of `TestMigration040CredentialSourceLegacyBackfillAndCompatibleReapply`.

| Test | Steps and assertions |
|---|---|
| `TestCapabilityMigrationsConvertsSetsAndGrantsWithoutBroadening` (US2.1, US2.2, SC-001) | Up to `053`, seed Journey 2 (set with mandatory GitHub and optional Slack, one grant with GitHub only, one with both) plus a set without a canonical ID, then up to `057`. Assert one group per set, one capability per former scope row with that row's scopes and requirement type, `read_only = false`, the generated canonical IDs, the grant entries' capability IDs, unchanged `updated_at`, and unchanged `servicescope.Cover` results for every included service (FR-020, research R18) |
| `TestCapabilityMigrationsGeneratedCanonicalIDsAreValidAndUnique` (FR-019) | Seed a long canonical ID, a collision pair (`a-b` + `c` and `a` + `b-c`) and services without canonical IDs. Assert the fallback form and that every value passes `storage.ValidateCanonicalID` |
| `TestCapabilityMigrationsAbortsOnGrantServiceWithoutDefinition` | Seed a grant that includes a service the set lacks. Assert that `up` fails in `056`, the version is `055` and not dirty after `Force`, no set is converted, and the grants are unchanged |
| `TestCapabilityMigrationsAbortsOnPartlyCoveredGrantService` | Up to `056`, then make the GitHub capability also need Slack. Assert that `up` fails in `057` without naming a principal and leaves the grants unchanged |
| `TestCapabilityMigrationsDownAllowsCapabilitiesTheAgentEntryExcludes` | Up to `057`, add a second GitHub capability that the agent entry's capability list omits. Assert that `057` down succeeds |
| `TestCapabilityMigration056GivesUpOnOldPodLock` | Up to `055`, hold a read of `permission_set_service_scopes` in another transaction, then run `up` to `056`. Assert a lock-timeout error instead of a wait, no `permission_set_capabilities` table, and a successful retry after `Force` to `055` |
| `TestCapabilityMigration057GivesUpOnOldPodLock` | Up to `056`, hold a grant row `FOR UPDATE` in another transaction, then run `up` to `057`. Assert a lock-timeout error instead of a wait, unchanged grants, and a successful retry after `Force` to `056` |
| `TestCapabilityMigration057ViewLetsPrincipalFilterPushDown` | Up to `057`. Assert that the plan of a principal-filtered join with `user_grant_included_services` has no `Subquery Scan`, `Unique` or `Aggregate` node, and that the join returns the principal's services |
| `TestCapabilityMigrationsDownRestoresPreUpgradeShape` (DB-005) | Run up to `057`, then down to `053`, then compare `permission_set_service_scopes` and the grant JSON to the pre-upgrade snapshot. Then run up again and compare to the first up (same canonical IDs) |
| `TestCapabilityMigrationsDownRefusesUnrepresentableData` (DB-005) | One sub-test per down guard. The grant guards refuse `057` down; each set guard refuses `056` down after `057` down. A second capability for a service that a grant holds only one of is refused by `057` down, because rolling back would grant it. Assert that the refused migration leaves schema and data unchanged |

