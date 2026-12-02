package store

// The partial index bounds both exact-cycle banner reads and migration grouping.
const assistAuditIndex = `
CREATE INDEX assist_audit_cycle ON audit(resource_id,json_extract(details,'$.NodeID'),
 json_extract(details,'$.PodUID'),json_extract(details,'$.Cycle.Generation'),
 json_extract(details,'$.Cycle.NativeUID'),id) WHERE resource_type='run' AND action='run.assist';
`

const retentionAuditMigration = `
ALTER TABLE runs ADD COLUMN archive_trimmed INTEGER NOT NULL DEFAULT 0 CHECK(archive_trimmed IN (0,1));
` + assistAuditIndex
