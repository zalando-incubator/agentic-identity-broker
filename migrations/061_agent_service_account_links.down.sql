SET LOCAL lock_timeout = '5s';

DROP TABLE agent_service_account_links;
ALTER TABLE service_accounts DROP CONSTRAINT uq_service_accounts_id_service;
