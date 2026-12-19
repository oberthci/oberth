package store

// Empty or unreadable historical admissions have no advice facts.
const runAdviceBody = `CASE WHEN length(runs.admission)>0 AND json_valid(runs.admission) THEN runs.admission END`

// Keep the failed-step identity and executable root name for history readers.
// Assisted detail reads additionally need the complete plan, never the Workflow body.
const runAdviceAdmission = `json_object('plan',json_object('entries',json(coalesce(
 (SELECT json_group_array(json_object('plan_path',json_extract(value,'$.plan_path'),
 'name',json_extract(value,'$.name'))) FROM json_each(CASE WHEN json_type(` + runAdviceBody + `,'$.plan.entries')='array'
 THEN json_extract(` + runAdviceBody + `,'$.plan.entries') END)
 WHERE json_extract(value,'$.plan_path')=json_extract(runs.summary,'$.failure.failed_step')
 OR json_extract(value,'$.plan_path')=''),'[]'))))`

// All admission export readers use SQLite's same array and duplicate-key rules.
const runAdviceBindings = `CASE WHEN json_type(` + runAdviceBody + `,'$.source_bindings')='array'
 THEN json_extract(` + runAdviceBody + `,'$.source_bindings') END`

// The frozen default head lives in a shared export payload. Extract just its
// ref in the selected row's query; advice does not load or authorize a checkout.
// SQLite reuses parsed JSON text across rows. The json_valid flag 4 identifies
// JSONB, which keeps its binary representation.
const runExportDefaultRef = `json_extract(
 CASE WHEN json_valid(payloads.value,4) THEN payloads.value ELSE CAST(payloads.value AS TEXT) END,'$.default_branch.ref')`

const runMainExportSource = ` FROM json_each(` + runAdviceBindings + `) AS binding JOIN payloads
 ON payloads.digest=json_extract(binding.value,'$.export."$payload"')
 WHERE json_extract(binding.value,'$.descriptor.kind')='main' LIMIT 1`

const runDefaultBranch = `coalesce((SELECT ` + runExportDefaultRef + runMainExportSource + `),'')`
