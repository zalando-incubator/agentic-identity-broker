-- Durable deployment-time invalidation (FR-010): a stored-service session whose established
-- client ID already differs from the stored one stays invalidated even if the client ID later
-- changes to that value. No client ID is inferred for sessions without one (DB-002).
UPDATE user_sessions s
SET client_id_invalidated_at = now()
FROM thirdparty_oauth2_services svc
WHERE svc.id = s.service_id
  AND svc.credential_source = 'stored'
  AND s.upstream_client_id IS NOT NULL
  AND svc.client_id IS DISTINCT FROM s.upstream_client_id
  AND s.client_id_invalidated_at IS NULL;
