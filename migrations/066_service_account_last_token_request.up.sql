SET LOCAL lock_timeout = '5s';

ALTER TABLE service_accounts
    ADD COLUMN last_token_success_at TIMESTAMPTZ,
    ADD COLUMN last_token_failure_at TIMESTAMPTZ,
    ADD COLUMN last_token_failure_class VARCHAR(64);

ALTER TABLE service_accounts
    ADD CONSTRAINT chk_service_accounts_last_token_failure CHECK (
        (last_token_failure_at IS NULL AND last_token_failure_class IS NULL)
        OR
        (last_token_failure_at IS NOT NULL AND last_token_failure_class IS NOT NULL
            AND last_token_failure_class <> ''));

COMMENT ON COLUMN service_accounts.last_token_success_at IS 'Time of the last successful token request with the current credential. Diagnosis only; never part of a decision.';
COMMENT ON COLUMN service_accounts.last_token_failure_at IS 'Time of the most recent token request when it failed; NULL after a success.';
COMMENT ON COLUMN service_accounts.last_token_failure_class IS 'Why that request failed. The set of classes is enforced in the domain.';
COMMENT ON COLUMN service_accounts.credential_summary IS 'Non-secret recognition data by format. signed_jwt: use, unverified iss, sub, kid, exp and a SHA-256 fingerprint of the token. private_key: issuer, subject, audience, token_endpoint, algorithm, key_id and a public-key fingerprint. google_service_account_json: client_email, key_id, token_endpoint and a public-key fingerprint. client_secret: client_id and token_endpoint_auth_method. private_key_jwt: client_id, key_id and a public-key fingerprint.';
