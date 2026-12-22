package store

// Empty or unreadable historical admissions have no advice facts.
const runAdviceBody = `CASE WHEN length(runs.admission)>0 AND json_valid(runs.admission) THEN runs.admission END`

// Keep failed-step identity, repair refusal and executable root name for history readers.
// Assisted detail reads additionally need the complete plan, never the Workflow body.
const runAdviceAdmission = `json_object('plan',json_object('entries',json(coalesce(
 (SELECT json_group_array(json_object('plan_path',json_extract(value,'$.plan_path'),
 'name',json_extract(value,'$.name'),'hold_refusal',json_extract(value,'$.hold_refusal'))) FROM json_each(` + runAdviceEntries + `)
 WHERE ` + runAdvicePathMatch + `),'[]'))))`

const runAdvicePathMatch = `json_extract(value,'$.plan_path')=json_extract(runs.summary,'$.failure.failed_step')
 OR json_extract(value,'$.plan_path')=''`

const runAdviceEntries = `CASE WHEN json_type(` + runAdviceBody + `,'$.plan.entries')='array'
 THEN json_extract(` + runAdviceBody + `,'$.plan.entries') END`

// All admission export readers use SQLite's same array and duplicate-key rules.
const runAdviceBindings = `CASE WHEN json_type(` + runAdviceBody + `,'$.source_bindings')='array'
 THEN json_extract(` + runAdviceBody + `,'$.source_bindings') END`

// Keep the binary representation for JSONB. Historical JSON text BLOBs
// use the same path and duplicate-key rules as TEXT and JSON5.
const runExportJSON = `CASE WHEN json_valid(payloads.value,4) THEN payloads.value ELSE CAST(payloads.value AS TEXT) END`

const runExportDefaultRef = `json_extract(` + runExportJSON + `,'$.default_branch.ref')`

const runBindingExportDigest = `json_extract(binding.value,'$.export."$payload"')`

const runMainExportFilter = ` WHERE json_extract(binding.value,'$.descriptor.kind')='main' LIMIT 1`

const runMainExportSource = ` FROM json_each(` + runAdviceBindings + `) AS binding JOIN payloads
 ON payloads.digest=` + runBindingExportDigest + runMainExportFilter

const runDefaultBranch = `coalesce((SELECT ` + runExportDefaultRef + runMainExportSource + `),'')`

// Compact refs preserve the payload reader's SQL types and exceptional fallback.
const runListExportDefaultRef = `CASE WHEN facts.default_ref IS NULL THEN
 (SELECT ` + runExportDefaultRef + ` FROM payloads WHERE payloads.digest=facts.digest)
 ELSE json_extract(facts.default_ref,'$[0]') END`

// Branch panels need only the compact immutable default ref, with the same
// historical fallback used by retained export facts.
const runRepositoryDefaultBranch = `coalesce((SELECT ` + runListExportDefaultRef + `
 FROM json_each(` + runAdviceBindings + `) AS binding JOIN payload_list_refs AS facts
 ON facts.digest=` + runBindingExportDigest + runMainExportFilter + `),'')`
