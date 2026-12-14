SET LOCAL lock_timeout = '5s';

DO $$
DECLARE
    unmapped INTEGER;
BEGIN
    SELECT COUNT(*) INTO unmapped
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(coalesce(entry -> 'included_service_ids', '[]'::jsonb)) AS included(service_id)
    WHERE NOT EXISTS (
        SELECT 1 FROM permission_set_service_scopes psss
        WHERE psss.permission_set_id = (entry ->> 'permission_set_id')::uuid
          AND psss.service_id = included.service_id::uuid
    );
    IF unmapped > 0 THEN
        RAISE EXCEPTION 'migration 056 aborted: % grant service reference(s) name a service their permission set does not define; revoke those grants before upgrading', unmapped;
    END IF;
END
$$;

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
CREATE TEMPORARY TABLE capability_migration_map (
    permission_set_id UUID NOT NULL,
    service_id        UUID NOT NULL,
    capability_id     UUID NOT NULL,
    group_id          UUID NOT NULL,
    position          INTEGER NOT NULL,
    candidate         TEXT NOT NULL,
    fallback          TEXT NOT NULL,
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
SELECT gm.group_id,
       CASE
           WHEN EXISTS (SELECT 1 FROM capability_groups existing WHERE existing.canonical_id = ps.canonical_id) THEN NULL
           ELSE ps.canonical_id
       END,
       ps.name, ps.description, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
FROM capability_group_migration_map gm
JOIN permission_sets ps ON ps.id = gm.permission_set_id;

INSERT INTO capability_migration_map (permission_set_id, service_id, capability_id, group_id, position, candidate, fallback)
SELECT psss.permission_set_id,
       psss.service_id,
       gen_random_uuid(),
       gm.group_id,
       (row_number() OVER (PARTITION BY psss.permission_set_id ORDER BY psss.service_id) - 1)::INTEGER,
       coalesce(ps.canonical_id, ps.id::text) || '-' || coalesce(svc.canonical_id, svc.id::text),
       'cap-' || md5(psss.permission_set_id::text || ':' || psss.service_id::text)
FROM permission_set_service_scopes psss
JOIN permission_sets ps ON ps.id = psss.permission_set_id
JOIN thirdparty_oauth2_services svc ON svc.id = psss.service_id
JOIN capability_group_migration_map gm ON gm.permission_set_id = psss.permission_set_id;

-- The canonical-ID choice below looks up candidates once per row; without this index each
-- lookup scans the whole map.
CREATE INDEX ON capability_migration_map (candidate);

INSERT INTO capabilities (id, group_id, position, canonical_id, name, description, read_only, created_at, updated_at)
SELECT cm.capability_id,
       cm.group_id,
       cm.position,
       CASE
           WHEN NOT (length(cm.candidate) > 128
             OR cm.candidate COLLATE "C" !~ '^[A-Za-z0-9._-]{1,128}$'
             OR cm.candidate COLLATE "C" ~ '^([0-9A-Fa-f]{32}|[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})$'
             OR (SELECT COUNT(*) FROM capability_migration_map other WHERE other.candidate = cm.candidate) > 1
             OR EXISTS (SELECT 1 FROM capabilities existing WHERE existing.canonical_id = cm.candidate))
           THEN cm.candidate
           WHEN EXISTS (SELECT 1 FROM capabilities existing WHERE existing.canonical_id = cm.fallback)
             OR EXISTS (SELECT 1 FROM capability_migration_map other WHERE other.candidate = cm.fallback)
           THEN 'cap-' || replace(cm.capability_id::text, '-', '')
           ELSE cm.fallback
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

DROP TABLE permission_set_service_scopes;

DROP TABLE capability_migration_map;
DROP TABLE capability_group_migration_map;
