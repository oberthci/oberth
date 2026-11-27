package store

const Schema = 14

const archiveMigration = `
ALTER TABLE runs ADD COLUMN archive_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runs ADD COLUMN archive_handoff TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN archive_unknown INTEGER NOT NULL DEFAULT 0;
ALTER TABLE purge ADD COLUMN version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE purge ADD COLUMN snapshot TEXT NOT NULL DEFAULT '';
ALTER TABLE purge ADD COLUMN begun_at TEXT NOT NULL DEFAULT '';
ALTER TABLE purge ADD COLUMN completed_at TEXT NOT NULL DEFAULT '';
`

const baseline7 = baseline6 + observationSchema

const baseline8 = baseline7 + archiveMigration

const baseline9 = baseline8 + assistMigration

const baseline10 = baseline8 + rootAssistMigration

const baseline11 = baseline8 + pickupAssistMigration

const baseline12 = baseline11 + retentionAuditMigration

const baseline13 = baseline12

const baseline = baseline13 + nativeTimingSchema
