SET LOCAL statement_timeout = '1s';

DO $migration$
BEGIN
    LOCK TABLE capability_groups, capabilities IN ACCESS EXCLUSIVE MODE NOWAIT;

    ALTER TABLE capabilities
        DROP CONSTRAINT chk_capabilities_annotations_object,
        DROP CONSTRAINT chk_capabilities_labels_object,
        DROP COLUMN annotations,
        DROP COLUMN labels;

    ALTER TABLE capability_groups
        DROP CONSTRAINT chk_capability_groups_annotations_object,
        DROP CONSTRAINT chk_capability_groups_labels_object,
        DROP COLUMN annotations,
        DROP COLUMN labels;
END
$migration$;
