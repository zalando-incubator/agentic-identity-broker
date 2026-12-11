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
        SELECT 1
        FROM permission_set_capabilities psc
        JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
        WHERE psc.permission_set_id = (entry ->> 'permission_set_id')::uuid
          AND css.service_id = included.service_id::uuid
          AND NOT EXISTS (
              SELECT 1 FROM capability_service_scopes needed
              WHERE needed.capability_id = psc.capability_id
                AND NOT (coalesce(entry -> 'included_service_ids', '[]'::jsonb) ? needed.service_id::text)
          )
    );
    IF unmapped > 0 THEN
        RAISE EXCEPTION 'migration 057 aborted: % grant service reference(s) name a service that no capability of their permission set grants with the included services; revoke those grants before upgrading', unmapped;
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
                       SELECT coalesce(jsonb_agg(to_jsonb(psc.capability_id::text) ORDER BY (
                           SELECT min(included.ordinality)
                           FROM jsonb_array_elements_text(coalesce(entry.value -> 'included_service_ids', '[]'::jsonb)) WITH ORDINALITY AS included(service_id, ordinality)
                           JOIN capability_service_scopes needed
                             ON needed.capability_id = psc.capability_id AND needed.service_id = included.service_id::uuid
                       ), psc.position), '[]'::jsonb)
                       FROM permission_set_capabilities psc
                       WHERE psc.permission_set_id = (entry.value ->> 'permission_set_id')::uuid
                         AND EXISTS (
                             SELECT 1 FROM capability_service_scopes needed
                             WHERE needed.capability_id = psc.capability_id
                         )
                         AND NOT EXISTS (
                             SELECT 1 FROM capability_service_scopes needed
                             WHERE needed.capability_id = psc.capability_id
                               AND NOT (coalesce(entry.value -> 'included_service_ids', '[]'::jsonb) ? needed.service_id::text)
                         )
                   )
               ) ORDER BY entry.ordinality
           ), '[]'::jsonb) AS entries
    FROM user_grants g
    CROSS JOIN LATERAL jsonb_array_elements(g.granted_permission_sets) WITH ORDINALITY AS entry(value, ordinality)
    GROUP BY g.id
) AS converted
WHERE ug.id = converted.id;

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    SELECT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid;
