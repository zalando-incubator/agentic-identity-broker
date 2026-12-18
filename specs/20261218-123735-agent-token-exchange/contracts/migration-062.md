# Contract: Migration 062

**Files**: `migrations/062_service_account_sessions.up.sql`, `migrations/062_service_account_sessions.down.sql`. It needs approval item D1 of [plan.md](../plan.md).

The pair is atomic: one transaction per direction, no `-- migrate:no-transaction` marker. Every query lists its columns. Tests are in `tests/integration/migrations/service_account_sessions_migration_test.go` on embedded PostgreSQL (`tests/postgrestest`).

## Up

```sql
SET LOCAL lock_timeout = '5s';

DELETE FROM user_sessions WHERE principal_kind = 'agent';

ALTER TABLE user_sessions
    ADD COLUMN service_account_id UUID,
    ADD COLUMN service_account_version BIGINT,
    ADD COLUMN requested_scopes TEXT[];

ALTER TABLE user_sessions
    ADD CONSTRAINT chk_user_sessions_service_account_source CHECK (
        (principal_kind = 'agent'
            AND service_account_id IS NOT NULL
            AND service_account_version IS NOT NULL AND service_account_version >= 1
            AND requested_scopes IS NOT NULL)
        OR
        (principal_kind = 'human'
            AND service_account_id IS NULL
            AND service_account_version IS NULL
            AND requested_scopes IS NULL)),
    ADD CONSTRAINT chk_user_sessions_service_account_no_refresh_token CHECK (
        principal_kind <> 'agent' OR encrypted_refresh_token IS NULL),
    ADD CONSTRAINT fk_user_sessions_service_account
        FOREIGN KEY (service_account_id, service_id)
        REFERENCES service_accounts (id, service_id)
        ON DELETE CASCADE;

CREATE INDEX idx_user_sessions_service_account ON user_sessions (service_account_id)
    WHERE service_account_id IS NOT NULL;

COMMENT ON COLUMN user_sessions.service_account_id IS 'Service-account sessions only: the service account the token came from.';
COMMENT ON COLUMN user_sessions.service_account_version IS 'Service-account sessions only: the version of that account when the token was obtained. A different current version means the session is not reused.';
COMMENT ON COLUMN user_sessions.requested_scopes IS 'Service-account sessions only: the effective scopes the token was obtained for. The scope column holds what the token carries.';
```

Rules:

- **Leading delete**: Before this feature no production code writes an agent-kind session (ADR `20261211-130600-agent-self-grants-and-service-account-links` decision 2: "test fixtures only"). A row that exists anyway has no source account and could never be reused, so it is removed instead of blocking the check constraint.
- **Composite foreign key**: uses `uq_service_accounts_id_service` from migration `061`, so a service-account session always names an account of its own service.
- **`ON DELETE CASCADE`**: a service-account session is a cache. An account can be deleted only when no agent links it; a leftover session must not block that deletion and must not survive it.
- **Human rows**: the three columns stay `NULL`. No human row is rewritten; adding nullable columns does not rewrite the table.
- **Empty refresh token**: the adapter writes `NULL`, never an empty byte string, for an agent row.

## Down

```sql
SET LOCAL lock_timeout = '5s';

DELETE FROM user_sessions WHERE principal_kind = 'agent';

DROP INDEX idx_user_sessions_service_account;
ALTER TABLE user_sessions
    DROP CONSTRAINT fk_user_sessions_service_account,
    DROP CONSTRAINT chk_user_sessions_service_account_no_refresh_token,
    DROP CONSTRAINT chk_user_sessions_service_account_source;
ALTER TABLE user_sessions
    DROP COLUMN requested_scopes,
    DROP COLUMN service_account_version,
    DROP COLUMN service_account_id;
```

The down direction removes service-account sessions (DB-002). It never changes a row's kind. After it, the guarded down of `059` finds no agent-kind session; agent grants still block `059` down as before. Removing service-account sessions removes no access: the next exchange after a re-upgrade obtains the token again.

## Upgrade and rollback

- The new columns are nullable and the constraints hold for every human row, so a kind-aware broker of the previous release keeps working on schema `062`. A rolling upgrade is supported.
- A previous-release broker never reads an agent-kind session and rejects agent subjects, so service-account sessions written by new brokers are inert for it.
- Binary rollback at schema `062` needs no schema change. Schema rollback applies `062` down first.

## Tests

| Test | Asserts |
|---|---|
| up on a database at `061` with human sessions | Human rows unchanged, columns `NULL`, constraints present |
| up with a seeded agent-kind session at `061` | The row is removed; the migration succeeds |
| insert matrix | Agent row without account, version or requested scopes fails; agent row with a refresh token fails; human row with any of the three columns fails; account of another service fails |
| account deletion | Deleting an unlinked account removes its service-account sessions and no human session |
| agent deletion | Removes the agent's service-account sessions and no same-text human session |
| down | Service-account sessions removed, human sessions unchanged, columns and constraints gone |
| up, down, up | Repeatable without error |

## Queries added by the adapter

Listed for the explicit-column rule; the final SQL is written with the repository tests.

| Method | Statement shape |
|---|---|
| `FindByAgentAndService` | `SELECT <session columns incl. the three new> FROM user_sessions WHERE principal_kind = 'agent' AND principal = $1 AND service_id = $2` |
| `WithLockedServiceAccountSession` | `SELECT pg_advisory_xact_lock($1)`; the select above; `INSERT … ON CONFLICT (principal_kind, principal, service_id) DO UPDATE SET …` with `principal_kind = 'agent'` |
| `ListServiceAccountSessions` | `SELECT id, principal, service_id, service_account_id, service_account_version, access_token_expires_at, updated_at FROM user_sessions WHERE principal_kind = 'agent' AND id > $1 ORDER BY id LIMIT $2` |
| `DeleteUnchanged` | `DELETE FROM user_sessions WHERE principal_kind = 'agent' AND id = $1 AND updated_at = $2` |

The existing human statements and `userSessionColumns` are extended by the three columns only where a shared row scanner needs them; their `principal_kind = 'human'` predicates do not change.
