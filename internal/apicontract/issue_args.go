package apicontract

type IssueAppendArgs struct {
	Verification string `json:"verification,omitempty" desc:"Confirm or reject with this note." sensitive:"false" position:"0"`

	Agent string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host  string `json:"host,omitempty" desc:"Unverified lease host; 40 ASCII max" sensitive:"false" position:"0"`

	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Text   string `json:"text,omitempty" desc:"Text for the session append." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type IssueCloseArgs struct {
	Agent  string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host   string `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason. Required to override verification." sensitive:"false" position:"0"`
}

type IssueCreateArgs struct {
	VerifyLive bool `json:"verify_live,omitempty" desc:"Verify the fix after release." sensitive:"false" position:"0"`

	Priority   *string  `json:"priority,omitempty" desc:"high, medium, low or backlog; default medium." sensitive:"false" position:"0"`
	Labels     []string `json:"labels,omitempty" desc:"Replace labels; six, 20 chars each." maxItems:"6" sensitive:"false" position:"0"`
	Milestones []int64  `json:"milestones,omitempty" desc:"IDs; milestones allow at most one parent." maxItems:"4096" sensitive:"false" position:"0"`
	Due        *string  `json:"due,omitempty" desc:"Milestone due YYYY-MM-DD; empty clears." sensitive:"false" position:"0"`

	Branch     string  `json:"branch,omitempty" desc:"Repository branch of manual issue." sensitive:"false" position:"0"`
	Kind       string  `json:"kind,omitempty" desc:"manual by default, or milestone." sensitive:"false" position:"0"`
	Repo       string  `json:"repo,omitempty" desc:"Repo for a manual issue." format:"repo" sensitive:"false" position:"0"`
	Body       *string `json:"body,omitempty" desc:"Issue body, kept in full." required:"true" sensitive:"false" position:"2"`
	ShortTitle string  `json:"short_title,omitempty" desc:"One line; max 60; blank clears." sensitive:"false" position:"0"`
	Title      string  `json:"title,omitempty" desc:"Issue title for allowed callers." required:"true" sensitive:"false" position:"1"`
	Upstream   string  `json:"upstream,omitempty" desc:"Upstream that owns this issue." sensitive:"false" position:"0"`
	Reason     string  `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`

	Owner string `json:"owner,omitempty" desc:"Uplink name or agent label." sensitive:"false" position:"0"`
}

type IssueDeleteArgs struct {
	Agent  string `json:"agent,omitempty" desc:"Unverified label; 24 ASCII max" sensitive:"false" position:"0"`
	Host   string `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type IssueGetArgs struct {
	Activity string `json:"activity,omitempty" desc:"Branch 6h/24h; all: last 50 issue events." sensitive:"false" position:"0"`
	ID       int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
}

type IssueGetManyArgs struct {
	IDs []int64 `json:"ids,omitempty" desc:"Read positive IDs in order." required:"true" maxItems:"50" minItems:"1" sensitive:"false" position:"1"`
}

type IssueListArgs struct {
	AwaitingVerification bool `json:"awaiting_verification,omitempty" desc:"Only fixes awaiting live checks." sensitive:"false" position:"0"`

	MatchingMilestones bool     `json:"matching_milestones,omitempty" desc:"Only milestones with matching issues." sensitive:"false" position:"0"`
	MilestoneState     string   `json:"milestone_state,omitempty" desc:"Panel state: open or closed." sensitive:"false" position:"0"`
	MilestoneQuery     string   `json:"milestone_query,omitempty" desc:"Match milestone names in panel." sensitive:"false" position:"0"`
	MilestoneLimit     int      `json:"milestone_limit,omitempty" desc:"Panel size; use 20 normally." min:"1" max:"50" sensitive:"false" position:"0"`
	MilestoneBefore    int64    `json:"milestone_before,omitempty" desc:"Older panel cursor; keep filters." min:"0" sensitive:"false" position:"0"`
	MilestoneAfter     int64    `json:"milestone_after,omitempty" desc:"Newer panel cursor; keep filters." min:"0" sensitive:"false" position:"0"`
	Priority           string   `json:"priority,omitempty" desc:"High, medium, low, backlog; comma separates. Use none for no selection." sensitive:"false" position:"0"`
	Milestones         []int64  `json:"milestones,omitempty" desc:"Milestone IDs and their children together." maxItems:"4096" sensitive:"false" position:"0"`
	View               string   `json:"view,omitempty" desc:"open (default), in-progress, idle, backlog or closed." sensitive:"false" position:"0"`
	WorkspaceMilestone int64    `json:"workspace_milestone,omitempty" desc:"Read progress for this milestone." min:"0" sensitive:"false" position:"0"`
	Workspace          bool     `json:"workspace,omitempty" desc:"Include milestone panel and counts." sensitive:"false" position:"0"`
	Unassigned         bool     `json:"unassigned,omitempty" desc:"Issues with no milestone set." sensitive:"false" position:"0"`
	Upstreams          []string `json:"upstreams,omitempty" desc:"Upstreams; absent authorized, [] none." maxItems:"32" sensitive:"false" position:"0"`
	Milestone          int64    `json:"milestone,omitempty" desc:"Milestone and all its children." min:"0" sensitive:"false" position:"0"`
	Labels             []string `json:"label,omitempty" desc:"Every label part must match; repeat." sensitive:"false" position:"0"`
	Agent              string   `json:"agent,omitempty" desc:"Part of a live or last agent@host." sensitive:"false" position:"0"`
	After              int64    `json:"after,omitempty" desc:"Use the newer page cursor." min:"0" sensitive:"false" position:"0"`
	Before             int64    `json:"before,omitempty" desc:"Use the older page cursor." min:"0" sensitive:"false" position:"0"`
	Kind               string   `json:"kind,omitempty" desc:"manual/ci/milestone; milestones need explicit kind." sensitive:"false" position:"0"`
	Limit              int      `json:"limit,omitempty" desc:"Page size (default 50); use the returned cursors." min:"1" max:"50" sensitive:"false" position:"0"`
	Query              string   `json:"query,omitempty" desc:"All words in ID, titles, body, repo or labels." sensitive:"false" position:"0"`
	Repo               string   `json:"repo,omitempty" desc:"Repo name or full path." format:"repo" sensitive:"false" position:"0"`
	State              string   `json:"state,omitempty" desc:"Issue state; use service defaults." sensitive:"false" position:"0"`

	Owner string `json:"owner,omitempty" desc:"Match the intended owner exactly." sensitive:"false" position:"0"`
}

type IssueLockArgs struct {
	Vendor   string   `json:"vendor,omitempty" desc:"claude chatgpt gemini or other" sensitive:"false" position:"0"`
	Release  bool     `json:"release,omitempty" desc:"Release; use takeover for admin." sensitive:"false" position:"0"`
	Repos    []string `json:"repos,omitempty" desc:"Repos that keep this lease." sensitive:"false" position:"0"`
	Branches []string `json:"branches,omitempty" desc:"Extra branches; use repo:branch outside." sensitive:"false" position:"0"`
	Agent    string   `json:"agent,omitempty" desc:"Unverified tag; 24 ASCII max" sensitive:"false" position:"0"`
	Takeover bool     `json:"takeover,omitempty" desc:"Admin takeover needs a reason." sensitive:"false" position:"0"`
	Host     string   `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`
	Account  string   `json:"account,omitempty" schema:"-" desc:"Display-only lowercase account mask, unverified: at most 24 characters with a 2–10 letter ending. CLI and bridge mask locally; direct calls send a mask." sensitive:"false" position:"0"`
	ID       int64    `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason   string   `json:"reason,omitempty" desc:"Why we did the edit." sensitive:"false" position:"0"`
}

type IssueReopenArgs struct {
	ID     int64  `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Why, for the audit log." sensitive:"false" position:"0"`
}

type IssueUpdateArgs struct {
	VerifyLive *bool `json:"verify_live,omitempty" desc:"Only creators or admins can enable verification." sensitive:"false" position:"0"`

	Priority *string `json:"priority,omitempty" desc:"high, medium, low or backlog; omitted preserves." sensitive:"false" position:"0"`
	Vendor   string  `json:"vendor,omitempty" desc:"claude chatgpt gemini or other" sensitive:"false" position:"0"`

	Agent string `json:"agent,omitempty" desc:"Unverified tag; 24 ASCII max" sensitive:"false" position:"0"`
	Host  string `json:"host,omitempty" desc:"Unverified host; 40 ASCII max" sensitive:"false" position:"0"`

	Repo             *string  `json:"repo,omitempty" desc:"Repo; blank will clear it." format:"repo" sensitive:"false" position:"0"`
	Branch           *string  `json:"branch,omitempty" desc:"Branch; blank will clear it." sensitive:"false" position:"0"`
	Labels           []string `json:"labels,omitempty" desc:"Labels max six; 20 chars." maxItems:"6" sensitive:"false" position:"0"`
	Milestones       []int64  `json:"milestones,omitzero" nullable:"true" desc:"IDs; [] clears and null preserves." maxItems:"4096" sensitive:"false" position:"0"`
	AddMilestones    []int64  `json:"add_milestones,omitempty" desc:"Add these IDs to memberships." maxItems:"4096" sensitive:"false" position:"0"`
	RemoveMilestones []int64  `json:"remove_milestones,omitempty" desc:"Drop these IDs from memberships." maxItems:"4096" sensitive:"false" position:"0"`
	Due              *string  `json:"due,omitempty" desc:"Due YYYY-MM-DD; blank clears it." sensitive:"false" position:"0"`

	Body               *string `json:"body,omitempty" desc:"Issue body kept in full." sensitive:"false" position:"0"`
	ExpectedBodySHA256 *string `json:"expected_body_sha256,omitempty" desc:"Match current body SHA-256 in hex." sensitive:"false" position:"0"`
	ExpectedRevision   *int64  `json:"expected_revision,omitempty" desc:"Match rev; omit for any." min:"1" sensitive:"false" position:"0"`
	ID                 int64   `json:"id,omitempty" desc:"Use an integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	ShortTitle         *string `json:"short_title,omitempty" desc:"One line; max 60; blank clears." sensitive:"false" position:"0"`
	Title              *string `json:"title,omitempty" desc:"Set a new issue title." sensitive:"false" position:"0"`
	Upstream           *string `json:"upstream,omitempty" desc:"The upstream for this issue." sensitive:"false" position:"0"`

	Reason string `json:"reason,omitempty" desc:"Why we did the edit." sensitive:"false" position:"0"`

	Owner *string `json:"owner,omitempty" desc:"Uplink or label. Blank clears." sensitive:"false" position:"0"`
}
