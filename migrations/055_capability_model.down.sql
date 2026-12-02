DO $$
DECLARE
    violations INTEGER;
BEGIN
    SELECT COUNT(*) INTO violations FROM capabilities c
    WHERE (SELECT COUNT(*) FROM capability_service_scopes css WHERE css.capability_id = c.id) <> 1;
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 055 down refused: % capability(ies) need more or fewer than one service', violations;
    END IF;

    SELECT COUNT(*) INTO violations FROM capabilities c
    WHERE (SELECT COUNT(*) FROM permission_set_capabilities psc WHERE psc.capability_id = c.id) <> 1;
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 055 down refused: % capability(ies) are included by a number of permission sets other than one', violations;
    END IF;

    SELECT COUNT(*) INTO violations FROM (
        SELECT psc.permission_set_id, css.service_id
        FROM permission_set_capabilities psc
        JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
        GROUP BY psc.permission_set_id, css.service_id
        HAVING COUNT(*) > 1
    ) duplicated;
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 055 down refused: % permission set service(s) are needed by more than one capability', violations;
    END IF;

    SELECT COUNT(*) INTO violations
    FROM agents a
    CROSS JOIN LATERAL jsonb_array_elements(a.permission_sets) AS entry
    WHERE entry ? 'capabilities';
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 055 down refused: % agent permission-set entry(ies) list capabilities', violations;
    END IF;

    SELECT COUNT(*) INTO violations FROM permission_sets ps
    WHERE NOT EXISTS (SELECT 1 FROM permission_set_capabilities psc WHERE psc.permission_set_id = ps.id);
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 055 down refused: % permission set(s) have no capability entries', violations;
    END IF;

    SELECT COUNT(*) INTO violations
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(coalesce(entry -> 'granted_capability_ids', '[]'::jsonb)) AS granted(capability_id)
    WHERE NOT EXISTS (
        SELECT 1 FROM permission_set_capabilities psc
        WHERE psc.permission_set_id = (entry ->> 'permission_set_id')::uuid
          AND psc.capability_id = granted.capability_id::uuid
    );
    IF violations > 0 THEN
        RAISE EXCEPTION 'migration 055 down refused: % grant capability reference(s) name a capability missing from their permission set', violations;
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

UPDATE user_grants ug
SET granted_permission_sets = converted.entries
FROM (
    SELECT g.id,
           coalesce(jsonb_agg(
               jsonb_build_object(
                   'permission_set_id', entry.value -> 'permission_set_id',
                   'included_service_ids', (
                       SELECT coalesce(jsonb_agg(to_jsonb(css.service_id::text) ORDER BY granted.ordinality), '[]'::jsonb)
                       FROM jsonb_array_elements_text(coalesce(entry.value -> 'granted_capability_ids', '[]'::jsonb)) WITH ORDINALITY AS granted(capability_id, ordinality)
                       JOIN capability_service_scopes css ON css.capability_id = granted.capability_id::uuid
                   )
               ) ORDER BY entry.ordinality
           ), '[]'::jsonb) AS entries
    FROM user_grants g
    CROSS JOIN LATERAL jsonb_array_elements(g.granted_permission_sets) WITH ORDINALITY AS entry(value, ordinality)
    GROUP BY g.id
) AS converted
WHERE ug.id = converted.id;

DROP VIEW user_grant_included_services;
DROP TABLE permission_set_capabilities;
DROP TABLE capability_service_scopes;
DROP TABLE capabilities;
DROP TABLE capability_groups;
