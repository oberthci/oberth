package apicontract

type IssueTimelineArgs struct {
	ID int64 `json:"id,omitempty" desc:"Parent milestone integer issue ID." required:"true" min:"1" sensitive:"false" position:"1" flag:"-"`
}

// IssueTimeline is a read-only projection of scoped issues. Dates are inclusive UTC days.
type IssueTimeline struct {
	RefreshSeconds int64          `json:"refresh_seconds"`
	Parent         TimelineSpan   `json:"parent"`
	Today          string         `json:"today"`
	Bands          []TimelineSpan `json:"bands"`
	Lanes          []TimelineLane `json:"lanes"`
}

type TimelineSpan struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Start string `json:"start"`
	Due   string `json:"due"`
}

type TimelineLane struct {
	Owner  string          `json:"owner"`
	Issues []TimelineIssue `json:"issues"`
}

type TimelineIssue struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Repo      string `json:"repo"`
	Milestone int64  `json:"milestone"`
	State     string `json:"state"`
	Overdue   bool   `json:"overdue"`
}
