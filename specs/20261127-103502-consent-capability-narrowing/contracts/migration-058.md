# Contract: Migration `058_user_grant_full_intent`

**Files**: `migrations/058_user_grant_full_intent.{up,down}.sql` | **Spec**: DB-001, FR-004, FR-011 | **Research**: R1, R3, R4

Both directions run in one transaction (Principle IX). Neither carries `-- migrate:no-transaction`. Every query lists explicit columns.

## Up

1. **No data rewrite.** Existing `user_grants.granted_permission_sets` elements stay explicit. The new `full` member appears only when a user approves a set at Full after the upgrade.
2. **Replace the view** `user_grant_included_services(grant_id, permission_set_id, service_id)` with one that resolves both forms:

```sql
DROP VIEW user_grant_included_services;

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    -- explicit entries: unchanged from 057
    SELECT DISTINCT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid
    WHERE COALESCE((entry ->> 'full')::boolean, FALSE) = FALSE
  UNION
    -- Full intent entries: the agent's effective capabilities within its service requirements
    SELECT ug.id, psc.permission_set_id, css.service_id
    FROM user_grants ug
    JOIN agents a ON a.id = ug.agent_id
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL (
        SELECT agent_entry
        FROM jsonb_array_elements(COALESCE(a.permission_sets, '[]'::jsonb)) AS agent_entry
        WHERE agent_entry ->> 'permission_set_id' = entry ->> 'permission_set_id'
        LIMIT 1
    ) AS declared
    JOIN permission_set_capabilities psc
      ON psc.permission_set_id = (entry ->> 'permission_set_id')::uuid
     AND (NOT (declared.agent_entry ? 'capabilities')
          OR EXISTS (SELECT 1
                     FROM jsonb_array_elements(declared.agent_entry -> 'capabilities') AS listed
                     WHERE (listed ->> 'capability_id')::uuid = psc.capability_id))
    JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
    WHERE (entry ->> 'full')::boolean IS TRUE
      AND NOT EXISTS (
          SELECT 1
          FROM capability_service_scopes outside
          WHERE outside.capability_id = psc.capability_id
            AND jsonb_array_length(COALESCE(a.service_requirements, '[]'::jsonb)) > 0
            AND NOT EXISTS (SELECT 1
                            FROM jsonb_array_elements(a.service_requirements) AS requirement
                            WHERE (requirement ->> 'service_id')::uuid = outside.service_id));
```

The second branch is the SQL form of `capability.ResolveGrantEntries` for Full entries (research R2). A Full entry whose set the agent no longer declares yields no rows, matching the Go form, which then fails closed as undeclared.

## Down

1. **Guard**: if any `user_grants.granted_permission_sets` element has `"full": true`, `RAISE EXCEPTION 'migration 058 down refused: % grant entr(y/ies) hold Full intent; revoke those grants or have users approve again before downgrading'` with the count only, never principals.
2. **Restore** the `057` view definition exactly.

## Integration tests (`tests/integration/migrations/full_intent_migration_test.go`)

| Test | Steps and assertions |
|---|---|
| `TestMigration058KeepsExplicitGrants` | Up to `057`, seed the Workspace Assistant cast with explicit grants, up to `058`. Grants are byte-identical, and the view returns the same rows as before |
| `TestMigration058ViewResolvesFullIntent` | Seed Full entries for: an agent entry with a capability list, one without, an agent with service requirements that exclude one capability's service, and an undeclared set. Assert the view rows equal `capability.IncludedServices(capability.ResolveGrantEntries(…))` for each grant (Go/SQL parity) |
| `TestMigration058DownRefusesFullIntent` | With one Full entry, down from `058` fails, the version stays `058`, and schema and data are unchanged |
| `TestMigration058DownUpRoundTrip` | Without Full entries, down to `057` then up to `058`. The view definition and the rows round-trip |

The PostgreSQL repository tests for `CountAgentsByPrincipalAndServiceID`, `ListByPrincipalAndServiceID` and the dependent-agents query in `thirdparty_provider.go` each gain a Full-intent case.
