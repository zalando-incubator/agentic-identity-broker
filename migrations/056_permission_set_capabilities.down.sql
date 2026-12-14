SET LOCAL lock_timeout = '5s';

DO $$
DECLARE
    violations INTEGER;
BEGIN
    SELECT COUNT(*) INTO violations FROM capabilities c
    WHERE (SELECT COUNT(*) FROM capability_service_scopes css WHERE css.capability_id = c.id) <> 1;
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 056 down refused: % capability(ies) need more or fewer than one service', violations;
    END IF;

    SELECT COUNT(*) INTO violations FROM capabilities c
    WHERE (SELECT COUNT(*) FROM permission_set_capabilities psc WHERE psc.capability_id = c.id) <> 1;
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 056 down refused: % capability(ies) are included by a number of permission sets other than one', violations;
    END IF;

    SELECT COUNT(*) INTO violations FROM (
        SELECT psc.permission_set_id, css.service_id
        FROM permission_set_capabilities psc
        JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
        GROUP BY psc.permission_set_id, css.service_id
        HAVING COUNT(*) > 1
    ) duplicated;
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 056 down refused: % permission set service(s) are needed by more than one capability', violations;
    END IF;

    SELECT COUNT(*) INTO violations
    FROM agents a
    CROSS JOIN LATERAL jsonb_array_elements(a.permission_sets) AS entry
    WHERE entry ? 'capabilities';
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 056 down refused: % agent permission-set entry(ies) list capabilities', violations;
    END IF;

    SELECT COUNT(*) INTO violations FROM permission_sets ps
    WHERE NOT EXISTS (SELECT 1 FROM permission_set_capabilities psc WHERE psc.permission_set_id = ps.id);
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 056 down refused: % permission set(s) have no capability entries', violations;
    END IF;
END
$$;

CREATE TABLE permission_set_service_scopes (
    permission_set_id UUID   NOT NULL REFERENCES permission_sets(id) ON DELETE CASCADE,
    service_id        UUID   NOT NULL REFERENCES thirdparty_oauth2_services(id) ON DELETE RESTRICT,
    scopes            JSONB  NOT NULL,
    requirement_type  TEXT   NOT NULL DEFAULT 'optional',
    PRIMARY KEY (permission_set_id, service_id)
);

INSERT INTO permission_set_service_scopes (permission_set_id, service_id, scopes, requirement_type)
SELECT psc.permission_set_id, css.service_id, css.scopes, psc.requirement_type
FROM permission_set_capabilities psc
JOIN capability_service_scopes css ON css.capability_id = psc.capability_id;

DROP TABLE permission_set_capabilities;
DELETE FROM capability_groups;
