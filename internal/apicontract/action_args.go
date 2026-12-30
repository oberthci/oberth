package apicontract

import "time"

type ReviewRecordArgs struct {
	Repo    string `json:"repo,omitempty" desc:"Repository of the reviewed run." format:"repo" required:"true" sensitive:"false" position:"0"`
	SHA     string `json:"sha,omitempty" desc:"Full SHA of tested commit." required:"true" sensitive:"false" position:"0"`
	RunID   string `json:"run_id,omitempty" desc:"Full ID of reviewed run." required:"true" sensitive:"false" position:"0"`
	Verdict string `json:"verdict,omitempty" desc:"Record either ok or changes." required:"true" sensitive:"false" position:"0"`
	Text    string `json:"text,omitempty" desc:"Review note, 1 to 240 characters." required:"true" sensitive:"false" position:"0"`
	IssueID *int64 `json:"issue_id,omitempty" desc:"Link an issue in this repo." min:"1" sensitive:"false" position:"0"`
}

type PromoteArgs struct {
	Branch string `json:"branch,omitempty" desc:"Optionally name the fresh default target branch; omission selects the repository default." sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
	SHA    string `json:"sha,omitempty" desc:"Select the exact tested commit to promote; use its full object ID." required:"true" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type PromoteRetryArgs struct {
	ID     string `json:"id,omitempty" desc:"ID; run prefixes need 8+ hex." required:"true" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type PromoteStatusArgs struct {
	ID       string `json:"id,omitempty" desc:"ID; run prefixes need 8+ hex." required:"true" sensitive:"false" position:"1"`
	TimeoutS int    `json:"timeout_s,omitempty" desc:"Wait seconds; blocking default 240, max 600; Tasks default/max 86400." min:"0" max:"86400" default:"86400" timeout:"true" sensitive:"false" position:"0"`
}

type PromotionListArgs struct {
	Before    string `json:"before,omitempty" desc:"Older-page record-ID cursor from the reply." sensitive:"false" position:"0"`
	Limit     int    `json:"limit,omitempty" desc:"Page size; continue with returned cursor." min:"1" max:"200" default:"50" sensitive:"false" position:"0"`
	Repo      string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
	SourceSHA string `json:"source_sha,omitempty" desc:"Filter promotion records by an exact tested source commit." sensitive:"false" position:"0"`
	Status    string `json:"status,omitempty" desc:"Public state filter; a run pass does not prove delivery." sensitive:"false" position:"0"`
}

type PublicationAbandonArgs struct {
	ID     string `json:"id,omitempty" desc:"ID; run prefixes need 8+ hex." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." required:"true" sensitive:"false" position:"0"`
}

type PublishRetryArgs struct {
	ID     string `json:"id,omitempty" desc:"ID; run prefixes need 8+ hex." required:"true" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type ReceiveOutboxArgs struct {
	Action string `json:"action,omitempty" desc:"Lifecycle operation or repair action." required:"true" sensitive:"false" position:"1"`
	ID     string `json:"id,omitempty" desc:"ID; run prefixes need 8+ hex." sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
}

type RunCancelArgs struct {
	SupersededBy string `json:"superseded_by,omitempty" desc:"Newer same-repo/ref push run ID." sensitive:"false" position:"0"`
	Force        bool   `json:"force,omitempty" desc:"Confirm cancel; grants no authority." sensitive:"false" position:"0"`
	ID           string `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." required:"true" sensitive:"false" position:"1"`
	Reason       string `json:"reason,omitempty" desc:"Audit reason for this cancel." sensitive:"false" position:"0"`
}

type RunHoldReleaseArgs struct {
	Category string `json:"category,omitempty" desc:"outside-container needs-design logs refused deadline guidance infra other go-on" required:"true" sensitive:"false" position:"0"`
	ID       string `json:"id,omitempty" desc:"ID or 8+ hex prefix" required:"true" sensitive:"false" position:"1"`
	Step     string `json:"step,omitempty" desc:"Step or unique native ID" sensitive:"false" position:"0"`
	Reason   string `json:"reason,omitempty" desc:"Max 40 chars; other needs it" sensitive:"false" position:"0"`
}

type RunHoldClaimArgs struct {
	PodUID         *string `json:"pod_uid,omitempty" desc:"Use the listed UID to reject a new Pod." sensitive:"false" position:"0"`
	Planted        bool    `json:"planted,omitempty" desc:"Flag a deliberate test failure for this hold." sensitive:"false" position:"0"`
	Agent          string  `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	ID             string  `json:"id,omitempty" required:"true" desc:"Run ID or 8+ hex prefix." sensitive:"false" position:"1"`
	Step           string  `json:"step,omitempty" required:"true" desc:"Use exact listed held step." sensitive:"false" position:"2"`
	HoldGeneration int64   `json:"hold_generation,omitempty" required:"true" min:"1" desc:"Use the generation from run_hold_list." sensitive:"false" position:"0"`
	ExpectS        *int64  `json:"expect_s,omitempty" min:"0" desc:"Expected work seconds, capped by hold limits." sensitive:"false" position:"0"`
	Note           string  `json:"note,omitempty" desc:"One line, max 80 chars; display only." sensitive:"false" position:"0"`
}

type RunHoldClaimResult struct {
	OtherOpenHolds string    `json:"other_open_holds,omitempty"`
	End            time.Time `json:"end"`
}

type RunHoldExecArgs struct {
	Agent    string   `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Stdin    string   `json:"stdin,omitempty" desc:"Stdin, max 64 KiB; CLI --stdin reads the pipe." sensitive:"false" position:"0"`
	Argv     []string `json:"argv,omitempty" desc:"Argument vector for held step; no shell." required:"true" maxItems:"256" minItems:"1" sensitive:"false" position:"0"`
	ID       string   `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." required:"true" sensitive:"false" position:"1"`
	Step     string   `json:"step,omitempty" desc:"Step name or unambiguous native ID." sensitive:"false" position:"0"`
	TimeoutS int      `json:"timeout_s,omitempty" desc:"Wait seconds; 0 or omitted uses 60." min:"0" max:"900" default:"60" timeout:"true" sensitive:"false" position:"0"`
	Reason   string   `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type RunHoldListArgs struct {
	HoldEndCursor int64  `json:"hold_end_cursor,omitempty" min:"0" desc:"Hold ends after this cursor." sensitive:"false" position:"0"`
	ID            string `json:"id,omitempty" desc:"Returned run ID or prefix (at least 8 hex chars)." required:"true" sensitive:"false" position:"1"`
}

type RunPurgeArgs struct {
	ID     string `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." required:"true" sensitive:"false" position:"0"`
	What   string `json:"what,omitempty" desc:"Select the retained evidence category the authorized purge removes." required:"true" sensitive:"false" position:"0"`
}

type RunRerunArgs struct {
	ReviewOnly bool   `json:"review_only,omitempty" desc:"Non-pusher reproducing a clean passed branch build. Exclude from promotion and release evidence." sensitive:"false" position:"0"`
	Assist     *bool  `json:"assist,omitempty" desc:"Override the installation assist default for eligible non-default branch runs." sensitive:"false" position:"0"`
	ID         string `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." required:"true" sensitive:"false" position:"1"`
	Reason     string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type RunWaitArgs struct {
	HoldEndCursor int64    `json:"hold_end_cursor,omitempty" desc:"Held wait, including a held Task: start after this hold-end journal position." min:"0" sensitive:"false" position:"0"`
	AfterHolds    []string `json:"after_holds,omitempty" desc:"Blocking held wait: pass returned after_holds back to avoid repeats; Tasks use after_task." maxItems:"256" sensitive:"false" position:"0"`
	AfterTask     string   `json:"after_task,omitempty" desc:"MCP: continue notices for same run/owner; server taskId (26 A-Z/2-7), not host background ID." sensitive:"false" position:"0"`
	ID            string   `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." required:"true" sensitive:"false" position:"1"`
	TimeoutS      int      `json:"timeout_s,omitempty" desc:"Wait seconds; blocking default 240, max 600; Tasks default/max 86400." min:"0" max:"86400" default:"86400" timeout:"true" sensitive:"false" position:"0"`
	Until         string   `json:"until,omitempty" desc:"Choose finished, held or any. Omitted: held for your own assisted run, otherwise finished." sensitive:"false" position:"0"`
}

type SyncArgs struct {
	Branch string `json:"branch,omitempty" desc:"Name the target branch without the refs/heads/ prefix." sensitive:"false" position:"0"`
	Repo   string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
	SHA    string `json:"sha,omitempty" desc:"Exact source object or unambiguous visible hex prefix." required:"true" sensitive:"false" position:"1"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type PublicationListArgs struct {
	Repo   string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
	Status string `json:"status,omitempty" desc:"Public state filter; a run pass does not prove delivery." sensitive:"false" position:"0"`
	Before string `json:"before,omitempty" desc:"Older-page record-ID cursor from the reply." sensitive:"false" position:"0"`
	Limit  int    `json:"limit,omitempty" desc:"Page size; continue with returned cursor." min:"0" max:"200" default:"50" sensitive:"false" position:"0"`
}

type RunResumeArgs struct {
	Flake          bool   `json:"flake,omitempty" desc:"Record that this unchanged live resume retries a known flake." sensitive:"false" position:"0"`
	Agent          string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	FromStep       string `json:"from_step,omitempty" desc:"Earliest affected producer from run_hold_list from_steps. Keep step on the failed hold." sensitive:"false" position:"0"`
	Patch          string `json:"patch,omitempty" desc:"Diff; omit to rerun. Max 1 MiB JSON-RPC request, with escaping." sensitive:"true" position:"0"`
	Note           string `json:"note,omitempty" desc:"Max 200 characters; step log for all repository readers." sensitive:"false" position:"0"`
	ID             string `json:"id,omitempty" required:"true" desc:"Select the run to resume." sensitive:"false" position:"1"`
	Commit         string `json:"commit,omitempty" desc:"Full fix commit at branch head. Commit, push without a run, then resume with the commit." sensitive:"false" position:"2"`
	Step           string `json:"step,omitempty" desc:"Live held step to rerun." sensitive:"false" position:"0"`
	PodUID         string `json:"pod_uid,omitempty" desc:"Live pod UID from run_hold_list." sensitive:"false" position:"0"`
	HoldGeneration int64  `json:"hold_generation,omitempty" desc:"Use the generation from run_hold_list." min:"0" sensitive:"false" position:"0"`
}

type ResumeResult struct {
	OtherOpenHolds string `json:"other_open_holds,omitempty"`
	Run            string `json:"run"`
	Cycle          int64  `json:"cycle,omitempty"`
	Mode           string `json:"mode"`
	Detail         string `json:"detail"`
}
