package apicontract

type IssueAppendArgs struct {
	Agent string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host  string `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`

	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Text   string `json:"text,omitempty" desc:"Text for the session append." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}

type IssueCloseArgs struct {
	Agent  string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host   string `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}

type IssueCreateArgs struct {
	Labels    []string `json:"labels,omitempty" desc:"Replace labels; six, 20 chars each." maxItems:"6" sensitive:"false" position:"0"`
	Milestone *int64   `json:"milestone,omitempty" desc:"Milestone ID or parent; zero clears." min:"0" sensitive:"false" position:"0"`
	Due       *string  `json:"due,omitempty" desc:"Milestone due YYYY-MM-DD; empty clears." sensitive:"false" position:"0"`

	Branch   string  `json:"branch,omitempty" desc:"Repository branch of manual issue." sensitive:"false" position:"0"`
	Kind     string  `json:"kind,omitempty" desc:"manual by default, or milestone." sensitive:"false" position:"0"`
	Repo     string  `json:"repo,omitempty" desc:"Visible repository for manual issues." format:"repo" sensitive:"false" position:"0"`
	Body     *string `json:"body,omitempty" desc:"Issue body, kept in full." required:"true" sensitive:"false" position:"2"`
	Title    string  `json:"title,omitempty" desc:"Issue title for allowed callers." required:"true" sensitive:"false" position:"1"`
	Upstream string  `json:"upstream,omitempty" desc:"Upstream that owns this issue." sensitive:"false" position:"0"`
	Reason   string  `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}

type IssueDeleteArgs struct {
	Agent  string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host   string `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}

type IssueGetArgs struct {
	Activity         string `json:"activity,omitempty" desc:"Branch 6h/24h; all: last 50 issue events." sensitive:"false" position:"0"`
	ActiveStaleAfter string `json:"active_stale_after,omitempty" desc:"Age till active is stale." sensitive:"false" position:"0"`
	ID               int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	StaleAfter       string `json:"stale_after,omitempty" desc:"Age till issues go stale." sensitive:"false" position:"0"`
}

type IssueGetManyArgs struct {
	ActiveStaleAfter string  `json:"active_stale_after,omitempty" desc:"Age till active is stale." sensitive:"false" position:"0"`
	IDs              []int64 `json:"ids,omitempty" desc:"Read positive IDs in order." required:"true" maxItems:"50" minItems:"1" sensitive:"false" position:"1"`
	StaleAfter       string  `json:"stale_after,omitempty" desc:"Age till issues go stale." sensitive:"false" position:"0"`
}

type IssueListArgs struct {
	View               string   `json:"view,omitempty" desc:"all working review blocked idle merged closed backlog" sensitive:"false" position:"0"`
	ExcludeStale       bool     `json:"exclude_stale,omitempty" desc:"Exclude rows that are stale." sensitive:"false" position:"0"`
	Working            bool     `json:"working,omitempty" desc:"Only issues with live leases." sensitive:"false" position:"0"`
	WorkspaceMilestone int64    `json:"workspace_milestone,omitempty" desc:"Read progress for this milestone." min:"0" sensitive:"false" position:"0"`
	Workspace          bool     `json:"workspace,omitempty" desc:"Add progress; omit milestone rows." sensitive:"false" position:"0"`
	Unassigned         bool     `json:"unassigned,omitempty" desc:"Issues that have no milestone." sensitive:"false" position:"0"`
	Upstreams          []string `json:"upstreams,omitempty" desc:"Upstreams; absent authorized, [] none." maxItems:"32" sensitive:"false" position:"0"`
	Milestone          int64    `json:"milestone,omitempty" desc:"Milestone and all its children." min:"0" sensitive:"false" position:"0"`
	Label              string   `json:"label,omitempty" desc:"Issues that have this label." sensitive:"false" position:"0"`
	ActiveStaleAfter   string   `json:"active_stale_after,omitempty" desc:"Age till active is stale." sensitive:"false" position:"0"`
	After              int64    `json:"after,omitempty" desc:"Use returned newer page cursor." min:"0" sensitive:"false" position:"0"`
	Before             int64    `json:"before,omitempty" desc:"Use returned older page cursor." min:"0" sensitive:"false" position:"0"`
	Kind               string   `json:"kind,omitempty" desc:"manual/ci/milestone; milestones need explicit kind." sensitive:"false" position:"0"`
	Limit              int      `json:"limit,omitempty" desc:"Page size; use returned cursors." min:"1" max:"50" sensitive:"false" position:"0"`
	Query              string   `json:"query,omitempty" desc:"Search issue titles and bodies." sensitive:"false" position:"0"`
	Repo               string   `json:"repo,omitempty" desc:"Visible repository: name or upstream/organization/name." format:"repo" sensitive:"false" position:"0"`
	Stale              bool     `json:"stale,omitempty" desc:"Open issues exceeding stale window." sensitive:"false" position:"0"`
	StaleAfter         string   `json:"stale_after,omitempty" desc:"Age till issues go stale." sensitive:"false" position:"0"`
	State              string   `json:"state,omitempty" desc:"State; defaults to the service policy." sensitive:"false" position:"0"`
	WorkStatus         string   `json:"work_status,omitempty" desc:"todo active waiting review; observed landed/released." sensitive:"false" position:"0"`
}

type IssueLockArgs struct {
	Vendor   string   `json:"vendor,omitempty" desc:"Unverified worker vendor: claude/chatgpt/gemini/other." sensitive:"false" position:"0"`
	Release  bool     `json:"release,omitempty" desc:"Release; admin breaks need takeover." sensitive:"false" position:"0"`
	Repos    []string `json:"repos,omitempty" desc:"Extra repositories sustaining this lease." sensitive:"false" position:"0"`
	Branches []string `json:"branches,omitempty" desc:"Extra branches; elsewhere use canonical-repository:branch." sensitive:"false" position:"0"`
	Agent    string   `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Takeover bool     `json:"takeover,omitempty" desc:"Admin takeover with an audit reason." sensitive:"false" position:"0"`
	Host     string   `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`
	Account  string   `json:"account,omitempty" schema:"-" desc:"Display-only lowercase account mask, unverified: at most 24 characters with a 2–10 letter ending. CLI and bridge mask locally; direct calls send a mask." sensitive:"false" position:"0"`
	ID       int64    `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason   string   `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}

type IssueReopenArgs struct {
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}

type IssueUpdateArgs struct {
	Vendor        string  `json:"vendor,omitempty" desc:"Unverified worker vendor: claude/chatgpt/gemini/other." sensitive:"false" position:"0"`
	WaitingReason *string `json:"waiting_reason,omitempty" desc:"Waiting: one line, 1-40 chars." sensitive:"false" position:"0"`
	WaitingDetail *string `json:"waiting_detail,omitempty" desc:"More text beyond the reason." sensitive:"false" position:"0"`
	Agent         string  `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host          string  `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`

	Repo      *string  `json:"repo,omitempty" desc:"Visible issue repository; empty to clear." format:"repo" sensitive:"false" position:"0"`
	Branch    *string  `json:"branch,omitempty" desc:"Issue repository branch; empty to clear." sensitive:"false" position:"0"`
	Labels    []string `json:"labels,omitempty" desc:"Replace labels; six, 20 chars each." maxItems:"6" sensitive:"false" position:"0"`
	Milestone *int64   `json:"milestone,omitempty" desc:"Milestone ID or parent; zero clears." min:"0" sensitive:"false" position:"0"`
	Due       *string  `json:"due,omitempty" desc:"Milestone due YYYY-MM-DD; empty clears." sensitive:"false" position:"0"`

	Body             *string `json:"body,omitempty" desc:"Issue body, kept in full." sensitive:"false" position:"0"`
	ExpectedRevision *int64  `json:"expected_revision,omitempty" desc:"Require revision; else always apply." min:"1" sensitive:"false" position:"0"`
	ID               int64   `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Title            *string `json:"title,omitempty" desc:"Issue title for allowed callers." sensitive:"false" position:"0"`
	Upstream         *string `json:"upstream,omitempty" desc:"Upstream that owns this issue." sensitive:"false" position:"0"`
	WorkStatus       *string `json:"work_status,omitempty" desc:"Set todo, active, waiting, review." sensitive:"false" position:"0"`
	Reason           string  `json:"reason,omitempty" desc:"Audit why this was done." sensitive:"false" position:"0"`
}
