package model

import (
	"slices"
	"strings"
	"time"
)

// IssueActivityLimit bounds the latest-event window shared by storage and readers.
const IssueActivityLimit = 50

// IssueActivity is a read-time observation, never part of a stored issue.
type IssueActivity struct {
	ReleaseTag  string    `json:"release_tag,omitempty"`
	Time        time.Time `json:"time"`
	Kind        string    `json:"kind"`
	Summary     string    `json:"summary"`
	Status      string    `json:"status"`
	Actor       string    `json:"actor,omitempty"`
	RunID       string    `json:"run_id,omitempty"`
	PromotionID string    `json:"promotion_id,omitempty"`
	Calls       uint64    `json:"calls,omitempty"`
}

// IssueActivityText bounds a one-line preview without changing the source text.
func IssueActivityText(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > 120 {
		return string(runes[:117]) + "..."
	}
	return string(runes)
}

// AgentsOnline counts distinct live claims by identity and agent label (and host).
// Recent traffic is reported separately as activity.
type AgentsOnline struct {
	Rows     []OnlineAgent  `json:"rows,omitempty"`
	Count    int            `json:"count"`
	ByVendor map[string]int `json:"by_vendor"`
}

// IssueMilestoneSummary is authorized read-time progress for an issue detail.
type IssueMilestoneSummary struct {
	ShortTitle string       `json:"short_title,omitempty"`
	ID         int64        `json:"id"`
	Title      string       `json:"title"`
	Counts     *IssueCounts `json:"counts,omitempty"`
}

type MilestoneProgress struct {
	Issue
	Counts       *IssueCounts `json:"counts,omitempty"`
	LastClosedAt *time.Time   `json:"last_closed_at,omitempty"`
}

// ObserveClosedAt retains the latest child closure independently of later edits.
func (m *MilestoneProgress) ObserveClosedAt(at *time.Time) {
	if at != nil && (m.LastClosedAt == nil || at.After(*m.LastClosedAt)) {
		m.LastClosedAt = new(*at)
	}
}

type IssueWorkspace struct {
	Total      int                 `json:"total"`
	Offset     int                 `json:"offset"`
	Before     int64               `json:"before,omitempty"`
	After      int64               `json:"after,omitempty"`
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
	if v.Views != nil {
		next := map[string]int{}
		for k, n := range c.Views {
			next[k] = n
		}
		for k, n := range v.Views {
			next[k] += n
		}
		c.Views = next
	}
	for _, key := range v.LeaseAgents {
		c.AddAgent(key)
	}
	c.Working += v.Working
	c.High += v.High
	c.Medium += v.Medium
	c.Low += v.Low
	c.Open += v.Open
	c.Closed += v.Closed
	c.Blocked += v.Blocked
	c.Idle += v.Idle
	c.Backlog += v.Backlog
	c.Review += v.Review
	c.Merged += v.Merged
	c.Released += v.Released
	c.DeliveryIncomplete = c.DeliveryIncomplete || v.DeliveryIncomplete
}

func (c *IssueCounts) AddAgent(key string) {
	if slices.Contains(c.LeaseAgents, key) {
		return
	}
	c.LeaseAgents = append(slices.Clone(c.LeaseAgents), key)
	c.Agents = len(c.LeaseAgents)
}
