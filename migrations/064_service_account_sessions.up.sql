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
