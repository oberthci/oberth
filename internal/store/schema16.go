package store

// Failure reads seek past checkpoints and resumes that did not record an exit.
const assistFailureIndex = `
CREATE INDEX assist_audit_failure ON audit(resource_id,json_extract(details,'$.NodeID'),
 json_extract(details,'$.PodUID'),json_extract(details,'$.Cycle.Generation'),
 json_extract(details,'$.Cycle.NativeUID'),id) WHERE resource_type='run' AND action='run.assist'
 AND json_extract(details,'$.Cycle.Operation')='resume' AND json_extract(details,'$.FailedExit') IS NOT NULL;
`
