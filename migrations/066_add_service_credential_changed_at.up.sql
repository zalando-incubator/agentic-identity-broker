-- Bounds the lock retries below (about 10 s) and the metadata-only DDL.
SET LOCAL statement_timeout = '15s';

DO $migration$
DECLARE
    attempt INTEGER := 0;
BEGIN
    -- A token refresh reads the service inside a transaction that stays open across the provider
    -- call. Retry without ever queueing an exclusive lock behind live traffic, as 062 does.
    LOOP
        BEGIN
            LOCK TABLE thirdparty_oauth2_services IN ACCESS EXCLUSIVE MODE NOWAIT;
            EXIT;
        EXCEPTION WHEN lock_not_available THEN
            attempt := attempt + 1;
            IF attempt >= 40 THEN
                RAISE;
            END IF;
            PERFORM pg_sleep(0.25);
        END;
    END LOOP;

    ALTER TABLE thirdparty_oauth2_services
        ADD COLUMN credential_changed_at TIMESTAMPTZ;
END
$migration$;

COMMENT ON COLUMN thirdparty_oauth2_services.credential_changed_at IS 'When the credential last changed; NULL for a credential set before Admin API 5.0.0.';
