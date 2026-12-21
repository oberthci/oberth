package store

// Patch attribution follows the latest matching audit record, falling back to
// the cycle actor. Recompute only the affected run when either fact is written.
const patchApplied = `(patch_state='sealed' OR fix_sha != '')`
const patchActors = `(SELECT json_group_array(DISTINCT coalesce((
 SELECT a.actor FROM audit a INDEXED BY assist_audit_cycle
 WHERE a.resource_type='run' AND a.action='run.assist' AND a.resource_id=c.run_id
   AND json_extract(a.details,'$.NodeID')=c.node_id AND json_extract(a.details,'$.PodUID')=c.pod_uid
   AND json_extract(a.details,'$.Cycle.Generation')=c.hold_generation
   AND json_extract(a.details,'$.Cycle.NativeUID')=c.native_uid
   AND ((c.patch_state='sealed' AND json_extract(a.details,'$.Cycle.Patch.Digest')=c.patch_digest)
     OR (c.fix_sha != '' AND json_extract(a.details,'$.Cycle.FixSHA')=c.fix_sha))
 ORDER BY a.id DESC LIMIT 1),c.actor))
 FROM assist_cycles c WHERE c.run_id=runs.id AND ` + patchApplied + `)`

const runPatchFactsSchema = `
ALTER TABLE runs ADD COLUMN patch_actors TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(patch_actors) AND json_type(patch_actors)='array');
UPDATE runs SET patch_actors=` + patchActors + `;
ALTER TABLE repositories ADD COLUMN run_count INTEGER NOT NULL DEFAULT 0 CHECK(run_count>=0);
UPDATE repositories SET run_count=(SELECT count(*) FROM runs WHERE repo_id=repositories.id);
CREATE TRIGGER run_list_insert AFTER INSERT ON runs
BEGIN UPDATE repositories SET run_count=run_count+1 WHERE id=NEW.repo_id; END;
CREATE TRIGGER run_list_delete AFTER DELETE ON runs
BEGIN UPDATE repositories SET run_count=run_count-1 WHERE id=OLD.repo_id; END;
CREATE TRIGGER run_list_move AFTER UPDATE OF repo_id ON runs WHEN NEW.repo_id!=OLD.repo_id
BEGIN
 UPDATE repositories SET run_count=run_count-1 WHERE id=OLD.repo_id;
 UPDATE repositories SET run_count=run_count+1 WHERE id=NEW.repo_id;
END;
CREATE INDEX run_patch_actors ON runs(repo_id,patch_actors);
CREATE INDEX run_list_agents ON runs(repo_id,json_extract(origin,'$.actor'));
CREATE INDEX run_list_facets ON runs(repo_id,status,
 rtrim(json_extract(summary,'$.finished_at'),'Z'),
 json_extract(origin,'$.actor'),patch_actors,
 rtrim(json_extract(summary,'$.created_at'),'Z'),sequence);
CREATE TRIGGER run_patch_cycle_insert AFTER INSERT ON assist_cycles
WHEN NEW.patch_state='sealed' OR NEW.fix_sha!=''
BEGIN UPDATE runs SET patch_actors=` + patchActors + ` WHERE id=NEW.run_id; END;
CREATE TRIGGER run_patch_cycle_update AFTER UPDATE OF run_id,seq,actor,native_uid,node_id,pod_uid,hold_generation,patch_state,patch_digest,fix_sha ON assist_cycles
WHEN OLD.patch_state='sealed' OR OLD.fix_sha!='' OR NEW.patch_state='sealed' OR NEW.fix_sha!=''
BEGIN UPDATE runs SET patch_actors=` + patchActors + ` WHERE id IN (OLD.run_id,NEW.run_id); END;
CREATE TRIGGER run_patch_cycle_delete AFTER DELETE ON assist_cycles
WHEN OLD.patch_state='sealed' OR OLD.fix_sha!=''
BEGIN UPDATE runs SET patch_actors=` + patchActors + ` WHERE id=OLD.run_id; END;
CREATE TRIGGER run_patch_audit AFTER INSERT ON audit
WHEN NEW.resource_type='run' AND NEW.action='run.assist'
 AND (coalesce(json_extract(NEW.details,'$.Cycle.Patch.Digest'),'')!=''
   OR coalesce(json_extract(NEW.details,'$.Cycle.FixSHA'),'')!='')
 AND EXISTS(SELECT 1 FROM assist_cycles WHERE run_id=NEW.resource_id AND ` + patchApplied + `)
BEGIN UPDATE runs SET patch_actors=` + patchActors + ` WHERE id=NEW.resource_id; END;
`
