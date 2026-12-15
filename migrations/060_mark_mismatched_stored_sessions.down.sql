-- Intentional no-op: keep client_id_invalidated_at intact so rollback stays fail-closed
-- until migration 059 DOWN deletes the invalidated sessions.
-- Re-applying 060 UP is idempotent.
SELECT 1;
