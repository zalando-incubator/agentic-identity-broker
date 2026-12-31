SET LOCAL lock_timeout = '5s';

ALTER TABLE service_accounts
    DROP CONSTRAINT chk_service_accounts_last_token_failure,
    DROP COLUMN last_token_failure_class,
    DROP COLUMN last_token_failure_at,
    DROP COLUMN last_token_success_at;

COMMENT ON COLUMN service_accounts.credential_summary IS 'Non-secret recognition data: format, use, unverified iss, sub, kid, exp and a SHA-256 fingerprint.';
