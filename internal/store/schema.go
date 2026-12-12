package store

const Schema = 23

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

const baseline14 = baseline13 + nativeTimingSchema

const repositorySSHKeyMigration = `ALTER TABLE repositories ADD COLUMN ssh_key_fingerprint TEXT NOT NULL DEFAULT '';`

const baseline15 = baseline14 + repositorySSHKeyMigration

const baseline16 = baseline15 + assistFailureIndex

const baseline17 = baseline16 + assistStatsIndexes

const baseline18 = baseline17 + payloadSchema

const issueLeaseSchema = `CREATE TABLE issue_leases (
 issue_id INTEGER PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE,
 value TEXT NOT NULL,
 released INTEGER NOT NULL,
 observed INTEGER NOT NULL,
 agent TEXT GENERATED ALWAYS AS (json_extract(value,'$.agent')) VIRTUAL,
 host TEXT GENERATED ALWAYS AS (coalesce(json_extract(value,'$.host'),'')) VIRTUAL
);
CREATE INDEX issue_lease_observation ON issue_leases(issue_id) WHERE observed=1;
CREATE INDEX issue_lease_session ON issue_leases(agent,host) WHERE released=0 AND observed=1;
`

const baseline19 = baseline18 + issueLeaseSchema

const issueSessionSchema = `CREATE TABLE issue_sessions (
 id TEXT PRIMARY KEY,
 value TEXT NOT NULL
);`

const baseline20 = baseline19 + issueSessionSchema

const baseline21 = baseline20 + receivedHeadSchema

const baseline22 = baseline21 + holdCandidateIndex

const baseline = baseline22
