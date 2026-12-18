SET LOCAL lock_timeout = '5s';

ALTER TABLE user_grants ADD COLUMN version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE user_grants ADD CONSTRAINT chk_user_grants_version CHECK (version >= 1);
COMMENT ON COLUMN user_grants.version IS 'Incremented on every committed change to the grant; paired with the grant ID for an agent self-grant strong ETag.';
