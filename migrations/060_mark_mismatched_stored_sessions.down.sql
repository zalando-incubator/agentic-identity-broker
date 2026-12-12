-- Intentional no-op: keep client_id_invalidated_at intact so rollback stays fail-closed
-- until migration 059 DOWN folds invalidations into refresh_token_expires_at.
-- Re-applying 060 UP is idempotent.
SELECT 1;
