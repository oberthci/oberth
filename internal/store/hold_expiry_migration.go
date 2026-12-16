package store

import (
	"context"
	"database/sql"
)

// Schema 25 widens the cause constraint without changing cycle identities or evidence.
const holdExpiryCauseMigration = `
ALTER TABLE assist_cycles RENAME TO assist_cycles24;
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
  cause TEXT NOT NULL DEFAULT '' CHECK(cause IN ('','exec_failed','exec_timeout','dispatch_unknown','generation_advanced','patch_blocked','source_unavailable','native deadline','notice window','assist window','4h hold cap')),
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
INSERT INTO assist_cycles SELECT * FROM assist_cycles24;
DROP TABLE assist_cycles24;
CREATE UNIQUE INDEX assist_open_node ON assist_cycles(run_id,node_id) WHERE outcome='open';
CREATE TRIGGER assist_cycle_terminal BEFORE UPDATE ON assist_cycles WHEN OLD.outcome!='open'
BEGIN SELECT RAISE(ABORT,'closed assist cycle'); END;
`

func migrateHoldExpiryCauses(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, holdExpiryCauseMigration)
	return databaseError(err)
}
