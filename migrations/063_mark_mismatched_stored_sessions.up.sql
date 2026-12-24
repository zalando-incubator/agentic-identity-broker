-- Durable deployment-time invalidation (FR-010). A stored-service session is marked when its
-- established client ID already differs from the stored one, so it stays invalidated even if the
-- client ID later changes to that value. A session without an established client ID is marked when
-- its service was transitioned from file-based credentials, because its tokens may come from the
-- previous file client ID. No client ID is inferred for any session (DB-002).
UPDATE user_sessions s
SET client_id_invalidated_at = now()
FROM thirdparty_oauth2_services svc
WHERE svc.id = s.service_id
  AND svc.credential_source = 'stored'
  AND (
    (s.upstream_client_id IS NOT NULL AND svc.client_id IS DISTINCT FROM s.upstream_client_id)
    OR (s.upstream_client_id IS NULL AND svc.credential_source_transitioned))
  AND s.client_id_invalidated_at IS NULL;
