# Contract: Migration `059_agent_consent_granularity`

**Files**: `migrations/059_agent_consent_granularity.{up,down}.sql` | **Spec**: DB-002, FR-014 | **Research**: R16

Both directions run in one transaction (Principle IX). Neither carries `-- migrate:no-transaction`. Every query lists explicit columns.

## Up

```sql
ALTER TABLE agents ADD COLUMN consent_granularity TEXT;

UPDATE agents
SET consent_granularity = CASE
    WHEN EXISTS (SELECT 1
                 FROM jsonb_array_elements(COALESCE(permission_sets, '[]'::jsonb)) AS entry
                 WHERE jsonb_typeof(entry -> 'capabilities') = 'array'
                   AND jsonb_array_length(entry -> 'capabilities') > 0)
    THEN 'capabilities'
    ELSE 'services'
END;

ALTER TABLE agents
    ALTER COLUMN consent_granularity SET NOT NULL,
    ADD CONSTRAINT agents_consent_granularity_check
        CHECK (consent_granularity IN ('services', 'capabilities'));
```

The `CASE` is the SQL form of `agents.DeriveConsentGranularity`. The column has no database default, because every write from the broker supplies a value.

## Down

```sql
ALTER TABLE agents DROP COLUMN consent_granularity;
```

No guard is needed. The granularity changes no grant, so dropping it loses only the screen choice, and the capability-model screen of `057` is the per-service one.

## Integration tests (`tests/integration/migrations/agent_consent_granularity_migration_test.go`)

| Test | Steps and assertions |
|---|---|
| `TestMigration059DerivesExistingAgents` | Up to `058`, seed an agent without capability lists, one with a list in one entry, one with no permission sets, and one with an empty `capabilities` array written directly, then up to `059`. The values are `services`, `capabilities`, `services` and `services`, and they equal `agents.DeriveConsentGranularity` for each (Go/SQL parity) |
| `TestMigration059RejectsUnknownValues` | After up, an `UPDATE` to `'other'` or `NULL` fails |
| `TestMigration059DownUpRoundTrip` | Down to `058` drops the column with the rows intact. Up again derives the same values |

The PostgreSQL agent repository tests round-trip both values through `Create`, `Update` and every read path.
