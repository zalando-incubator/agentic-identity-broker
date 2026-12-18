SET LOCAL lock_timeout = '5s';

ALTER TABLE user_grants DROP CONSTRAINT chk_user_grants_version;
ALTER TABLE user_grants DROP COLUMN version;
