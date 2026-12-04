DO $$
DECLARE
    violations INTEGER;
BEGIN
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
        RAISE EXCEPTION 'migration 057 down refused: % grant capability reference(s) name a capability missing from their permission set', violations;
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
