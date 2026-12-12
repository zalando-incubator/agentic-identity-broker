SET LOCAL statement_timeout = '1s';

DO $migration$
BEGIN
    LOCK TABLE capability_groups, capabilities IN ACCESS EXCLUSIVE MODE NOWAIT;

    ALTER TABLE capability_groups
        ADD COLUMN labels JSONB NOT NULL DEFAULT '{}',
        ADD COLUMN annotations JSONB NOT NULL DEFAULT '{}',
        ADD CONSTRAINT chk_capability_groups_labels_object CHECK (jsonb_typeof(labels) = 'object'),
        ADD CONSTRAINT chk_capability_groups_annotations_object CHECK (jsonb_typeof(annotations) = 'object');

    ALTER TABLE capabilities
        ADD COLUMN labels JSONB NOT NULL DEFAULT '{}',
        ADD COLUMN annotations JSONB NOT NULL DEFAULT '{}',
        ADD CONSTRAINT chk_capabilities_labels_object CHECK (jsonb_typeof(labels) = 'object'),
        ADD CONSTRAINT chk_capabilities_annotations_object CHECK (jsonb_typeof(annotations) = 'object');
END
$migration$;
