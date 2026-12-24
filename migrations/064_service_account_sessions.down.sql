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
