-- Migration 059: store each agent's Consent Granularity. Existing agents get the value
-- agents.DeriveConsentGranularity derives: capabilities when any permission-set entry lists
-- capabilities, otherwise services.
ALTER TABLE agents ADD COLUMN consent_granularity TEXT;

UPDATE agents
SET consent_granularity = CASE
    WHEN EXISTS (SELECT 1
                 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(permission_sets) = 'array' THEN permission_sets ELSE '[]'::jsonb END) AS entry
                 WHERE jsonb_typeof(entry -> 'capabilities') = 'array'
                   AND jsonb_array_length(entry -> 'capabilities') > 0)
    THEN 'capabilities'
    ELSE 'services'
END;

ALTER TABLE agents
    ALTER COLUMN consent_granularity SET NOT NULL,
    ADD CONSTRAINT agents_consent_granularity_check
        CHECK (consent_granularity IN ('services', 'capabilities'));
