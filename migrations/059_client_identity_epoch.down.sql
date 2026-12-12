-- Rollback-only fold-in (adrs/20261212-221836-client-id-session-invalidation.md): the previous
-- release treats refresh_token_expires_at as a refresh rejection, releases no token for it, and
-- sends no refresh. Copy every persisted or derived client-ID invalidation into it first.
UPDATE user_sessions s
SET refresh_token_expires_at = COALESCE(s.client_id_invalidated_at, now())
WHERE s.refresh_token_expires_at IS NULL
  AND (
    s.client_id_invalidated_at IS NOT NULL
    OR EXISTS (
      SELECT 1 FROM thirdparty_oauth2_services svc
      WHERE svc.id = s.service_id
        AND (
          (svc.credential_source = 'stored' AND s.upstream_client_id IS NOT NULL
            AND svc.client_id IS DISTINCT FROM s.upstream_client_id)
          OR EXISTS (
            SELECT 1 FROM service_client_identity_changes h
            WHERE h.service_id = s.service_id
              AND h.epoch > COALESCE(s.client_identity_epoch, 0)
              AND h.client_id IS DISTINCT FROM s.upstream_client_id))));

DROP TABLE service_client_identity_changes;

ALTER TABLE user_sessions
    DROP COLUMN client_identity_epoch,
    DROP COLUMN client_id_invalidated_at;

ALTER TABLE thirdparty_oauth2_services
    DROP COLUMN client_identity_epoch;
