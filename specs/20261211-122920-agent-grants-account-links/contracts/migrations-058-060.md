# Contract: Migrations 058–060

**Status**: Proposed. It needs maintainer approval (plan.md, approval item D1) before implementation.

Each pair is atomic: it runs in one transaction and has no `-- migrate:no-transaction` marker. Every query lists its columns. `SET LOCAL lock_timeout = '5s'` opens each file, as migration `057` does. Tests live in `tests/integration/migrations/agent_grants_migration_test.go` and run on embedded PostgreSQL through `tests/postgrestest`.

## 058_principal_kind

### Up

```sql
SET LOCAL lock_timeout = '5s';

ALTER TABLE user_grants ADD COLUMN principal_kind VARCHAR(16) NOT NULL DEFAULT 'human';
ALTER TABLE user_grants ALTER COLUMN principal_kind DROP DEFAULT;
ALTER TABLE user_grants
    ADD CONSTRAINT chk_user_grants_principal_kind CHECK (principal_kind IN ('human', 'agent')),
    ADD CONSTRAINT chk_user_grants_agent_self_grant CHECK (principal_kind <> 'agent' OR principal = agent_id::text);
ALTER TABLE user_grants DROP CONSTRAINT uq_principal_agent;
ALTER TABLE user_grants ADD CONSTRAINT uq_user_grants_kind_principal_agent UNIQUE (principal_kind, principal, agent_id);
DROP INDEX IF EXISTS idx_grants_principal;
DROP INDEX IF EXISTS idx_grants_active;
CREATE INDEX idx_grants_kind_principal ON user_grants (principal_kind, principal);
CREATE INDEX idx_grants_active ON user_grants (principal_kind, principal, agent_id) WHERE valid_until IS NULL;

ALTER TABLE user_sessions ADD COLUMN principal_kind VARCHAR(16) NOT NULL DEFAULT 'human';
ALTER TABLE user_sessions ALTER COLUMN principal_kind DROP DEFAULT;
ALTER TABLE user_sessions
    ADD CONSTRAINT chk_user_sessions_principal_kind CHECK (principal_kind IN ('human', 'agent'));
ALTER TABLE user_sessions DROP CONSTRAINT user_sessions_principal_service_unique;
ALTER TABLE user_sessions ADD CONSTRAINT user_sessions_kind_principal_service_unique UNIQUE (principal_kind, principal, service_id);
DROP INDEX IF EXISTS idx_user_sessions_principal;
DROP INDEX IF EXISTS idx_user_sessions_principal_service;
CREATE INDEX idx_user_sessions_kind_principal ON user_sessions (principal_kind, principal);

COMMENT ON COLUMN user_grants.principal_kind IS 'Owner kind: human (pre-authenticated user) or agent (an agent acting as itself; principal is its UUID). Never inferred from the principal text.';
COMMENT ON COLUMN user_sessions.principal_kind IS 'Owner kind: human or agent. Part of the session identity; never inferred from the principal text.';
COMMENT ON CONSTRAINT uq_user_grants_kind_principal_agent ON user_grants IS 'One grant per owner kind, principal and agent.';
COMMENT ON CONSTRAINT user_sessions_kind_principal_service_unique ON user_sessions IS 'One session per owner kind, principal and service.';
```

Existing rows get `human` from the transient default. No row is inspected or reclassified (FR-016, Scenario 4.3).

### Down (guarded)

```sql
SET LOCAL lock_timeout = '5s';

DO $$
DECLARE
    agent_grants INTEGER;
    agent_sessions INTEGER;
BEGIN
    SELECT COUNT(*) INTO agent_grants FROM user_grants WHERE principal_kind = 'agent';
    SELECT COUNT(*) INTO agent_sessions FROM user_sessions WHERE principal_kind = 'agent';
    IF agent_grants > 0 OR agent_sessions > 0 THEN
        RAISE EXCEPTION 'migration 058 down aborted: % agent grant(s) and % agent session(s) exist; delete agent self-grants and agent sessions before rolling back, because dropping the owner kind would turn them into human state', agent_grants, agent_sessions;
    END IF;
END
$$;
```

It then restores the previous constraints and indexes (`uq_principal_agent`, `idx_grants_principal`, `idx_grants_active (principal, agent_id)`, `user_sessions_principal_service_unique`, `idx_user_sessions_principal`, `idx_user_sessions_principal_service`) and drops the checks and columns. With only human rows left, the previous unique constraints cannot be violated.

## 059_user_grant_version

### Up

```sql
SET LOCAL lock_timeout = '5s';
ALTER TABLE user_grants ADD COLUMN version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE user_grants ADD CONSTRAINT chk_user_grants_version CHECK (version >= 1);
COMMENT ON COLUMN user_grants.version IS 'Incremented on every committed change to the grant; the strong ETag of an agent self-grant.';
```

### Down

```sql
SET LOCAL lock_timeout = '5s';
ALTER TABLE user_grants DROP CONSTRAINT chk_user_grants_version;
ALTER TABLE user_grants DROP COLUMN version;
```

## 060_agent_service_account_links

### Up

```sql
SET LOCAL lock_timeout = '5s';

ALTER TABLE service_accounts ADD CONSTRAINT uq_service_accounts_id_service UNIQUE (id, service_id);

CREATE TABLE agent_service_account_links (
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    service_id UUID NOT NULL,
    service_account_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT pk_agent_service_account_links PRIMARY KEY (agent_id, service_id),
    CONSTRAINT fk_agent_service_account_links_account
        FOREIGN KEY (service_account_id, service_id)
        REFERENCES service_accounts (id, service_id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_agent_service_account_links_account ON agent_service_account_links (service_account_id);

COMMENT ON TABLE agent_service_account_links IS 'The service account an agent uses at each service, chosen explicitly by an administrator. A linked account cannot be deleted.';
COMMENT ON CONSTRAINT fk_agent_service_account_links_account ON agent_service_account_links IS 'The account must belong to the linked service; RESTRICT protects linked accounts from deletion.';
```

### Down

```sql
SET LOCAL lock_timeout = '5s';
DROP TABLE agent_service_account_links;
ALTER TABLE service_accounts DROP CONSTRAINT uq_service_accounts_id_service;
```

Dropping links removes no access: before #473, no runtime path reads them. The rollback loses the administrators' account choices. The admin guide at `docs/guides/manage-agents-and-services.md` states this consequence alongside the link-management guidance.

## Tests (`tests/integration/migrations/agent_grants_migration_test.go`)

| Test | Asserts |
|---|---|
| `TestPrincipalKindMigrationClassifiesExistingRowsAsHuman` | Grants and sessions seeded at `057`, including a principal whose text is a UUID, are `human` after `058`. Grant content, `granted_permission_sets`, `valid_until` and session ciphertext are unchanged. |
| `TestPrincipalKindAllowsSameTextHumanAndAgentRows` | A human row and an agent row with the same principal and agent (grants) or service (sessions) coexist. A second row of the same kind violates uniqueness. |
| `TestPrincipalKindRejectsAgentGrantForAnotherAgent` | `chk_user_grants_agent_self_grant` refuses `principal <> agent_id::text` for agent rows. An insert without a kind fails (no default). |
| `TestPrincipalKindDownRefusesAgentRows` | Down fails with the guard message, and the schema stays at `058`. After the agent rows are deleted, down succeeds, and up–down–up repeats without data change. |
| `TestUserGrantVersionMigration` | Existing rows get version 1. Down and up repeat cleanly. |
| `TestAgentServiceAccountLinksMigration` | A link to another service's account is refused. Deleting a linked account is refused (`23503`). Deleting the agent cascades. Down drops the table, and up recreates it. |
