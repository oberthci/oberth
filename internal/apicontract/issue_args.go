package apicontract

type IssueAppendArgs struct {
	ID     int64  `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Text   string `json:"text,omitempty" desc:"Choose the text used by this operation; omit it to use the service policy." required:"true" sensitive:"false" position:"0"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueCloseArgs struct {
	ID     int64  `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueCreateArgs struct {
	Labels    []string `json:"labels,omitempty" desc:"Replace labels with this set; an empty array clears them. At most six labels of 20 characters." maxItems:"6" sensitive:"false" position:"0"`
	Milestone *int64   `json:"milestone,omitempty" desc:"Assign a milestone or parent milestone; zero clears the link." min:"0" sensitive:"false" position:"0"`
	Due       *string  `json:"due,omitempty" desc:"Set a milestone due date as YYYY-MM-DD; an empty string clears it." sensitive:"false" position:"0"`

	Branch   string  `json:"branch,omitempty" desc:"Associate a manual issue with a branch in its repository." sensitive:"false" position:"0"`
	Kind     string  `json:"kind,omitempty" desc:"Create a manual issue by default, or a milestone." sensitive:"false" position:"0"`
	Repo     string  `json:"repo,omitempty" desc:"Associate a manual issue with a visible repository." format:"repo" sensitive:"false" position:"0"`
	Body     *string `json:"body,omitempty" desc:"Supply the complete issue body; it is never silently shortened." required:"true" sensitive:"false" position:"2"`
	Title    string  `json:"title,omitempty" desc:"Supply the issue title visible to callers authorized for this issue." required:"true" sensitive:"false" position:"1"`
	Upstream string  `json:"upstream,omitempty" desc:"Registered upstream owning the repository or issue." sensitive:"false" position:"0"`
	Reason   string  `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueDeleteArgs struct {
	ID     int64  `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueGetArgs struct {
	Activity         string `json:"activity,omitempty" desc:"Read branch activity in this duration: default 6h, maximum 24h, newest 50 rows." sensitive:"false" position:"0"`
	ActiveStaleAfter string `json:"active_stale_after,omitempty" desc:"Active-issue stale window; never changes locks." sensitive:"false" position:"0"`
	ID               int64  `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	StaleAfter       string `json:"stale_after,omitempty" desc:"General stale window for issue observations." sensitive:"false" position:"0"`
}

type IssueGetManyArgs struct {
	ActiveStaleAfter string  `json:"active_stale_after,omitempty" desc:"Active-issue stale window; never changes locks." sensitive:"false" position:"0"`
	IDs              []int64 `json:"ids,omitempty" desc:"Read the requested positive issue IDs in order; each result remains an independently complete row." required:"true" maxItems:"50" minItems:"1" sensitive:"false" position:"1"`
	StaleAfter       string  `json:"stale_after,omitempty" desc:"General stale window for issue observations." sensitive:"false" position:"0"`
}

type IssueListArgs struct {
	WorkspaceMilestone int64    `json:"workspace_milestone,omitempty" desc:"With workspace, read progress only for this milestone." min:"0" sensitive:"false" position:"0"`
	Workspace          bool     `json:"workspace,omitempty" desc:"Include milestone progress and omit milestone records from the issue rows." sensitive:"false" position:"0"`
	Unassigned         bool     `json:"unassigned,omitempty" desc:"Show issues without a milestone." sensitive:"false" position:"0"`
	Upstreams          []string `json:"upstreams,omitempty" desc:"Select issues under these upstream names; omission includes every authorized upstream and an empty list none." maxItems:"32" sensitive:"false" position:"0"`
	Milestone          int64    `json:"milestone,omitempty" desc:"Filter by milestone, including issues in its child milestones; zero omits this filter." min:"0" sensitive:"false" position:"0"`
	Label              string   `json:"label,omitempty" desc:"Filter by one normalized label." sensitive:"false" position:"0"`
	ActiveStaleAfter   string   `json:"active_stale_after,omitempty" desc:"Active-issue stale window; never changes locks." sensitive:"false" position:"0"`
	After              int64    `json:"after,omitempty" desc:"Continue a newer page using the newer-page cursor from the preceding reply." min:"0" sensitive:"false" position:"0"`
	Before             int64    `json:"before,omitempty" desc:"Older-page record-ID cursor from the reply." min:"0" sensitive:"false" position:"0"`
	Kind               string   `json:"kind,omitempty" desc:"Choose manual, ci or milestone; milestones are excluded unless explicitly requested." sensitive:"false" position:"0"`
	Limit              int      `json:"limit,omitempty" desc:"Page size; continue with the returned cursor." min:"1" max:"50" sensitive:"false" position:"0"`
	Query              string   `json:"query,omitempty" desc:"Search the authorized issue metadata before pagination." sensitive:"false" position:"0"`
	Repo               string   `json:"repo,omitempty" desc:"Visible repository: bare name or upstream/organization/name." format:"repo" sensitive:"false" position:"0"`
	Stale              bool     `json:"stale,omitempty" desc:"List only open issues left unchanged for their whole stale window." sensitive:"false" position:"0"`
	StaleAfter         string   `json:"stale_after,omitempty" desc:"General stale window for issue observations." sensitive:"false" position:"0"`
	State              string   `json:"state,omitempty" desc:"Choose the state used by this operation; omit it to use the service policy." sensitive:"false" position:"0"`
	WorkStatus         string   `json:"work_status,omitempty" desc:"Filter by todo, active, waiting, review, landed or released; delivery states are observed." sensitive:"false" position:"0"`
}

type IssueLockArgs struct {
	Host    string `json:"host,omitempty" schema:"-" desc:"Unverified display-only short hostname, at most 40 ASCII letters, digits, hyphens or underscores." sensitive:"false" position:"0"`
	Account string `json:"account,omitempty" schema:"-" desc:"Unverified display-only lowercase account mask, at most 24 characters with a 2–10 letter ending. CLI and bridge mask an address locally; direct server calls must supply a mask." sensitive:"false" position:"0"`
	ID      int64  `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason  string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueReopenArgs struct {
	ID     int64  `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Reason string `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}

type IssueUpdateArgs struct {
	Repo      *string  `json:"repo,omitempty" desc:"Associate the issue with a visible repository; empty clears it." format:"repo" sensitive:"false" position:"0"`
	Branch    *string  `json:"branch,omitempty" desc:"Set the branch in the issue repository; empty clears it." sensitive:"false" position:"0"`
	Labels    []string `json:"labels,omitempty" desc:"Replace labels with this set; an empty array clears them. At most six labels of 20 characters." maxItems:"6" sensitive:"false" position:"0"`
	Milestone *int64   `json:"milestone,omitempty" desc:"Assign a milestone or parent milestone; zero clears the link." min:"0" sensitive:"false" position:"0"`
	Due       *string  `json:"due,omitempty" desc:"Set a milestone due date as YYYY-MM-DD; an empty string clears it." sensitive:"false" position:"0"`

	Body             *string `json:"body,omitempty" desc:"Supply the complete issue body; it is never silently shortened." sensitive:"false" position:"0"`
	ExpectedRevision *int64  `json:"expected_revision,omitempty" desc:"Require this current issue revision before changing it; omit for an unconditional authorized update." min:"1" sensitive:"false" position:"0"`
	ID               int64   `json:"id,omitempty" desc:"The returned integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
	Title            *string `json:"title,omitempty" desc:"Supply the issue title visible to callers authorized for this issue." sensitive:"false" position:"0"`
	Upstream         *string `json:"upstream,omitempty" desc:"Registered upstream owning the repository or issue." sensitive:"false" position:"0"`
	WorkStatus       *string `json:"work_status,omitempty" desc:"Set the issue work state independently of its open or closed state." sensitive:"false" position:"0"`
	Reason           string  `json:"reason,omitempty" desc:"Audit reason for this action." sensitive:"false" position:"0"`
}
