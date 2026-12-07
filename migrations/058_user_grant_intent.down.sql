DO $$
DECLARE
    intent_entries INTEGER;
BEGIN
    SELECT COUNT(*) INTO intent_entries
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    WHERE entry ->> 'intent' IS NOT NULL;
    IF intent_entries > 0 THEN
        RAISE EXCEPTION 'migration 058 down refused: % grant entr(y/ies) hold an intent; revoke those grants or have users approve again before downgrading', intent_entries;
    END IF;
END
$$;

DROP VIEW user_grant_included_services;

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    SELECT DISTINCT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid;
