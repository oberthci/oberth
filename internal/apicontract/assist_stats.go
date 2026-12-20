package apicontract

import "github.com/oberthci/oberth/internal/model"

// RunHoldStatsArgs selects runs by start, or creation if never started.
type RunHoldStatsArgs struct {
	View           string `json:"view,omitempty" desc:"summary (default) or full to add repository, repaired-run and per-agent rows, each other release reason and metric definitions." sensitive:"false" position:"0"`
	ID             string `json:"id,omitempty" desc:"Run ID or 8+ hex prefix; keeps line history." sensitive:"false" position:"0"`
	Until          string `json:"until,omitempty" desc:"Exclusive RFC3339 window end; defaults to server time." sensitive:"false" position:"0"`
	ExcludePlanted bool   `json:"exclude_planted,omitempty" desc:"Exclude hold generations marked as deliberate test failures." sensitive:"false" position:"0"`
	Since          string `json:"since,omitempty" desc:"Run start: 24h (default), 7d, 30d, RFC3339 or from/to." sensitive:"false" position:"0"`
	Repo           string `json:"repo,omitempty" format:"repo" desc:"Visible repo: name or upstream/org/name." sensitive:"false" position:"0"`
	Run            string `json:"run,omitempty" desc:"Run ID or prefix; replaces since, incompatible with until." sensitive:"false" position:"0"`
}

type RunHoldStats struct {
	model.AssistStats
}
