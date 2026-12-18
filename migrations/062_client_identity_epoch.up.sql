-- Keep table scans in 063, after this transaction releases its exclusive locks.
-- Bounds the lock retries below (about 10 s) and the metadata-only DDL.
SET LOCAL statement_timeout = '15s';

DO $migration$
DECLARE
    attempt INTEGER := 0;
BEGIN
    -- A sweep or proactive refresh holds session row locks across provider calls, so one NOWAIT
    -- attempt fails often. Retry without ever queueing an exclusive lock behind live traffic.
    LOOP
        BEGIN
            LOCK TABLE thirdparty_oauth2_services, user_sessions
                IN ACCESS EXCLUSIVE MODE NOWAIT;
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
        ADD COLUMN client_identity_epoch BIGINT NOT NULL DEFAULT 0;

    CREATE TABLE service_client_identity_changes (
        service_id UUID NOT NULL REFERENCES thirdparty_oauth2_services(id) ON DELETE CASCADE,
        epoch      BIGINT NOT NULL CHECK (epoch > 0),
        client_id  TEXT NOT NULL CHECK (client_id <> ''),
        changed_at TIMESTAMPTZ NOT NULL,
        PRIMARY KEY (service_id, epoch)
    );

    ALTER TABLE user_sessions
        ADD COLUMN client_identity_epoch BIGINT NULL,
        ADD COLUMN client_id_invalidated_at TIMESTAMPTZ NULL;
END
$migration$;
