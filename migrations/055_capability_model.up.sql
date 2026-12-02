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

CREATE TABLE permission_set_capabilities (
    permission_set_id UUID NOT NULL,
    capability_id     UUID NOT NULL,
    position          INTEGER NOT NULL,
    requirement_type  TEXT NOT NULL CHECK (requirement_type IN ('mandatory', 'optional')),
    PRIMARY KEY (permission_set_id, capability_id),
    CONSTRAINT fk_permission_set_capabilities_set FOREIGN KEY (permission_set_id) REFERENCES permission_sets (id) ON DELETE CASCADE,
    CONSTRAINT fk_permission_set_capabilities_capability FOREIGN KEY (capability_id) REFERENCES capabilities (id) ON DELETE RESTRICT,
    CONSTRAINT uq_permission_set_capabilities_position UNIQUE (permission_set_id, position)
);
CREATE INDEX idx_permission_set_capabilities_capability ON permission_set_capabilities (capability_id);
CREATE INDEX idx_capability_service_scopes_service ON capability_service_scopes (service_id);

CREATE TEMPORARY TABLE capability_migration_map (
    permission_set_id UUID NOT NULL,
    service_id        UUID NOT NULL,
    capability_id     UUID NOT NULL,
    group_id          UUID NOT NULL,
    position          INTEGER NOT NULL,
    candidate         TEXT NOT NULL,
    PRIMARY KEY (permission_set_id, service_id)
);

CREATE TEMPORARY TABLE capability_group_migration_map (
    permission_set_id UUID PRIMARY KEY,
    group_id          UUID NOT NULL
);

INSERT INTO capability_group_migration_map (permission_set_id, group_id)
SELECT ps.id, gen_random_uuid()
FROM permission_sets ps;

INSERT INTO capability_groups (id, canonical_id, name, description, created_at, updated_at)
SELECT gm.group_id, ps.canonical_id, ps.name, ps.description, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
FROM capability_group_migration_map gm
JOIN permission_sets ps ON ps.id = gm.permission_set_id;

INSERT INTO capability_migration_map (permission_set_id, service_id, capability_id, group_id, position, candidate)
SELECT psss.permission_set_id,
       psss.service_id,
       gen_random_uuid(),
       gm.group_id,
       (row_number() OVER (PARTITION BY psss.permission_set_id ORDER BY psss.service_id) - 1)::INTEGER,
       coalesce(ps.canonical_id, ps.id::text) || '-' || coalesce(svc.canonical_id, svc.id::text)
FROM permission_set_service_scopes psss
JOIN permission_sets ps ON ps.id = psss.permission_set_id
JOIN thirdparty_oauth2_services svc ON svc.id = psss.service_id
JOIN capability_group_migration_map gm ON gm.permission_set_id = psss.permission_set_id;

INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, created_at, updated_at)
SELECT cm.capability_id,
       cm.group_id,
       cm.position,
       CASE
           WHEN length(cm.candidate) > 128
             OR cm.candidate COLLATE "C" !~ '^[A-Za-z0-9._-]{1,128}$'
             OR cm.candidate COLLATE "C" ~ '^([0-9A-Fa-f]{32}|[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})$'
             OR (SELECT COUNT(*) FROM capability_migration_map other WHERE other.candidate = cm.candidate) > 1
           THEN 'cap-' || md5(cm.permission_set_id::text || ':' || cm.service_id::text)
           ELSE cm.candidate
       END,
       svc.display_name,
       'Migrated from permission set ' || ps.name,
       FALSE,
       CURRENT_TIMESTAMP,
       CURRENT_TIMESTAMP
FROM capability_migration_map cm
JOIN permission_sets ps ON ps.id = cm.permission_set_id
JOIN thirdparty_oauth2_services svc ON svc.id = cm.service_id;

INSERT INTO capability_service_scopes (capability_id, service_id, position, scopes)
SELECT cm.capability_id, cm.service_id, 0, psss.scopes
FROM capability_migration_map cm
JOIN permission_set_service_scopes psss
  ON psss.permission_set_id = cm.permission_set_id AND psss.service_id = cm.service_id;

INSERT INTO permission_set_capabilities (permission_set_id, capability_id, position, requirement_type)
SELECT cm.permission_set_id, cm.capability_id, cm.position, psss.requirement_type
FROM capability_migration_map cm
JOIN permission_set_service_scopes psss
  ON psss.permission_set_id = cm.permission_set_id AND psss.service_id = cm.service_id;

DO $$
DECLARE
    unmapped INTEGER;
BEGIN
    SELECT COUNT(*) INTO unmapped
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(coalesce(entry -> 'included_service_ids', '[]'::jsonb)) AS included(service_id)
    WHERE NOT EXISTS (
        SELECT 1 FROM capability_migration_map cm
        WHERE cm.permission_set_id = (entry ->> 'permission_set_id')::uuid
          AND cm.service_id = included.service_id::uuid
    );
    IF unmapped > 0 THEN
        RAISE EXCEPTION 'migration 055 aborted: % grant service reference(s) name a service their permission set does not define; revoke those grants before upgrading', unmapped;
    END IF;
END
$$;

UPDATE user_grants ug
SET granted_permission_sets = converted.entries
FROM (
    SELECT g.id,
           coalesce(jsonb_agg(
               jsonb_build_object(
                   'permission_set_id', entry.value -> 'permission_set_id',
                   'granted_capability_ids', (
                       SELECT coalesce(jsonb_agg(to_jsonb(cm.capability_id::text) ORDER BY included.ordinality), '[]'::jsonb)
                       FROM jsonb_array_elements_text(coalesce(entry.value -> 'included_service_ids', '[]'::jsonb)) WITH ORDINALITY AS included(service_id, ordinality)
                       JOIN capability_migration_map cm
                         ON cm.permission_set_id = (entry.value ->> 'permission_set_id')::uuid
                        AND cm.service_id = included.service_id::uuid
                   )
               ) ORDER BY entry.ordinality
           ), '[]'::jsonb) AS entries
    FROM user_grants g
    CROSS JOIN LATERAL jsonb_array_elements(g.granted_permission_sets) WITH ORDINALITY AS entry(value, ordinality)
    GROUP BY g.id
) AS converted
WHERE ug.id = converted.id;

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    SELECT DISTINCT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid;

DROP TABLE permission_set_service_scopes;

DROP TABLE capability_migration_map;
DROP TABLE capability_group_migration_map;
