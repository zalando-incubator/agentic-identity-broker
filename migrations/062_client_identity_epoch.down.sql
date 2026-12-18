-- Rollback-only removal (adrs/20261212-221836-client-id-session-invalidation.md): the previous
-- release cannot see a client-ID invalidation. Delete every session with a persisted or derived
-- invalidation, so that no token of a superseded client ID is released or refreshed and
-- refresh_token_expires_at keeps its observed-only meaning. The users connect again.
DELETE FROM user_sessions s
WHERE s.client_id_invalidated_at IS NOT NULL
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
            AND h.client_id IS DISTINCT FROM s.upstream_client_id)));

DROP TABLE service_client_identity_changes;

ALTER TABLE user_sessions
    DROP COLUMN client_identity_epoch,
    DROP COLUMN client_id_invalidated_at;

ALTER TABLE thirdparty_oauth2_services
    DROP COLUMN client_identity_epoch;
