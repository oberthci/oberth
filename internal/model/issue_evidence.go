package model

import "time"

// IssueActivity is a read-time observation, never part of a stored issue.
type IssueActivity struct {
	Time        time.Time `json:"time"`
	Kind        string    `json:"kind"`
	Summary     string    `json:"summary"`
	Status      string    `json:"status"`
	Actor       string    `json:"actor,omitempty"`
	RunID       string    `json:"run_id,omitempty"`
	PromotionID string    `json:"promotion_id,omitempty"`
	Calls       uint64    `json:"calls,omitempty"`
}

// AgentsOnline counts connections with an MCP call in the last two minutes.
type AgentsOnline struct {
	Count    int            `json:"count"`
	ByVendor map[string]int `json:"by_vendor"`
	ByActor  map[string]int `json:"by_actor"`
}
