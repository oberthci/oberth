package apicontract

type IssueAppendArgs struct {
	Agent string `json:"agent,omitempty" desc:"Unverified label; max 24 ASCII characters." sensitive:"false" position:"0"`
	Host  string `json:"host,omitempty" desc:"Unverified host; max 40 ASCII characters." sensitive:"false" position:"0"`

	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Text   string `json:"text,omitempty" desc:"Append text with its session label." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueCloseArgs struct {
	Agent  string `json:"agent,omitempty" desc:"Unverified label; max 24 ASCII characters." sensitive:"false" position:"0"`
	Host   string `json:"host,omitempty" desc:"Unverified host; max 40 ASCII characters." sensitive:"false" position:"0"`
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueCreateArgs struct {
	Labels    []string `json:"labels,omitempty" desc:"Replace labels; six, 20 characters each." maxItems:"6" sensitive:"false" position:"0"`
	Milestone *int64   `json:"milestone,omitempty" desc:"Milestone ID or parent; zero clears." min:"0" sensitive:"false" position:"0"`
	Due       *string  `json:"due,omitempty" desc:"Milestone due date, YYYY-MM-DD; empty clears." sensitive:"false" position:"0"`

	Branch   string  `json:"branch,omitempty" desc:"Branch in the repository of a manual issue." sensitive:"false" position:"0"`
	Kind     string  `json:"kind,omitempty" desc:"Issue kind: manual (default) or milestone." sensitive:"false" position:"0"`
	Repo     string  `json:"repo,omitempty" desc:"Visible repository of a manual issue." format:"repo" sensitive:"false" position:"0"`
	Body     *string `json:"body,omitempty" desc:"Full issue body; no truncation." required:"true" sensitive:"false" position:"2"`
	Title    string  `json:"title,omitempty" desc:"Issue title for authorized callers." required:"true" sensitive:"false" position:"1"`
	Upstream string  `json:"upstream,omitempty" desc:"Upstream owning this issue or repository." sensitive:"false" position:"0"`
	Reason   string  `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueDeleteArgs struct {
	Agent  string `json:"agent,omitempty" desc:"Unverified label; max 24 ASCII characters." sensitive:"false" position:"0"`
	Host   string `json:"host,omitempty" desc:"Unverified host; max 40 ASCII characters." sensitive:"false" position:"0"`
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueGetArgs struct {
	Activity         string `json:"activity,omitempty" desc:"Branch activity 6h/24h; all: issue history; newest 50." sensitive:"false" position:"0"`
	ActiveStaleAfter string `json:"active_stale_after,omitempty" desc:"Active stale window; read only." sensitive:"false" position:"0"`
	ID               int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	StaleAfter       string `json:"stale_after,omitempty" desc:"Stale window for unchanged issue rows." sensitive:"false" position:"0"`
}

type IssueGetManyArgs struct {
	ActiveStaleAfter string  `json:"active_stale_after,omitempty" desc:"Active stale window; read only." sensitive:"false" position:"0"`
	IDs              []int64 `json:"ids,omitempty" desc:"Read positive issue IDs in order." required:"true" maxItems:"50" minItems:"1" sensitive:"false" position:"1"`
	StaleAfter       string  `json:"stale_after,omitempty" desc:"Stale window for unchanged issue rows." sensitive:"false" position:"0"`
}

type IssueListArgs struct {
	ExcludeStale       bool     `json:"exclude_stale,omitempty" desc:"Exclude rows that are stale." sensitive:"false" position:"0"`
	Working            bool     `json:"working,omitempty" desc:"Only issues with live leases." sensitive:"false" position:"0"`
	WorkspaceMilestone int64    `json:"workspace_milestone,omitempty" desc:"With workspace: this milestone's progress." min:"0" sensitive:"false" position:"0"`
	Workspace          bool     `json:"workspace,omitempty" desc:"Add progress; omit milestone rows." sensitive:"false" position:"0"`
	Unassigned         bool     `json:"unassigned,omitempty" desc:"Only issues without a milestone." sensitive:"false" position:"0"`
	Upstreams          []string `json:"upstreams,omitempty" desc:"Upstreams; omitted selects authorized, [] none." maxItems:"32" sensitive:"false" position:"0"`
	Milestone          int64    `json:"milestone,omitempty" desc:"Milestone ID; includes issues of its child milestones." min:"0" sensitive:"false" position:"0"`
	Label              string   `json:"label,omitempty" desc:"Only issues having this label." sensitive:"false" position:"0"`
	ActiveStaleAfter   string   `json:"active_stale_after,omitempty" desc:"Active stale window; read only." sensitive:"false" position:"0"`
	After              int64    `json:"after,omitempty" desc:"Use the returned newer page cursor." min:"0" sensitive:"false" position:"0"`
	Before             int64    `json:"before,omitempty" desc:"Returned cursor for an older page." min:"0" sensitive:"false" position:"0"`
	Kind               string   `json:"kind,omitempty" desc:"manual, ci or milestone; milestones only when requested." sensitive:"false" position:"0"`
	Limit              int      `json:"limit,omitempty" desc:"Page size; continue with the returned cursor." min:"1" max:"50" sensitive:"false" position:"0"`
	Query              string   `json:"query,omitempty" desc:"Search issue titles and bodies." sensitive:"false" position:"0"`
	Repo               string   `json:"repo,omitempty" desc:"Visible repo: name or upstream/organization/name form." format:"repo" sensitive:"false" position:"0"`
	Stale              bool     `json:"stale,omitempty" desc:"Open issues unchanged throughout the stale window." sensitive:"false" position:"0"`
	StaleAfter         string   `json:"stale_after,omitempty" desc:"Stale window for unchanged issue rows." sensitive:"false" position:"0"`
	State              string   `json:"state,omitempty" desc:"State selector; omitted uses service policy." sensitive:"false" position:"0"`
	WorkStatus         string   `json:"work_status,omitempty" desc:"todo, active, waiting, review; landed/released are observed." sensitive:"false" position:"0"`
}

type IssueLockArgs struct {
	Release  bool     `json:"release,omitempty" desc:"Release lease; admin breaks require takeover." sensitive:"false" position:"0"`
	Repos    []string `json:"repos,omitempty" desc:"Extra repositories whose runs keep this lease." sensitive:"false" position:"0"`
	Branches []string `json:"branches,omitempty" desc:"Extra branches; qualify as canonical-repository:branch elsewhere." sensitive:"false" position:"0"`
	Agent    string   `json:"agent,omitempty" desc:"Unverified label; max 24 ASCII characters." sensitive:"false" position:"0"`
	Takeover bool     `json:"takeover,omitempty" desc:"Admin takeover; requires an audit reason." sensitive:"false" position:"0"`
	Host     string   `json:"host,omitempty" desc:"Unverified host; max 40 ASCII characters." sensitive:"false" position:"0"`
	Account  string   `json:"account,omitempty" schema:"-" desc:"Display-only lowercase account mask, unverified: at most 24 characters with a 2–10 letter ending. CLI and bridge mask locally; direct calls send a mask." sensitive:"false" position:"0"`
	ID       int64    `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason   string   `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueReopenArgs struct {
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueUpdateArgs struct {
	Agent string `json:"agent,omitempty" desc:"Unverified label; max 24 ASCII characters." sensitive:"false" position:"0"`
	Host  string `json:"host,omitempty" desc:"Unverified host; max 40 ASCII characters." sensitive:"false" position:"0"`

	Repo      *string  `json:"repo,omitempty" desc:"Visible repository of the issue; empty clears." format:"repo" sensitive:"false" position:"0"`
	Branch    *string  `json:"branch,omitempty" desc:"Branch in the issue repository; empty clears." sensitive:"false" position:"0"`
	Labels    []string `json:"labels,omitempty" desc:"Replace labels; six, 20 characters each." maxItems:"6" sensitive:"false" position:"0"`
	Milestone *int64   `json:"milestone,omitempty" desc:"Milestone ID or parent; zero clears." min:"0" sensitive:"false" position:"0"`
	Due       *string  `json:"due,omitempty" desc:"Milestone due date, YYYY-MM-DD; empty clears." sensitive:"false" position:"0"`

	Body             *string `json:"body,omitempty" desc:"Full issue body; no truncation." sensitive:"false" position:"0"`
	ExpectedRevision *int64  `json:"expected_revision,omitempty" desc:"Require this revision; omitted is unconditional." min:"1" sensitive:"false" position:"0"`
	ID               int64   `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Title            *string `json:"title,omitempty" desc:"Issue title for authorized callers." sensitive:"false" position:"0"`
	Upstream         *string `json:"upstream,omitempty" desc:"Upstream owning this issue or repository." sensitive:"false" position:"0"`
	WorkStatus       *string `json:"work_status,omitempty" desc:"Set todo, active, waiting or review." sensitive:"false" position:"0"`
	Reason           string  `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}
