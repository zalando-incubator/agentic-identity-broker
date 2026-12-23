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

ALTER TABLE user_sessions
    DROP CONSTRAINT fk_user_sessions_agent_owner,
    DROP CONSTRAINT chk_user_sessions_agent_owner;
DROP INDEX idx_user_sessions_agent_owner;
ALTER TABLE user_sessions DROP COLUMN principal_agent_id;

ALTER TABLE user_grants DROP CONSTRAINT uq_user_grants_kind_principal_agent;
DROP INDEX idx_grants_kind_principal;
DROP INDEX idx_grants_active;
ALTER TABLE user_grants
    DROP CONSTRAINT chk_user_grants_agent_self_grant,
    DROP CONSTRAINT chk_user_grants_principal_kind;
ALTER TABLE user_grants DROP COLUMN principal_kind;
ALTER TABLE user_grants ADD CONSTRAINT uq_principal_agent UNIQUE (principal, agent_id);
CREATE INDEX idx_grants_principal ON user_grants (principal);
CREATE INDEX idx_grants_active ON user_grants (principal, agent_id) WHERE valid_until IS NULL;
COMMENT ON CONSTRAINT uq_principal_agent ON user_grants IS 'Enforces one grant per user-agent pair';

ALTER TABLE user_sessions DROP CONSTRAINT user_sessions_kind_principal_service_unique;
DROP INDEX idx_user_sessions_kind_principal;
ALTER TABLE user_sessions DROP CONSTRAINT chk_user_sessions_principal_kind;
ALTER TABLE user_sessions DROP COLUMN principal_kind;
ALTER TABLE user_sessions ADD CONSTRAINT user_sessions_principal_service_unique UNIQUE (principal, service_id);
CREATE INDEX idx_user_sessions_principal ON user_sessions (principal);
CREATE INDEX idx_user_sessions_principal_service ON user_sessions (principal, service_id);
COMMENT ON CONSTRAINT user_sessions_principal_service_unique ON user_sessions IS
'Enforces one session per (principal, service_id) pair. Prevents race conditions during OAuth2 callback. Upsert semantics: first callback wins, subsequent callbacks replace tokens.';
