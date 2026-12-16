package model

// HoldCounts separates offer, opening and repair observations for one run.
type HoldCounts struct {
	Offered         int `json:"offered"`
	Opened          int `json:"opened"`
	RepairAttempted int `json:"repair_attempted"`
	Resumed         int `json:"resumed"`
	Passed          int `json:"passed"`
}
