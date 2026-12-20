package apicontract

import "github.com/oberthci/oberth/internal/model"

// RunHoldStatsArgs selects a creation window by default. A slash range uses
// the run start, and run selects one run from its start or creation.
type RunHoldStatsArgs struct {
	ID             string `json:"id,omitempty" desc:"Run ID or 8+ hex prefix." sensitive:"false" position:"0"`
	Until          string `json:"until,omitempty" desc:"Exclusive RFC3339 window end; defaults to server time." sensitive:"false" position:"0"`
	ExcludePlanted bool   `json:"exclude_planted,omitempty" desc:"Exclude hold generations marked as deliberate test failures." sensitive:"false" position:"0"`
	Since          string `json:"since,omitempty" desc:"24h (default), 7d, 30d or RFC3339; from/to selects by start." sensitive:"false" position:"0"`
	Repo           string `json:"repo,omitempty" format:"repo" desc:"Visible repo: name or upstream/org/name." sensitive:"false" position:"0"`
	Run            string `json:"run,omitempty" desc:"Run ID or prefix; replaces since." sensitive:"false" position:"0"`
}

type RunHoldStats struct {
	model.AssistStats
}
