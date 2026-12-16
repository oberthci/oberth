package apicontract

import (
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RunsTools declares the runs service operations.
type RunsTools struct {
	RunNext        Binding[RunNextArgs, RunDecision]             `tool:"run_next" command:"run next" summary:"Decide whether to request a fresh full run." desc:"Collect an unresolved fresh-run decision after a resumed pass. Acceptance submits nothing; explicitly call run_rerun once. Reuse existing consent."`
	RunCancel      Binding[RunCancelArgs, Receipt]               `tool:"run_cancel" access:"push" summary:"Cancel a run." desc:"Cancel the authorized run with an audit reason; retain its finished observer." mutation:"true" check:"run_get"`
	RunCheck       Binding[RunCheckArgs, RunCheckResult]         `tool:"run_check" command:"check" flow:"true" summary:"Check pipeline files before pushing." desc:"Check authored pipeline files before pushing; returns findings without submitting work."`
	RunGet         Binding[RunGetArgs, RunRecord]                `tool:"run_get" access:"push" summary:"Read a run and its admitted logical steps in plan order." desc:"Read run evidence and logical steps in plan order; continue next_step_offset." get:"/api/runs/{run}"`
	RunHoldAbandon Binding[RunHoldAbandonArgs, Receipt]          `tool:"run_hold_abandon" access:"push" command:"run hold release" summary:"Release a held failed step." desc:"Release without rerun; keep finished watch. TTL does not bound cleanup." mutation:"true" check:"run_get"`
	RunHoldClaim   Binding[RunHoldClaimArgs, RunHoldClaimResult] `tool:"run_hold_claim" access:"push" command:"run hold claim" summary:"Say who is working on a hold." desc:"Pickup; exec access/audit. Estimates do not act; all may claim." mutation:"true" check:"run_get"`
	RunHoldExec    Binding[RunHoldExecArgs, ExecResult]          `tool:"run_hold_exec" access:"push" summary:"Inspect a held step with a command." seconds:"900" desc:"Exec may fix eligible held branch runs under current authority and secret-route guards. Use any command with step identity/mounts; may change files and downstream outputs. No sibling wait. Stdin: 65536 bytes/60s max; old helpers refuse; not secret-free. An assisted run is never promotion evidence. Audit survives failure; precedes dispatch; argument count and SHA-256, never arguments. Never replay uncertain exec. Reuse assisted push consent for this run." mutation:"true" check:"run_get"`
	RunHoldStats   Binding[RunHoldStatsArgs, RunHoldStats]       `tool:"run_hold_stats" command:"run hold stats" summary:"Summarize durable fix-resume statistics." desc:"Read bounded fix-resume counts and median run minutes per repo." get:"/api/runs/hold-stats"`
	RunHoldList    Binding[RunHoldListArgs, HoldPage]            `tool:"run_hold_list" access:"push" summary:"List current held steps and their availability." desc:"Read holds before exec/resume; use listed step names and generations."`
	RunPatch       Binding[RunPatchArgs, RunPatch]               `tool:"run_patch" access:"push" command:"run patch" summary:"Read the combined assistance patch of a run." desc:"Read the complete assistance patch; never resumes. Requires current inspection authority on every page. Continue next_byte_offset bound to sha256. Secret matching is not proof of absence." get:"/api/runs/{run}/patch"`
	RunList        Binding[RunListArgs, RunPage]                 `tool:"run_list" access:"push" summary:"List authorized runs and complete logical-step counts." desc:"List authorized runs and complete step counts; continue with the record-ID cursor." get:"/api/runs"`
	RunLogs        Binding[RunLogsArgs, LogResult]               `tool:"run_logs" access:"push" command:"log" flow:"true" summary:"Read retained log bytes or discover native containers." desc:"Logs/containers by id or sha/repo. Held CLI logs finish; --follow waits. A held live preview has no byte cursor; use raw for retained reads." get:"/api/runs/{run}/logs" tail:"200"`
	RunPurge       Binding[RunPurgeArgs, Receipt]                `tool:"run_purge" summary:"Purge retained run logs." desc:"Purge retained run log bytes after confirming the target and audit reason. Use run_logs to inspect the resulting retention state." access:"unscoped_admin" mutation:"true" admin:"run-purge" bytes:"131072" check:"run_get"`
	RunResume      Binding[RunResumeArgs, ResumeResult]          `tool:"run_resume" access:"push" summary:"Rerun a live held step or retry a terminal failure." desc:"Any live hold accepts a source patch. Live: from_step retries producer and dependants; no commit. Failed: fix commit, Assisted successor. An assisted run is never promotion evidence. Fix live in the held step; resume to learn whether the fix works; then commit the fix and push unassisted. Reuse assisted push consent for this run." mutation:"true" check:"run_get"`
	RunRerun       Binding[RunRerunArgs, Receipt]                `tool:"run_rerun" summary:"Submit another run of an authorized recorded source." desc:"Submit a fresh full run of the recorded source; observe the returned exact ID with run_wait." mutation:"true" check:"run_get"`
	RunWait        Binding[RunWaitArgs, WaitResult]              `tool:"run_wait" access:"push" summary:"Wait for a run to finish, hold or change." desc:"Your assisted run defaults to held; held also returns at terminal state. Tasks: only finished coverage announces the verdict; honor pollIntervalMs. Blocking default 240 s, max 600 s; timed_out:true: call again with after_holds and hold_end_cursor." wait:"true"`
	CommitStatus   Binding[StatusArgs, stepmodel.RunSummary]     `tool:"commit_status" access:"push" command:"commit status" summary:"Show a commit's visible run state." desc:"Read a commit or reference state; use run_get only for detailed evidence."`
	CommitWait     Binding[WaitArgs, WaitResult]                 `tool:"commit_wait" access:"push" command:"commit wait" summary:"Wait for a commit or reference to change." desc:"This observation never reports holds. Blocking default 240 s, max 600 s; timed_out:true: call again. Use run_wait for holds." wait:"true"`
}

// RemovedToolRefusal explains a removed name without registering or dispatching it.
func RemovedToolRefusal(name string) string {
	switch name {
	case "status":
		return "Tool status was removed; use commit_status."
	case "wait":
		return "Tool wait was removed; use commit_wait."
	case "logs":
		return "Tool logs was removed; use run_logs."
	default:
		return ""
	}
}
