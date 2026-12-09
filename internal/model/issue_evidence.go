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
}

type MilestoneProgress struct {
	Issue
	Counts *IssueCounts `json:"counts,omitempty"`
}

type IssueWorkspace struct {
	Milestones []MilestoneProgress `json:"milestones"`
	Counts     IssueCounts         `json:"counts"`
	Unassigned IssueCounts         `json:"unassigned"`
}

// IssueFinished counts delivered open issues and their oldest update.
type IssueFinished struct {
	Count    int        `json:"count"`
	OldestAt *time.Time `json:"oldest_at,omitempty"`
}

func (c *IssueCounts) Add(v IssueCounts) {
	c.Open += v.Open
	c.Closed += v.Closed
	c.Todo += v.Todo
	c.Active += v.Active
	c.Waiting += v.Waiting
	c.Review += v.Review
	c.Landed += v.Landed
	c.Released += v.Released
	c.Stale += v.Stale
	c.StaleActive += v.StaleActive
	c.DeliveryIncomplete = c.DeliveryIncomplete || v.DeliveryIncomplete
}
