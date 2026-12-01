SET LOCAL statement_timeout = '5s';

DO $migration$
BEGIN
    LOCK TABLE user_grants, user_sessions, service_accounts IN ACCESS EXCLUSIVE MODE NOWAIT;

    ALTER TABLE user_grants
        ADD COLUMN principal_kind VARCHAR(16) NOT NULL DEFAULT 'human',
        ADD CONSTRAINT chk_user_grants_principal_kind CHECK (principal_kind IN ('human', 'agent')),
        ADD CONSTRAINT chk_user_grants_agent_principal CHECK (principal_kind <> 'agent' OR principal = agent_id::text),
        DROP CONSTRAINT uq_principal_agent,
        ADD CONSTRAINT uq_user_grants_kind_principal_agent UNIQUE (principal_kind, principal, agent_id);

    ALTER TABLE user_sessions
        ADD COLUMN principal_kind VARCHAR(16) NOT NULL DEFAULT 'human',
        ADD CONSTRAINT chk_user_sessions_principal_kind CHECK (principal_kind IN ('human', 'agent')),
        DROP CONSTRAINT user_sessions_principal_service_unique,
        ADD CONSTRAINT uq_user_sessions_kind_principal_service UNIQUE (principal_kind, principal, service_id);

    DROP INDEX idx_user_sessions_principal_service;

    ALTER TABLE service_accounts
        ADD CONSTRAINT uq_service_accounts_id_service UNIQUE (id, service_id);

    CREATE TABLE agent_grants (
        grant_id UUID PRIMARY KEY REFERENCES user_grants(id) ON DELETE CASCADE,
        version BIGINT NOT NULL DEFAULT 1,
        CONSTRAINT chk_agent_grants_version CHECK (version >= 1)
    );

    CREATE TABLE agent_grant_service_account_bindings (
        grant_id UUID NOT NULL REFERENCES agent_grants(grant_id) ON DELETE CASCADE,
        service_id UUID NOT NULL,
        service_account_id UUID NOT NULL,
        PRIMARY KEY (grant_id, service_id),
        CONSTRAINT fk_agent_grant_bindings_account FOREIGN KEY (service_account_id, service_id)
            REFERENCES service_accounts(id, service_id) ON DELETE RESTRICT
    );

    CREATE INDEX idx_agent_grant_bindings_account ON agent_grant_service_account_bindings (service_account_id);
END
$migration$;

COMMENT ON COLUMN user_grants.principal_kind IS 'Kind of the principal: human for a person authenticated by the pre-authentication source (every grant before migration 053), agent for an administrator''s agent grant whose principal is the agent''s own UUID. Set by the writing operation, never inferred from the principal text.';
COMMENT ON CONSTRAINT chk_user_grants_agent_principal ON user_grants IS 'An agent grant''s principal is the agent''s own UUID, so the kind-scoped unique constraint allows at most one agent grant per agent.';
COMMENT ON CONSTRAINT uq_user_grants_kind_principal_agent ON user_grants IS 'One grant per (principal kind, principal, agent). A human grant and an agent grant with equal principal text are distinct.';
COMMENT ON COLUMN user_sessions.principal_kind IS 'Kind of the principal: human for a person authenticated by the pre-authentication source (every session before migration 053), agent for a machine session.';
COMMENT ON CONSTRAINT uq_user_sessions_kind_principal_service ON user_sessions IS 'One session per (principal kind, principal, service_id). Upsert semantics: first callback wins, subsequent callbacks replace tokens.';
COMMENT ON CONSTRAINT uq_service_accounts_id_service ON service_accounts IS 'Target of the composite foreign key that binds an agent grant to an account of the same service.';
COMMENT ON TABLE agent_grants IS 'Version of each agent grant, stored beside its user_grants row of principal kind agent. Removed with the grant and so with the agent. Rolling back migration 053 erases every agent grant.';
COMMENT ON COLUMN agent_grants.version IS 'Incremented on every committed change; the strong ETag.';
COMMENT ON TABLE agent_grant_service_account_bindings IS 'Service-account bindings of an agent grant: at most one account per covered service. Removed with the grant. Rolling back migration 053 erases every binding.';
COMMENT ON COLUMN agent_grant_service_account_bindings.service_account_id IS 'The bound service account. It must belong to service_id, and it cannot be deleted while bound.';
COMMENT ON CONSTRAINT fk_agent_grant_bindings_account ON agent_grant_service_account_bindings IS 'ON DELETE RESTRICT: a bound service account cannot be deleted, and an account of another service cannot be bound.';
