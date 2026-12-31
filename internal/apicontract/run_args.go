package apicontract

type RunCheckArgs struct {
	ReleaseTag string                  `json:"release_tag,omitempty" desc:"Preflight this proposed release tag at ref, including live release grants, without creating a tag or run." sensitive:"false" position:"0"`
	Repo       string                  `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Ref        string                  `json:"ref,omitempty" desc:"Authorized branch, tag or exact revision." sensitive:"false" position:"0"`
	File       string                  `json:"file,omitempty" desc:"Select this CI workflow on a branch, as with oberth.file." sensitive:"false" position:"0"`
	Files      []RunCheckArgsFilesItem `json:"files,omitempty" desc:"Overlay regular authored files for inspection only; nothing is admitted or persisted." maxItems:"32" sensitive:"false" position:"0"`
}

type RunGetArgs struct {
	AssistAfter int64  `json:"assist_after,omitempty" min:"0" desc:"Continue with the last next_assist_after." sensitive:"false" position:"0"`
	AssistLimit int    `json:"assist_limit,omitempty" min:"0" max:"200" default:"50" desc:"Bound assistance cycles to 50 by default, at most 200." sensitive:"false" position:"0"`
	ID          string `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." required:"true" sensitive:"false" position:"1"`
	StepLimit   int    `json:"step_limit,omitempty" desc:"Limit logical steps. Counts cover the plan." min:"0" max:"100" default:"100" sensitive:"false" position:"0"`
	StepOffset  int    `json:"step_offset,omitempty" desc:"Continue with the last next_step_offset." min:"0" sensitive:"false" position:"0"`
	View        string `json:"view,omitempty" desc:"summary/full/dashboard, steps (auto), failed or running." default:"summary" sensitive:"false" position:"0"`
}

type RunListArgs struct {
	Query     string   `json:"query,omitempty" desc:"All words in repo, branch, message, run ID or commit." sensitive:"false" position:"0"`
	After     string   `json:"after,omitempty" desc:"Page newer runs by cursor." sensitive:"false" position:"0"`
	Since     string   `json:"since,omitempty" desc:"Created since this RFC3339 instant. For failed-today and passed-today, finished since this instant." sensitive:"false" position:"0"`
	Before    string   `json:"before,omitempty" desc:"Older runs before this cursor." sensitive:"false" position:"0"`
	Held      bool     `json:"held,omitempty" desc:"Runs with live assistance holds." sensitive:"false" position:"0"`
	Latest    bool     `json:"latest,omitempty" desc:"Latest run for each ref." sensitive:"false" position:"0"`
	Limit     int      `json:"limit,omitempty" desc:"Runs per page; follow cursors." min:"0" max:"100" default:"50" sensitive:"false" position:"0"`
	Own       bool     `json:"own,omitempty" desc:"Only runs from this identity." sensitive:"false" position:"0"`
	Ref       string   `json:"ref,omitempty" desc:"Branch, tag or exact revision." sensitive:"false" position:"0"`
	RefGlob   string   `json:"ref_glob,omitempty" desc:"Shell-pattern ref filter before paging." sensitive:"false" position:"0"`
	Repo      []string `json:"repo,omitempty" desc:"Visible repositories; repeat to select several." maxItems:"32" format:"repos" sensitive:"false" position:"0"`
	Branch    string   `json:"branch,omitempty" desc:"Part of a branch ref." sensitive:"false" position:"0"`
	Agent     string   `json:"agent,omitempty" desc:"Identity that pushed or patched the run." sensitive:"false" position:"0"`
	Status    string   `json:"status,omitempty" desc:"Run state; a pass does not prove delivery." sensitive:"false" position:"0"`
	Upstreams []string `json:"upstreams,omitempty" desc:"Limit upstreams before paging. Omit for all authorized upstreams. An empty selection means none." maxItems:"32" sensitive:"false" position:"0"`
	View      string   `json:"view,omitempty" desc:"all, running, held, failed-today or passed-today; running excludes open cycles." default:"all" sensitive:"false" position:"0"`
}

type RunLogsArgs struct {
	Repo             string  `json:"repo,omitempty" desc:"Bare name or upstream/organization/name you can read." format:"repo" sensitive:"false" position:"0"`
	SHA              string  `json:"sha,omitempty" desc:"Visible source object or unambiguous prefix; use instead of id." sensitive:"false" position:"0"`
	ReaderIdentity   string  `json:"-"` // Service-authenticated identity owning source cursors.
	SourceClose      bool    `json:"source_close,omitempty" desc:"Close this cursor after use." sensitive:"false" position:"0"`
	SourceStopped    bool    `json:"-"` // Service-observed hold, terminal run or superseded source.
	SourceUID        string  `json:"source_uid,omitempty" desc:"Use source_uid from last page." sensitive:"false" position:"0"`
	SourceGeneration *int64  `json:"source_generation,omitempty" desc:"Use follow_generation from last page." min:"0" sensitive:"false" position:"0"`
	SourceOffset     *int64  `json:"source_offset,omitempty" desc:"Start at follow_skip_bytes; continue forward." min:"0" sensitive:"false" position:"0"`
	ByteOffset       *int64  `json:"byte_offset,omitempty" desc:"Use next_byte_offset with same filters." min:"0" sensitive:"false" position:"0"`
	Container        string  `json:"container,omitempty" desc:"Pick container from run inventory." sensitive:"false" position:"0"`
	Containers       bool    `json:"containers,omitempty" desc:"List containers you can read." sensitive:"false" position:"0"`
	Context          *int    `json:"context,omitempty" desc:"Show lines around each match." min:"0" max:"50" sensitive:"false" position:"0"`
	ID               string  `json:"id,omitempty" desc:"Run ID; prefixes need at least eight hex." sensitive:"false" position:"1"`
	Limit            *int    `min:"0" json:"limit,omitempty" desc:"Page lines; follow the cursor." sensitive:"false" position:"0"`
	NodeID           string  `json:"node_id,omitempty" desc:"Pick node from run inventory." sensitive:"false" position:"0"`
	Offset           *int    `json:"offset,omitempty" desc:"Skip lines; zero with cursor." min:"0" sensitive:"false" position:"0"`
	Pattern          *string `json:"pattern,omitempty" desc:"Match log lines by regex." maxBytes:"512" sensitive:"false" position:"0"`
	Raw              bool    `json:"raw,omitempty" desc:"Read stored bytes; omit previews." sensitive:"false" position:"0"`
	Step             string  `json:"step,omitempty" desc:"Step name or native identity." sensitive:"false" position:"0"`
	Tail             *bool   `json:"tail,omitempty" desc:"Read back; with source_offset, read forward to EOF without following." sensitive:"false" position:"0"`
}

type StatusArgs struct {
	Ref  string `json:"ref,omitempty" desc:"Authorized branch, tag or exact revision." required:"true" sensitive:"false" position:"1"`
	Repo string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
}

type WaitArgs struct {
	HoldEndCursor int64  `json:"hold_end_cursor,omitempty" desc:"Direct wait: resume after this hold-end journal position; Tasks keep their own cursor." min:"0" sensitive:"false" position:"0"`
	Ref           string `json:"ref,omitempty" desc:"Select the authorized source reference to observe without submitting work." sensitive:"false" position:"0"`
	ID            string `json:"id,omitempty" desc:"ID; run prefixes need 8+ hex." sensitive:"false" position:"0"`
	Repo          string `json:"repo,omitempty" desc:"Visible repo: name or upstream/org/name." format:"repo" sensitive:"false" position:"0"`
	SHA           string `json:"sha,omitempty" desc:"Exact source object or unambiguous visible hex prefix." sensitive:"false" position:"0"`
	TimeoutS      int    `json:"timeout_s,omitempty" desc:"Wait seconds; blocking default 240, max 600; Tasks default/max 86400." min:"0" max:"86400" default:"86400" timeout:"true" sensitive:"false" position:"0"`
	Trigger       string `json:"trigger,omitempty" desc:"Filter runs by trigger: branch, promotion, schedule or tag; omission includes all triggers." sensitive:"false" position:"0"`
}
