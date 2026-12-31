package store

import "strings"

const Schema = 36

const assistFixSchema = "\nALTER TABLE assist_cycles ADD COLUMN fix_sha TEXT CHECK(length(fix_sha) IN (40,64) AND fix_sha NOT GLOB '*[^0-9a-f]*');\n"

// Schemas 22 and 23 share this layout; their issue records differ.
const baseline22 = `
CREATE TABLE assist_cycles (
  run_id TEXT NOT NULL REFERENCES runs(id),
  seq INTEGER NOT NULL CHECK(seq>0),
  step TEXT NOT NULL CHECK(length(step) BETWEEN 0 AND 4096),
  actor TEXT NOT NULL CHECK(length(actor) BETWEEN 0 AND 1024),
  native_uid TEXT NOT NULL CHECK(length(native_uid) BETWEEN 1 AND 253),
  node_id TEXT NOT NULL CHECK(length(node_id) BETWEEN 1 AND 1024),
  pod_uid TEXT NOT NULL CHECK(length(pod_uid) BETWEEN 1 AND 253),
  hold_generation INTEGER NOT NULL CHECK(hold_generation>0),
  started_at TEXT NOT NULL,
  finished_at TEXT,
  outcome TEXT NOT NULL CHECK(outcome IN ('open','passed','failed','abandoned','expired','canceled','lost','unknown')),
  exit_code INTEGER CHECK(exit_code BETWEEN 0 AND 255),
  cause TEXT NOT NULL DEFAULT '' CHECK(cause IN ('','exec_failed','exec_timeout','dispatch_unknown','generation_advanced','patch_blocked','source_unavailable')),
  before_digest TEXT NOT NULL DEFAULT '' CHECK(length(before_digest) IN (0,64) AND before_digest NOT GLOB '*[^0-9a-f]*'),
  after_digest TEXT NOT NULL DEFAULT '' CHECK(length(after_digest) IN (0,64) AND after_digest NOT GLOB '*[^0-9a-f]*'),
  patch_digest TEXT NOT NULL DEFAULT '' CHECK(length(patch_digest) IN (0,64) AND patch_digest NOT GLOB '*[^0-9a-f]*'),
  patch_size INTEGER NOT NULL DEFAULT 0 CHECK(patch_size BETWEEN 0 AND 4194304),
  patch_files TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(patch_files) AND json_type(patch_files)='array' AND json_array_length(patch_files)<=256 AND length(patch_files)<=1050624),
  patch_state TEXT NOT NULL DEFAULT 'none' CHECK(patch_state IN ('none','sealed','blocked')),
  PRIMARY KEY(run_id,seq),
  UNIQUE(run_id,node_id,pod_uid,hold_generation),
  CHECK(patch_state!='sealed' OR length(patch_digest)=64),
  CHECK((outcome='open' AND finished_at IS NULL) OR (outcome!='open' AND finished_at IS NOT NULL))
);
CREATE TABLE audit(
  id INTEGER PRIMARY KEY,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  resource_type TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  details TEXT NOT NULL,
  created_at TEXT NOT NULL,
  previous TEXT NOT NULL,
  hash TEXT NOT NULL
);
CREATE TABLE audit_head(
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  id INTEGER NOT NULL,
  hash TEXT NOT NULL
);
CREATE TABLE authority_grants(
 kind TEXT NOT NULL,
 repo_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
 file TEXT NOT NULL,
 step TEXT NOT NULL,
 path TEXT NOT NULL,
 tier TEXT NOT NULL,
 value TEXT NOT NULL,
 PRIMARY KEY(kind,repo_id,file,step,path,tier)
);
CREATE TABLE authority_revision(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 revision INTEGER NOT NULL
);
CREATE TABLE capabilities(
  repo_id INTEGER PRIMARY KEY REFERENCES repositories(id) ON DELETE CASCADE,
  value TEXT NOT NULL, revoked INTEGER NOT NULL
);
CREATE TABLE child_proofs(
  run_id TEXT PRIMARY KEY REFERENCES runs(id), value TEXT NOT NULL
);
CREATE TABLE ci_projection(
  repo TEXT NOT NULL,
  ref TEXT NOT NULL,
  sequence INTEGER NOT NULL,
  run_id TEXT NOT NULL REFERENCES runs(id),
  PRIMARY KEY(repo,ref)
);
CREATE TABLE credentials(
  digest TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL REFERENCES keys(fingerprint),
  expires TEXT NOT NULL,
  revoked INTEGER NOT NULL DEFAULT 0,
  last_used TEXT
);
CREATE TABLE event_pruned(
 repo TEXT NOT NULL,
 kind TEXT NOT NULL,
 through INTEGER NOT NULL,
 PRIMARY KEY(repo,kind)
);
CREATE TABLE events(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  repo TEXT NOT NULL,
  kind TEXT NOT NULL,
  dedupe TEXT NOT NULL UNIQUE,
  at TEXT NOT NULL,
  value TEXT NOT NULL
);
CREATE TABLE install_admin(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1),
 fingerprint TEXT NOT NULL REFERENCES keys(fingerprint),
 spki TEXT NOT NULL
);
CREATE TABLE invitations(
  id TEXT PRIMARY KEY,
  digest TEXT NOT NULL UNIQUE,
  value TEXT NOT NULL,
  consumed INTEGER NOT NULL DEFAULT 0,
  reservation TEXT NOT NULL DEFAULT '',
  reserved_until TEXT NOT NULL DEFAULT ''
);
CREATE TABLE issue_leases (
 issue_id INTEGER PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE,
 value TEXT NOT NULL,
 released INTEGER NOT NULL,
 observed INTEGER NOT NULL,
 agent TEXT GENERATED ALWAYS AS (json_extract(value,'$.agent')) VIRTUAL,
 host TEXT GENERATED ALWAYS AS (coalesce(json_extract(value,'$.host'),'')) VIRTUAL
);
CREATE TABLE issue_sessions (
 id TEXT PRIMARY KEY,
 value TEXT NOT NULL
);
CREATE TABLE issue_work_receipts(
  run_id TEXT PRIMARY KEY REFERENCES runs(id),
  issue_id INTEGER REFERENCES issues(id),
  sequence INTEGER NOT NULL,
  verdict TEXT NOT NULL
);
CREATE TABLE issues(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  revision INTEGER NOT NULL,
  upstream TEXT NOT NULL,
  repo TEXT NOT NULL,
  state TEXT NOT NULL,
  value TEXT NOT NULL
);
CREATE TABLE keys(
  fingerprint TEXT PRIMARY KEY,
  identity TEXT NOT NULL,
  admin INTEGER NOT NULL,
  scope TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('operator','installer','agent')),
  park_on_push INTEGER NOT NULL,
  revoked INTEGER NOT NULL DEFAULT 0,
  revoked_at TEXT,
  expires_at TEXT,
  CHECK(park_on_push=(kind='agent'))
);
CREATE TABLE native_steps(
 run_id TEXT PRIMARY KEY REFERENCES runs(id),
 value TEXT NOT NULL
) STRICT;
CREATE TABLE native_timing(
 run_id TEXT NOT NULL REFERENCES runs(id),
 kind TEXT NOT NULL CHECK(kind IN ('workflow','step','detail')),
 path TEXT NOT NULL,
 value TEXT NOT NULL,
 PRIMARY KEY(run_id,kind,path)
) WITHOUT ROWID;
CREATE TABLE nodes(
  run_id TEXT NOT NULL REFERENCES runs(id),
  node_id TEXT NOT NULL,
  path TEXT NOT NULL,
  credential INTEGER NOT NULL,
  value TEXT NOT NULL,
  sequence INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(run_id,node_id)
);
CREATE TABLE obligations(
  run_id TEXT NOT NULL REFERENCES runs(id),
  kind TEXT NOT NULL,
  revision INTEGER NOT NULL,
  value TEXT NOT NULL,
  actor TEXT NOT NULL,
  PRIMARY KEY(run_id,kind)
);
CREATE TABLE observations(
 id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 status TEXT NOT NULL,
 deadline TEXT NOT NULL,
 expires TEXT NOT NULL,
 revision INTEGER NOT NULL,
 value TEXT NOT NULL
);
CREATE TABLE payloads(
 digest TEXT PRIMARY KEY,
 value BLOB NOT NULL
) WITHOUT ROWID;
CREATE TABLE pins(
  spki TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL REFERENCES keys(fingerprint)
);
CREATE TABLE promotions(
 id TEXT PRIMARY KEY,
 repo_id INTEGER NOT NULL REFERENCES repositories(id),
 run_id TEXT REFERENCES runs(id),
 revision INTEGER NOT NULL,
 status TEXT NOT NULL,
 caller TEXT NOT NULL,
 value TEXT NOT NULL
);
CREATE TABLE protocol(
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  schema_number INTEGER NOT NULL,
  identity TEXT NOT NULL,
  domain TEXT NOT NULL
);
CREATE TABLE publications(
  id TEXT PRIMARY KEY,
  repo_id INTEGER NOT NULL REFERENCES repositories(id),
  run_id TEXT REFERENCES runs(id),
  status TEXT NOT NULL,
  value TEXT NOT NULL,
  UNIQUE(run_id,id)
);
CREATE TABLE purge(
  run_id TEXT PRIMARY KEY REFERENCES runs(id),
  receipt TEXT NOT NULL,
  completed INTEGER NOT NULL DEFAULT 0
, version INTEGER NOT NULL DEFAULT 0, snapshot TEXT NOT NULL DEFAULT '', begun_at TEXT NOT NULL DEFAULT '', completed_at TEXT NOT NULL DEFAULT '');
CREATE TABLE pvc_owners(
  claim TEXT PRIMARY KEY,
  repo_id INTEGER NOT NULL REFERENCES repositories(id), tier TEXT NOT NULL
);
CREATE TABLE receive_heads(
 repo_id INTEGER NOT NULL REFERENCES repositories(id),
 ref TEXT NOT NULL,
 object_sha TEXT NOT NULL,
 heads BLOB NOT NULL,
 deleted INTEGER NOT NULL CHECK(deleted IN (0,1)),
 PRIMARY KEY(repo_id,ref)
);
CREATE TABLE receive_runs(
 receive_id TEXT NOT NULL REFERENCES receives(id),
 position INTEGER NOT NULL,
 run_id TEXT NOT NULL UNIQUE REFERENCES runs(id),
 PRIMARY KEY(receive_id,position)
);
CREATE TABLE receives(
 id TEXT PRIMARY KEY,
 repo_id INTEGER NOT NULL REFERENCES repositories(id),
 binding BLOB NOT NULL
);
CREATE TABLE repositories(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  upstream TEXT NOT NULL REFERENCES upstreams(name),
  name TEXT NOT NULL,
  canonical TEXT NOT NULL UNIQUE,
  archived INTEGER NOT NULL DEFAULT 0, ssh_key_fingerprint TEXT NOT NULL DEFAULT '',
  UNIQUE(upstream,name)
);
CREATE TABLE runs(
  sequence INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE,
  repo_id INTEGER NOT NULL REFERENCES repositories(id),
  ref TEXT NOT NULL,
  status TEXT NOT NULL,
  release INTEGER NOT NULL,
  origin TEXT NOT NULL,
  summary TEXT NOT NULL,
  admission BLOB,
  findings TEXT NOT NULL DEFAULT '[]',
  revision INTEGER NOT NULL DEFAULT 1,
  evidence_complete INTEGER NOT NULL DEFAULT 0,
  evidence_sequence INTEGER NOT NULL DEFAULT 0,
  evidence_expected INTEGER NOT NULL DEFAULT 0,
  evidence_received INTEGER NOT NULL DEFAULT 0,
  step_count INTEGER NOT NULL,
  steps_planned_exact INTEGER NOT NULL,
  steps_pending INTEGER NOT NULL,
  steps_queued INTEGER NOT NULL DEFAULT 0,
  steps_running INTEGER NOT NULL DEFAULT 0,
  steps_passed INTEGER NOT NULL DEFAULT 0,
  steps_failed INTEGER NOT NULL DEFAULT 0,
  steps_skipped INTEGER NOT NULL DEFAULT 0,
  steps_unknown INTEGER NOT NULL DEFAULT 0
, archive_generation INTEGER NOT NULL DEFAULT 0, archive_handoff TEXT NOT NULL DEFAULT '', archive_unknown INTEGER NOT NULL DEFAULT 0, archive_trimmed INTEGER NOT NULL DEFAULT 0 CHECK(archive_trimmed IN (0,1)));
CREATE TABLE schedule_admissions(
  rank INTEGER NOT NULL DEFAULT 0,
  repo_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE, entry TEXT NOT NULL,
  digest TEXT PRIMARY KEY, value BLOB NOT NULL
);
CREATE TABLE schedule_pauses(
  repo_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
  entry TEXT NOT NULL, paused INTEGER NOT NULL,
  PRIMARY KEY(repo_id,entry)
);
CREATE TABLE secret_grants(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  repo_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
  file TEXT NOT NULL, step TEXT NOT NULL, path TEXT NOT NULL, audience TEXT NOT NULL,
  revoked INTEGER NOT NULL,
  UNIQUE(repo_id,file,step,path,audience)
);
CREATE TABLE upstreams(
  name TEXT PRIMARY KEY,
  org TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL,
  base_url TEXT NOT NULL,
  key_name TEXT NOT NULL,
  removed INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX assist_audit_cycle ON audit(resource_id,json_extract(details,'$.NodeID'),
 json_extract(details,'$.PodUID'),json_extract(details,'$.Cycle.Generation'),
 json_extract(details,'$.Cycle.NativeUID'),id) WHERE resource_type='run' AND action='run.assist';
CREATE INDEX assist_audit_failure ON audit(resource_id,json_extract(details,'$.NodeID'),
 json_extract(details,'$.PodUID'),json_extract(details,'$.Cycle.Generation'),
 json_extract(details,'$.Cycle.NativeUID'),id) WHERE resource_type='run' AND action='run.assist'
 AND json_extract(details,'$.Cycle.Operation')='resume' AND json_extract(details,'$.FailedExit') IS NOT NULL;
CREATE UNIQUE INDEX assist_open_node ON assist_cycles(run_id,node_id) WHERE outcome='open';
CREATE INDEX assist_refusal_time ON audit(resource_id,created_at)
 WHERE resource_type='run' AND action='run.assist' AND json_extract(details,'$.RefusalReason') IS NOT NULL;
CREATE INDEX assist_stats_window ON runs(julianday(coalesce(json_extract(summary,'$.started_at'),json_extract(summary,'$.created_at'))),sequence);
CREATE INDEX event_kind_id ON events(kind,id);
CREATE INDEX event_ordinary_age ON events(at,id) WHERE kind<>'run.updated';
CREATE INDEX event_pruned_head ON event_pruned(through);
CREATE INDEX event_retention ON events(kind,at,id);
CREATE INDEX event_run ON events(json_extract(value,'$.run_id'),id);
CREATE INDEX event_scope ON events(repo,id);
CREATE INDEX issue_lease_observation ON issue_leases(issue_id) WHERE observed=1;
CREATE INDEX issue_lease_session ON issue_leases(agent,host) WHERE released=0 AND observed=1;
CREATE INDEX issue_scope ON issues(upstream,state,id DESC);
CREATE INDEX node_path ON nodes(run_id,path);
CREATE INDEX obligation_active ON obligations(run_id) WHERE value<>'';
CREATE INDEX observation_expiry ON observations(expires);
CREATE INDEX observation_owner ON observations(owner,status,deadline);
CREATE UNIQUE INDEX promotion_child_run ON promotions(run_id)
WHERE run_id IS NOT NULL AND run_id<>json_extract(value,'$.source_run_id');
CREATE INDEX publication_status ON publications(status,run_id);
CREATE UNIQUE INDEX released_tag ON publications(repo_id,json_extract(value,'$.release.tag'))
WHERE status='delivered' AND json_extract(value,'$.release') IS NOT NULL;
CREATE INDEX run_actor ON runs(json_extract(origin,'$.actor'),sequence DESC);
CREATE INDEX run_commit ON runs(json_extract(summary,'$.commit_sha'),repo_id,sequence DESC);
CREATE INDEX run_history ON runs(repo_id,sequence DESC);
CREATE INDEX run_hold_candidates ON runs(CASE WHEN status IN ('queued','running') THEN NULL ELSE rtrim(json_extract(summary,'$.finished_at'),'Z') END,sequence);
CREATE INDEX run_object ON runs(json_extract(summary,'$.object_sha'),repo_id,sequence DESC);
CREATE INDEX run_ref ON runs(repo_id,ref,sequence DESC);
CREATE INDEX run_repo_status ON runs(repo_id,status,sequence DESC);
CREATE INDEX run_status ON runs(status,sequence DESC);
CREATE INDEX run_trigger ON runs(json_extract(origin,'$.trigger'),sequence DESC);
CREATE INDEX run_unbound ON runs(sequence DESC) WHERE status IN ('queued','running') AND admission IS NOT NULL
AND json_extract(origin,'$.workflow_uid')='';
CREATE INDEX schedule_admission_entry ON schedule_admissions(repo_id,entry,rank DESC);
CREATE UNIQUE INDEX workflow_identity ON runs(json_extract(origin,'$.workflow_uid')) WHERE json_extract(origin,
'$.workflow_uid')<>'';
CREATE TRIGGER assist_cycle_terminal BEFORE UPDATE ON assist_cycles WHEN OLD.outcome!='open'
BEGIN SELECT RAISE(ABORT,'closed assist cycle'); END;
CREATE TRIGGER audit_immutable BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT,'immutable audit'); END;
CREATE TRIGGER audit_retained BEFORE DELETE ON audit BEGIN SELECT RAISE(ABORT,'retained audit'); END;
CREATE TRIGGER payload_immutable BEFORE UPDATE ON payloads BEGIN SELECT RAISE(ABORT,'immutable payload'); END;
CREATE TRIGGER payload_retained BEFORE DELETE ON payloads BEGIN SELECT RAISE(ABORT,'retained payload'); END;
CREATE TRIGGER protocol_immutable BEFORE UPDATE ON protocol BEGIN SELECT RAISE(ABORT,'immutable protocol');
END;
CREATE TRIGGER protocol_retained BEFORE DELETE ON protocol BEGIN SELECT RAISE(ABORT,'retained protocol'); END;
CREATE TRIGGER upstream_domain BEFORE INSERT ON upstreams
WHEN EXISTS(SELECT 1 FROM upstreams WHERE name=NEW.org OR org=NEW.name)
BEGIN SELECT RAISE(ABORT,'upstream trust domain collision'); END;
`

const baseline23 = baseline22

const issuePriorityColumn = "priority TEXT NOT NULL DEFAULT 'medium' CHECK(priority IN ('high','medium','low'))"

//nolint:gochecknoglobals // Compose numbered layouts once without embedding complete copies of their shared prefix.
var (
	baseline24 = strings.Join([]string{baseline23, "\nALTER TABLE issues ADD COLUMN " + issuePriorityColumn + ";\n"}, "")
	baseline25 = baseline24 + holdExpiryCauseMigration
	baseline26 = baseline25 + observationAccountingSchema
	baseline27 = baseline26 + certificateRecordSchema
	baseline28 = baseline27 + milestoneMembershipSchema
	baseline29 = baseline28
	baseline30 = baseline29 + payloadListRefsSchema + observationAccountingRemoval
	baseline31 = baseline30 + agentLeaseSchema
	baseline32 = baseline30 + scopedAgentLeaseSchema
	baseline33 = baseline32 + assistFixSchema
	baseline34 = baseline33 + issueBacklogSchema + runIssueSchema + publicationBranchSchema + runPatchFactsSchema
	baseline35 = baseline34 + proofLogSchema
	baseline   = baseline35 + reviewSchema
)
