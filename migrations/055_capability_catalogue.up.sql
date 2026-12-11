CREATE TABLE capability_groups (
    id           UUID PRIMARY KEY,
    canonical_id VARCHAR(128),
    name         VARCHAR(255) NOT NULL,
    description  TEXT NOT NULL,
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX uq_capability_groups_canonical_id ON capability_groups (canonical_id) WHERE canonical_id IS NOT NULL;

CREATE TABLE capabilities (
    id           UUID PRIMARY KEY,
    group_id     UUID NOT NULL,
    position     INTEGER NOT NULL,
    canonical_id VARCHAR(128) NOT NULL,
    name         VARCHAR(255) NOT NULL,
    description  TEXT NOT NULL,
    read_only    BOOLEAN NOT NULL,
    created_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_capabilities_group FOREIGN KEY (group_id) REFERENCES capability_groups (id) ON DELETE CASCADE,
    CONSTRAINT uq_capabilities_canonical_id UNIQUE (canonical_id),
    CONSTRAINT uq_capabilities_group_position UNIQUE (group_id, position)
);

CREATE TABLE capability_service_scopes (
    capability_id UUID NOT NULL,
    service_id    UUID NOT NULL,
    position      INTEGER NOT NULL,
    scopes        JSONB NOT NULL,
    PRIMARY KEY (capability_id, service_id),
    CONSTRAINT fk_capability_service_scopes_capability FOREIGN KEY (capability_id) REFERENCES capabilities (id) ON DELETE CASCADE,
    CONSTRAINT fk_capability_service_scopes_service FOREIGN KEY (service_id) REFERENCES thirdparty_oauth2_services (id) ON DELETE RESTRICT
);
CREATE INDEX idx_capability_service_scopes_service ON capability_service_scopes (service_id);
