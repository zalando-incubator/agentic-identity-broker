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
