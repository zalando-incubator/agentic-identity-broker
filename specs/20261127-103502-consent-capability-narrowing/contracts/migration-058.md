# Contract: Migration `058_user_grant_intent`

**Files**: `migrations/058_user_grant_intent.{up,down}.sql` | **Spec**: DB-001, FR-004, FR-011 | **Research**: R1, R3, R4

Both directions run in one transaction (Principle IX). Neither carries `-- migrate:no-transaction`. Every query lists explicit columns.

## Up

1. **No data rewrite.** Existing `user_grants.granted_permission_sets` elements stay explicit. The new `intent` member (`full` or `read_only`) appears only when a user approves a set at Full or Read-only after the upgrade.
2. **Replace the view** `user_grant_included_services(grant_id, permission_set_id, service_id)` with one that resolves both forms:

```sql
-- Migration 058: resolve grant intents in user_grant_included_services.
-- A granted_permission_sets element with an "intent" lists no capability IDs. "full" means the
-- agent's Offered Capabilities of the set; "read_only" means those classified read-only. Both
-- resolve at read time (servicescope.ResolveGrant). No grant data is rewritten.
DROP VIEW user_grant_included_services;

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    SELECT DISTINCT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid
    WHERE entry ->> 'intent' IS NULL
  UNION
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
     AND (jsonb_typeof(declared.agent_entry -> 'capabilities') IS DISTINCT FROM 'array'
          OR EXISTS (SELECT 1
                     FROM jsonb_array_elements(declared.agent_entry -> 'capabilities') AS listed
                     WHERE (listed ->> 'capability_id')::uuid = psc.capability_id))
    JOIN capabilities c ON c.id = psc.capability_id
    JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
    WHERE (entry ->> 'intent' = 'full' OR (entry ->> 'intent' = 'read_only' AND c.read_only))
      AND NOT EXISTS (
          SELECT 1
          FROM capability_service_scopes outside
          WHERE outside.capability_id = psc.capability_id
            AND jsonb_typeof(a.service_requirements) = 'array'
            AND jsonb_array_length(a.service_requirements) > 0
            AND NOT EXISTS (SELECT 1
                            FROM jsonb_array_elements(a.service_requirements) AS requirement
                            WHERE (requirement ->> 'service_id')::uuid = outside.service_id));
```

The second branch is the SQL form of `servicescope.ResolveGrant` for intent entries (research R2, plan.md R1 and R3); `read_only` keeps only capabilities with `capabilities.read_only`. An intent entry whose set the agent no longer declares yields no rows, matching the Go form, which then fails closed as undeclared.

## Down

1. **Guard**: if any `user_grants.granted_permission_sets` element has an `intent`, `RAISE EXCEPTION 'migration 058 down refused: % grant entr(y/ies) hold an intent; revoke those grants or have users approve again before downgrading'` with the count only, never principals.
2. **Restore** the `057` view definition exactly.

## Integration tests (`tests/integration/migrations/grant_intent_migration_test.go`)

| Test | Steps and assertions |
|---|---|
| `TestMigration058KeepsExplicitGrants` | Up to `057`, seed the Workspace Assistant cast with explicit grants, up to `058`. Grants are byte-identical, and the view returns the same rows as before |
| `TestMigration058ViewResolvesIntents` | Seed Full intent entries for: an agent entry with a capability list, one without, an agent with service requirements that exclude one capability's service, and an undeclared set. Add a Read-only intent entry. Assert the view rows equal the included services of `servicescope.ResolveGrant` for each grant (Go/SQL parity) |
| `TestMigration058DownRefusesIntents` | With intent entries, down from `058` fails, the version stays `058`, and schema and data are unchanged |
| `TestMigration058DownUpRoundTrip` | Without intent entries, down to `057` then up to `058`. The view definition and the rows round-trip |

The PostgreSQL repository tests for `CountAgentsByPrincipalAndServiceID`, `ListByPrincipalAndServiceID` and the dependent-agents query in `thirdparty_provider.go` each gain an intent case.
