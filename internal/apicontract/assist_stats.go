package apicontract

import "github.com/oberthci/oberth/internal/model"

// RunHoldStatsArgs selects runs by start (creation if never started): a rolling
// window, an RFC3339 start with an optional /end, or one run.
type RunHoldStatsArgs struct {
	Since string `json:"since,omitempty" default:"24h" desc:"24h, 7d, 30d or RFC3339 from[/to]." sensitive:"false" position:"0"`
	Repo  string `json:"repo,omitempty" format:"repo" desc:"Visible repo: name or upstream/org/name." sensitive:"false" position:"0"`
	Run   string `json:"run,omitempty" desc:"Run ID or prefix; replaces since." sensitive:"false" position:"0"`
}

type RunHoldStats struct {
	model.AssistStats
}
