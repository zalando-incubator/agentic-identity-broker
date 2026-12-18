SET LOCAL lock_timeout = '5s';

ALTER TABLE service_accounts ADD CONSTRAINT uq_service_accounts_id_service UNIQUE (id, service_id);

CREATE TABLE agent_service_account_links (
    agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    service_id UUID NOT NULL,
    service_account_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT pk_agent_service_account_links PRIMARY KEY (agent_id, service_id),
    CONSTRAINT fk_agent_service_account_links_account
        FOREIGN KEY (service_account_id, service_id)
        REFERENCES service_accounts (id, service_id)
        ON DELETE RESTRICT
);

CREATE INDEX idx_agent_service_account_links_account ON agent_service_account_links (service_account_id);

COMMENT ON TABLE agent_service_account_links IS 'The service account an agent uses at each service, chosen explicitly by an administrator. A linked account cannot be deleted.';
COMMENT ON CONSTRAINT fk_agent_service_account_links_account ON agent_service_account_links IS 'The account must belong to the linked service; RESTRICT protects linked accounts from deletion.';
