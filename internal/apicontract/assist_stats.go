package apicontract

import "github.com/oberthci/oberth/internal/model"

type RunHoldStatsArgs struct {
	Since string `json:"since,omitempty" default:"24h" desc:"Run-start window: 24h, 7d or 30d; creation for never-started runs." sensitive:"false" position:"0"`
	Repo  string `json:"repo,omitempty" format:"repo" desc:"Visible repository: bare name or upstream/organization/name." sensitive:"false" position:"0"`
}

type RunHoldStats struct {
	model.AssistStats
}
