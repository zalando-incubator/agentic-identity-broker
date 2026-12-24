-- Intentional no-op: keep client_id_invalidated_at intact so rollback stays fail-closed
-- until migration 062 DOWN deletes the invalidated sessions.
-- Re-applying 063 UP is idempotent.
SELECT 1;
