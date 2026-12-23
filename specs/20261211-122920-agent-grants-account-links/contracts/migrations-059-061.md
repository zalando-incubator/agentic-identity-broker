# Contract: Migrations 059–061

**Status**: Proposed. It needs maintainer approval (plan.md, approval item D1) before implementation.

Accepted `058_capability_metadata` and Admin API 4.1.0 belong to `20261211-142229-capability-object-metadata` and remain unchanged. This feature follows that baseline with migrations 059–061; a rollback to 058 retains capability metadata (review F1). Each pair is atomic: it runs in one transaction and has no `-- migrate:no-transaction` marker. Every query lists its columns. `SET LOCAL lock_timeout = '5s'` opens each 059–061 file. Migration `058` instead uses `SET LOCAL statement_timeout = '1s'` and `ACCESS EXCLUSIVE` locks with `NOWAIT` in both directions. Tests live in `tests/integration/migrations/agent_grants_migration_test.go` and run on embedded PostgreSQL through `tests/postgrestest`.

## Upgrade and binary rollback boundary

**Proposed (D3; analysis U1)**: Migration `059` is a no-coexistence boundary. Drain in-flight requests and stop all old kind-unaware broker instances and broker jobs sharing this database before applying `059`–`061`. Only kind-aware binaries compatible with schema `061` may start afterward. A planned broker availability interruption is required. Old readers/deleters do not filter owner kind; failed old inserts alone do not protect agent rows. The migration does not enforce the operational drain, and rolling old/new coexistence is unsupported.

Rollback at schema `061` may use only a schema-compatible, kind-aware binary. To return to an old kind-unaware binary: stop/drain all brokers/jobs; preflight that no agent-kind grants/sessions exist before any down migration; apply `061` down (loses links), `060` down and guarded `059` down; verify schema `058` before restarting the old binary. If the preflight or guard fails, use the kind-aware release or explicitly remove agent rows before retrying; do not bypass the guard. Keep brokers stopped throughout transitions and after any partial down failure. Research R18 records the rationale and rolling-isolation alternative. Quickstart describes transition validation; architecture/release-facing guidance must state this compatibility boundary.

## 059_principal_kind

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
ALTER TABLE user_sessions ADD COLUMN principal_agent_id UUID
    GENERATED ALWAYS AS (CASE WHEN principal_kind = 'agent' THEN principal::uuid END) STORED;
ALTER TABLE user_sessions
    ADD CONSTRAINT fk_user_sessions_agent_owner FOREIGN KEY (principal_agent_id) REFERENCES agents(id) ON DELETE CASCADE,
    ADD CONSTRAINT chk_user_sessions_agent_owner CHECK (principal_kind <> 'agent' OR principal = principal_agent_id::text);
CREATE INDEX idx_user_sessions_agent_owner ON user_sessions (principal_agent_id);

COMMENT ON COLUMN user_grants.principal_kind IS 'Owner kind: human (pre-authenticated user) or agent (an agent acting as itself; principal is its UUID). Never inferred from the principal text.';
COMMENT ON COLUMN user_sessions.principal_kind IS 'Owner kind: human or agent. Part of the session identity; never inferred from the principal text.';
COMMENT ON CONSTRAINT uq_user_grants_kind_principal_agent ON user_grants IS 'One grant per owner kind, principal and agent.';
COMMENT ON CONSTRAINT user_sessions_kind_principal_service_unique ON user_sessions IS 'One session per owner kind, principal and service.';
```

Existing rows get `human` from the transient default. No row is inspected or reclassified (FR-016, Scenario 4.3); their generated owner reference is null. **Proposed (D1; review F5, retain-schema alternative)**: establish agent-kind session ownership now, inherited by #473, with database-enforced owner integrity. Agent-kind principals must be canonical UUID text, refer to an existing agent, and cascade on owner deletion. The generated owner column cannot be supplied independently. #473 must keep this canonical-owner/FK/cascade shape or introduce a superseding ADR and migration. Restricting the session CHECK to human until #473 is the main alternative: it defers that commitment but prevents this feature's same-text session isolation tests from exercising production-schema agent rows. No agent session API or writer is added.

### Down (guarded)

```sql
SET LOCAL lock_timeout = '5s';

LOCK TABLE user_grants, user_sessions IN ACCESS EXCLUSIVE MODE;

DO $$
DECLARE
    agent_grants INTEGER;
    agent_sessions INTEGER;
BEGIN
    SELECT COUNT(*) INTO agent_grants FROM user_grants WHERE principal_kind = 'agent';
    SELECT COUNT(*) INTO agent_sessions FROM user_sessions WHERE principal_kind = 'agent';
    IF agent_grants > 0 OR agent_sessions > 0 THEN
        RAISE EXCEPTION 'migration 059 down aborted: % agent grant(s) and % agent session(s) exist; delete agent self-grants and agent sessions before rolling back, because dropping the owner kind would turn them into human state', agent_grants, agent_sessions;
    END IF;
END
$$;
```

The locks are acquired in the listed order **before** either guard SELECT, in the same READ COMMITTED transaction as the remaining down DDL, and held until commit/rollback. A pre-existing writer must finish before the guard reads; a writer starting later waits, so no agent-kind insert/update can slip between the check and dropping kind. A lock timeout aborts the whole migration without changes.

It drops the generated session-owner foreign key, check, index and column, then restores the previous constraints and indexes (`uq_principal_agent`, `idx_grants_principal`, `idx_grants_active (principal, agent_id)`, `user_sessions_principal_service_unique`, `idx_user_sessions_principal`, `idx_user_sessions_principal_service`) and drops the checks and columns. With only human rows left, the previous unique constraints cannot be violated.

## 060_user_grant_version

### Up

```sql
SET LOCAL lock_timeout = '5s';
ALTER TABLE user_grants ADD COLUMN version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE user_grants ADD CONSTRAINT chk_user_grants_version CHECK (version >= 1);
COMMENT ON COLUMN user_grants.version IS 'Incremented on every committed change to the grant; paired with the grant ID for an agent self-grant strong ETag.';
```

### Down

```sql
SET LOCAL lock_timeout = '5s';
ALTER TABLE user_grants DROP CONSTRAINT chk_user_grants_version;
ALTER TABLE user_grants DROP COLUMN version;
```

## 061_agent_service_account_links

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
| `TestPrincipalKindMigrationClassifiesExistingRowsAsHuman` | Grants and sessions seeded at `058`, including a principal whose text is a UUID, are `human` after `059`. Grant content, `granted_permission_sets`, `valid_until` and session ciphertext are unchanged. |
| `TestPrincipalKindAllowsSameTextHumanAndAgentRows` | A human row and an agent row with the same principal and agent (grants) or service (sessions) coexist. A second row of the same kind violates uniqueness. Agent fixtures name an existing owner. |
| `TestAgentSessionOwnerIntegrity` | Agent session principals must be canonical existing-agent UUIDs; malformed/noncanonical/missing owners fail. Human UUID-looking principals need no Agent. Generated owner references cannot be overridden; deleting an owner cascades only its agent sessions, preserving same-text human sessions. |
| `TestPrincipalKindRejectsAgentGrantForAnotherAgent` | `chk_user_grants_agent_self_grant` refuses `principal <> agent_id::text` for agent rows. An insert without a kind fails (no default). |
| `TestPrincipalKindDownRefusesAgentRows` | Grant-only and session-only cases each fail with the guard message and leave version `059` unchanged. After the agent rows are deleted, down succeeds and up–down–up preserves human data, restoring exactly the old constraints/indexes. |
| `TestPrincipalKindDownSerializesAgentGrantInsert` / `TestPrincipalKindDownSerializesAgentSessionInsert` | Synchronize two real connections for each table and each ordering: an insert held open before lock acquisition must commit before the guard, which then refuses down; once down holds both locks with an empty guard, a concurrent agent-kind insert cannot commit before DDL ends and then fails against the old schema. Assert no agent row is reclassified human, locks hold through column removal, and failure/timeout leaves the schema/data intact. Test helpers use SQL only in tests, not production hooks. |
| `TestPrincipalKindStoppedBrokerTransition` | The historical-058 fixture is closed before migration; with all fixture servers stopped, apply production 059–061, start only new kind-aware Builder servers and preserve human rows while adding a same-text self-grant. Pair with Scenario 4.3; do not treat legacy access to the upgraded schema as supported. |
| `TestPrincipalKindRollbackTransition` | A kind-aware restart at 061 preserves both kinds. Preflight/guard refuse a return to the kind-unaware schema while agent rows exist without altering human data. After explicit cleanup and stopped-broker 061/060/059 down, the 058 shape is restored and historical human reads work before the legacy-shaped fixture restarts. No mixed-version fixture overlap. |
| `TestUserGrantVersionMigration` | Existing rows get version 1. Down and up repeat cleanly. |
| `TestAgentServiceAccountLinksMigration` | A link to another service's account is refused. Deleting a linked account is refused (`23503`). Deleting the agent cascades. Down drops the table, and up recreates it. |
