-- Rolling back erases every agent grant, its version and its service-account bindings.
-- A restored UNIQUE (principal, agent_id) could otherwise collide with a human grant whose principal equals the agent's UUID.
SET LOCAL statement_timeout = '5s';

DO $migration$
BEGIN
    LOCK TABLE user_grants, user_sessions, service_accounts IN ACCESS EXCLUSIVE MODE NOWAIT;

    DELETE FROM user_grants WHERE principal_kind = 'agent';

    DROP TABLE agent_grant_service_account_bindings;
    DROP TABLE agent_grants;

    ALTER TABLE service_accounts
        DROP CONSTRAINT uq_service_accounts_id_service;

    ALTER TABLE user_sessions
        DROP CONSTRAINT uq_user_sessions_kind_principal_service,
        ADD CONSTRAINT user_sessions_principal_service_unique UNIQUE (principal, service_id);

    CREATE INDEX idx_user_sessions_principal_service ON user_sessions (principal, service_id);

    ALTER TABLE user_sessions
        DROP CONSTRAINT chk_user_sessions_principal_kind,
        DROP COLUMN principal_kind;

    ALTER TABLE user_grants
        DROP CONSTRAINT uq_user_grants_kind_principal_agent,
        DROP CONSTRAINT chk_user_grants_agent_principal,
        DROP CONSTRAINT chk_user_grants_principal_kind,
        ADD CONSTRAINT uq_principal_agent UNIQUE (principal, agent_id);

    ALTER TABLE user_grants
        DROP COLUMN principal_kind;
END
$migration$;

COMMENT ON CONSTRAINT user_sessions_principal_service_unique ON user_sessions IS
'Enforces one session per (principal, service_id) pair. Prevents race conditions during OAuth2 callback. Upsert semantics: first callback wins, subsequent callbacks replace tokens.';
COMMENT ON CONSTRAINT uq_principal_agent ON user_grants IS 'Enforces one grant per user-agent pair';
