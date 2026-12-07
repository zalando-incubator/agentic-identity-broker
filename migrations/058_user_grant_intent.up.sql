-- Migration 058: resolve grant intents in user_grant_included_services.
-- A granted_permission_sets element with an "intent" lists no capability IDs. "full" means the
-- agent's Offered Capabilities of the set; "read_only" means those classified read-only. Both
-- resolve at read time (servicescope.ResolveGrant). No grant data is rewritten.
DROP VIEW user_grant_included_services;

CREATE VIEW user_grant_included_services (grant_id, permission_set_id, service_id) AS
    SELECT DISTINCT ug.id, (entry ->> 'permission_set_id')::uuid, css.service_id
    FROM user_grants ug
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(entry -> 'granted_capability_ids') AS cap(capability_id)
    JOIN capability_service_scopes css ON css.capability_id = cap.capability_id::uuid
    WHERE entry ->> 'intent' IS NULL
  UNION
    SELECT ug.id, psc.permission_set_id, css.service_id
    FROM user_grants ug
    JOIN agents a ON a.id = ug.agent_id
    CROSS JOIN LATERAL jsonb_array_elements(ug.granted_permission_sets) AS entry
    CROSS JOIN LATERAL (
        SELECT agent_entry
        FROM jsonb_array_elements(COALESCE(a.permission_sets, '[]'::jsonb)) AS agent_entry
        WHERE agent_entry ->> 'permission_set_id' = entry ->> 'permission_set_id'
        LIMIT 1
    ) AS declared
    JOIN permission_set_capabilities psc
      ON psc.permission_set_id = (entry ->> 'permission_set_id')::uuid
     AND (jsonb_typeof(declared.agent_entry -> 'capabilities') IS DISTINCT FROM 'array'
          OR EXISTS (SELECT 1
                     FROM jsonb_array_elements(declared.agent_entry -> 'capabilities') AS listed
                     WHERE (listed ->> 'capability_id')::uuid = psc.capability_id))
    JOIN capabilities c ON c.id = psc.capability_id
    JOIN capability_service_scopes css ON css.capability_id = psc.capability_id
    WHERE (entry ->> 'intent' = 'full' OR (entry ->> 'intent' = 'read_only' AND c.read_only))
      AND NOT EXISTS (
          SELECT 1
          FROM capability_service_scopes outside
          WHERE outside.capability_id = psc.capability_id
            AND jsonb_typeof(a.service_requirements) = 'array'
            AND jsonb_array_length(a.service_requirements) > 0
            AND NOT EXISTS (SELECT 1
                            FROM jsonb_array_elements(a.service_requirements) AS requirement
                            WHERE (requirement ->> 'service_id')::uuid = outside.service_id));
