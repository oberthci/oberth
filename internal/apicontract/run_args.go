package apicontract

type LogsArgs struct {
	SourceClose      bool    `json:"source_close,omitempty" desc:"Close this cursor after use." sensitive:"false" position:"0"`
	SourceUID        string  `json:"source_uid,omitempty" desc:"Use source_uid from last page." sensitive:"false" position:"0"`
	SourceGeneration *int64  `json:"source_generation,omitempty" desc:"Use follow_generation from last page." min:"0" sensitive:"false" position:"0"`
	SourceOffset     *int64  `json:"source_offset,omitempty" desc:"Start at follow_skip_bytes; continue forward." min:"0" sensitive:"false" position:"0"`
	ByteOffset       *int64  `json:"byte_offset,omitempty" desc:"Use next_byte_offset with same filters." min:"0" sensitive:"false" position:"0"`
	Container        string  `json:"container,omitempty" desc:"Pick container from run inventory." sensitive:"false" position:"0"`
	Containers       bool    `json:"containers,omitempty" desc:"List containers you can read." sensitive:"false" position:"0"`
	Context          *int    `json:"context,omitempty" desc:"Show lines around each match." min:"0" max:"50" sensitive:"false" position:"0"`
	Limit            *int    `min:"0" json:"limit,omitempty" desc:"Page lines; follow the cursor." sensitive:"false" position:"0"`
	NodeID           string  `json:"node_id,omitempty" desc:"Pick node from run inventory." sensitive:"false" position:"0"`
	Offset           *int    `json:"offset,omitempty" desc:"Skip lines; zero with cursor." min:"0" sensitive:"false" position:"0"`
	Pattern          *string `json:"pattern,omitempty" desc:"Match log lines by regex." maxBytes:"512" sensitive:"false" position:"0"`
	Raw              bool    `json:"raw,omitempty" desc:"Read stored bytes; omit previews." sensitive:"false" position:"0"`
	Repo             string  `json:"repo,omitempty" desc:"Bare name or upstream/organization/name you can read." format:"repo" sensitive:"false" position:"0"`
	SHA              string  `json:"sha,omitempty" desc:"Visible source object or unambiguous prefix." required:"true" sensitive:"false" position:"1"`
	Step             string  `json:"step,omitempty" desc:"Step name or native identity." sensitive:"false" position:"0"`
	Tail             *bool   `json:"tail,omitempty" desc:"Read back; false reads forward." sensitive:"false" position:"0"`
}

type RunCheckArgs struct {
	ReleaseTag string                  `json:"release_tag,omitempty" desc:"Preflight this proposed release tag at ref, including live release grants, without creating a tag or run." sensitive:"false" position:"0"`
	Repo       string                  `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." required:"true" format:"repo" sensitive:"false" position:"1"`
	Ref        string                  `json:"ref,omitempty" desc:"Authorized branch, tag or exact revision." sensitive:"false" position:"0"`
	Files      []RunCheckArgsFilesItem `json:"files,omitempty" desc:"Overlay regular authored files for inspection only; nothing is admitted or persisted." maxItems:"32" sensitive:"false" position:"0"`
}

type RunGetArgs struct {
	AssistAfter int64  `json:"assist_after,omitempty" min:"0" desc:"Continue at next_assist_after from the preceding cycle page." sensitive:"false" position:"0"`
	AssistLimit int    `json:"assist_limit,omitempty" min:"0" max:"200" default:"50" desc:"Bound assistance cycles to 50 by default, at most 200." sensitive:"false" position:"0"`
	ID          string `json:"id,omitempty" desc:"Returned record ID; run prefixes need at least eight hex characters." required:"true" sensitive:"false" position:"1"`
	StepLimit   int    `json:"step_limit,omitempty" desc:"Bound the requested logical-step page; step counts still describe the complete admitted plan." min:"0" max:"100" default:"100" sensitive:"false" position:"0"`
	StepOffset  int    `json:"step_offset,omitempty" desc:"Continue at next_step_offset from the preceding logical-step page." min:"0" sensitive:"false" position:"0"`
	View        string `json:"view,omitempty" desc:"summary/full/dashboard, steps (auto), failed or running." default:"summary" sensitive:"false" position:"0"`
}

type RunListArgs struct {
	Repos     []string `json:"repos,omitempty" desc:"Select a set of authorized repos." maxItems:"32" sensitive:"false" position:"0"`
	Since     string   `json:"since,omitempty" desc:"Runs created since this RFC3339 instant." sensitive:"false" position:"0"`
	Before    string   `json:"before,omitempty" desc:"Page older records with this cursor." sensitive:"false" position:"0"`
	Held      bool     `json:"held,omitempty" desc:"Select runs with a live assistance hold." sensitive:"false" position:"0"`
	Latest    bool     `json:"latest,omitempty" desc:"Latest visible run per repo/ref." sensitive:"false" position:"0"`
	Limit     int      `json:"limit,omitempty" desc:"Page size; continue with the returned cursor." min:"0" max:"100" default:"50" sensitive:"false" position:"0"`
	Own       bool     `json:"own,omitempty" desc:"Only observations made by this identity." sensitive:"false" position:"0"`
	Ref       string   `json:"ref,omitempty" desc:"Authorized branch, tag or exact revision." sensitive:"false" position:"0"`
	RefGlob   string   `json:"ref_glob,omitempty" desc:"Shell-pattern ref filter before paging." sensitive:"false" position:"0"`
	Repo      string   `json:"repo,omitempty" desc:"Visible bare name or upstream/organization/name." format:"repo" sensitive:"false" position:"0"`
	Status    string   `json:"status,omitempty" desc:"Run state; a pass does not prove delivery." sensitive:"false" position:"0"`
	Upstreams []string `json:"upstreams,omitempty" desc:"Visible upstreams before paging; omit for all." maxItems:"32" sensitive:"false" position:"0"`
	View      string   `json:"view,omitempty" desc:"all/history; running excludes open cycles, held includes them." default:"all" sensitive:"false" position:"0"`
}

type RunLogsArgs struct {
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
	ID               string  `json:"id,omitempty" desc:"Run ID; prefixes need at least eight hex." required:"true" sensitive:"false" position:"1"`
	Limit            *int    `min:"0" json:"limit,omitempty" desc:"Page lines; follow the cursor." sensitive:"false" position:"0"`
	NodeID           string  `json:"node_id,omitempty" desc:"Pick node from run inventory." sensitive:"false" position:"0"`
	Offset           *int    `json:"offset,omitempty" desc:"Skip lines; zero with cursor." min:"0" sensitive:"false" position:"0"`
	Pattern          *string `json:"pattern,omitempty" desc:"Match log lines by regex." maxBytes:"512" sensitive:"false" position:"0"`
	Raw              bool    `json:"raw,omitempty" desc:"Read stored bytes; omit previews." sensitive:"false" position:"0"`
	Step             string  `json:"step,omitempty" desc:"Step name or native identity." sensitive:"false" position:"0"`
	Tail             *bool   `json:"tail,omitempty" desc:"Read back; false reads forward." sensitive:"false" position:"0"`
}

type StatusArgs struct {
	Ref  string `json:"ref,omitempty" desc:"Authorized branch, tag or exact revision." required:"true" sensitive:"false" position:"1"`
	Repo string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." format:"repo" sensitive:"false" position:"0"`
}

type WaitArgs struct {
	Ref      string `json:"ref,omitempty" desc:"Select the authorized source reference to observe without submitting work." sensitive:"false" position:"0"`
	ID       string `json:"id,omitempty" desc:"Returned record ID; run prefixes need at least eight hex characters." sensitive:"false" position:"0"`
	Repo     string `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." format:"repo" sensitive:"false" position:"0"`
	SHA      string `json:"sha,omitempty" desc:"Exact source object or unambiguous visible hex prefix." sensitive:"false" position:"0"`
	TimeoutS int    `json:"timeout_s,omitempty" desc:"Wait seconds; zero or omitted uses the advertised default." min:"0" max:"86400" default:"86400" timeout:"true" sensitive:"false" position:"0"`
	Trigger  string `json:"trigger,omitempty" desc:"Filter runs by trigger: branch, promotion, schedule or tag; omission includes all triggers." sensitive:"false" position:"0"`
}
