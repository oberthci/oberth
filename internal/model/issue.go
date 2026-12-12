package model

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"
)

// IssueKind distinguishes authored issues from CI observations.
type IssueKind string

const (
	IssueManual    IssueKind = "manual"
	IssueCI        IssueKind = "ci"
	IssueMilestone IssueKind = "milestone"
)

func (v IssueKind) Valid() bool { return v == IssueManual || v == IssueCI || v == IssueMilestone }

// IssueState is the durable open/closed state, separate from work status.
type IssueState string

const (
	IssueOpen   IssueState = "open"
	IssueClosed IssueState = "closed"
)

func (v IssueState) Valid() bool { return v == IssueOpen || v == IssueClosed }

type IssueWorkStatus string

const (
	IssueTodo    IssueWorkStatus = "todo"
	IssueActive  IssueWorkStatus = "active"
	IssueWaiting IssueWorkStatus = "waiting"
	IssueReview  IssueWorkStatus = "review"
)

func (v IssueWorkStatus) Valid() bool {
	return v == IssueTodo || v == IssueActive || v == IssueWaiting || v == IssueReview
}

// ValidFilter includes observed delivery states without making them writable.
func (v IssueWorkStatus) ValidFilter() bool {
	return v.Valid() || v == "landed" || v == "released"
}

// Issue is the public issue record. Stale, Lock, Delivery and Activity are read observations;
// observing them never changes revision, lock expiry or timestamps.
type Issue struct {
	Next string `json:"next,omitempty"`
	// ReleasedIn records the release accepted by an explicit code link.
	ReleasedIn    string          `json:"released_in,omitempty"`
	View          string          `json:"view,omitempty"`
	WaitingReason string          `json:"waiting_reason,omitempty"`
	WaitingDetail string          `json:"waiting_detail,omitempty"`
	ReopenedAt    *time.Time      `json:"reopened_at,omitempty"`
	Delivery      string          `json:"delivery,omitempty"`
	Activity      []IssueActivity `json:"activity,omitempty"`
	// Author is the native creator or immutable source attribution on imported issues.
	// Closer and SourceClosedAt are immutable source attribution.
	SourceClosedAt         *time.Time             `json:"source_closed_at,omitempty"`
	Imported               *IssueImportSource     `json:"imported,omitempty"`
	Author                 string                 `json:"author,omitempty"`
	Closer                 string                 `json:"closer,omitempty"`
	History                []IssueHistory         `json:"history,omitempty"`
	Labels                 []string               `json:"labels,omitempty"`
	MilestoneSummary       *IssueMilestoneSummary `json:"milestone_summary,omitempty"`
	MilestoneSummaryReason string                 `json:"milestone_summary_reason,omitempty"`
	Milestone              *int64                 `json:"milestone,omitempty"`
	Due                    string                 `json:"due,omitempty"`
	ID                     int64                  `json:"id"`
	Revision               int64                  `json:"revision"`
	Kind                   IssueKind              `json:"kind"`
	Title                  string                 `json:"title"`
	Body                   string                 `json:"body"`
	State                  IssueState             `json:"state"`
	WorkStatus             IssueWorkStatus        `json:"work_status"`
	Upstream               string                 `json:"upstream"`
	Repo                   string                 `json:"repo"`
	Branch                 string                 `json:"branch"`
	Occurrences            int64                  `json:"occurrences"`
	CIOrigin               string                 `json:"ci_origin"`
	CIWorkID               string                 `json:"ci_work_id"`
	Stale                  bool                   `json:"stale"`
	LastWorker             *IssueLock             `json:"last_worker,omitempty"`
	Lock                   *IssueLock             `json:"lock"`
	CreatedAt              time.Time              `json:"created_at"`
	UpdatedAt              time.Time              `json:"updated_at"`
	ClosedAt               *time.Time             `json:"closed_at"`
}

func (v Issue) Clone() Issue {
	v.MilestoneSummary = copyPointer(v.MilestoneSummary)
	if v.MilestoneSummary != nil {
		v.MilestoneSummary.Counts = copyPointer(v.MilestoneSummary.Counts)
		if c := v.MilestoneSummary.Counts; c != nil {
			c.Views = maps.Clone(c.Views)
			c.LeaseAgents = slices.Clone(c.LeaseAgents)
		}
	}
	v.Activity = slices.Clone(v.Activity)
	v.Imported = copyPointer(v.Imported)
	v.SourceClosedAt = copyPointer(v.SourceClosedAt)
	v.History = slices.Clone(v.History)
	v.Labels = slices.Clone(v.Labels)
	v.Milestone = copyPointer(v.Milestone)
	v.Lock = v.Lock.Clone()
	v.LastWorker = v.LastWorker.Clone()
	v.ClosedAt = copyPointer(v.ClosedAt)
	v.ReopenedAt = copyPointer(v.ReopenedAt)
	return v
}

// IssueLock is an explicitly acquired coordination lock.
type IssueLock struct {
	RunStep     string     `json:"-"`
	RunActivity time.Time  `json:"-"`
	Migrated    bool       `json:"migrated,omitempty"`
	SessionRef  string     `json:"lease_session,omitempty" schema:"-"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	Repos       []string   `json:"repos,omitempty"`
	Branches    []string   `json:"branches,omitempty"`
	Agent       string     `json:"agent,omitempty"`
	RunID       string     `json:"run_id,omitempty"`
	RunState    string     `json:"run_state,omitempty"`
	RunLive     bool       `json:"run_live,omitempty"`
	SecondsLeft int64      `json:"seconds_left,omitempty"`
	Owner       string     `json:"owner"`
	AcquiredAt  time.Time  `json:"acquired_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	Vendor      string     `json:"vendor,omitempty"`
	Host        string     `json:"host,omitempty"`
	Account     string     `json:"account,omitempty"`
}

// IssueWindows are one read's stale windows: Active for active issues,
// General for every other work status. A zero window marks nothing stale.
type IssueWindows struct {
	General time.Duration
	Active  time.Duration
}

// Stale reports whether an open issue has gone unchanged for its whole
// window at now. It is computed on every read and never stored; the store's
// list query applies the same rule to count and filter.
func (w IssueWindows) Stale(v Issue, now time.Time) bool {
	if v.WorkStatus == IssueActive {
		if v.Lock != nil {
			return v.State == IssueOpen && v.Lock.Stale(now)
		}
		if v.LastWorker != nil {
			return v.State == IssueOpen && v.LastWorker.Stale(now)
		}
	}
	window := w.General
	if v.WorkStatus == IssueActive || v.Delivery == "landed" || v.Delivery == "released" {
		window = w.Active
	}
	return window > 0 && v.State == IssueOpen && !now.Before(v.UpdatedAt.Add(window))
}

// IssueCounts are a list's totals: open and closed issues and, among the
// open ones, each work status and the stale ones.
type IssueCounts struct {
	Views              map[string]int `json:"views,omitempty"`
	Agents             int            `json:"agents,omitempty"`
	LeaseAgents        []string       `json:"-"`
	Working            int            `json:"working,omitempty"`
	DeliveryIncomplete bool           `json:"-"`
	Landed             int            `json:"landed,omitempty" nullable:"true"`
	Released           int            `json:"released,omitempty" nullable:"true"`
	Open               int            `json:"open"`
	Closed             int            `json:"closed"`
	Todo               int            `json:"todo"`
	Active             int            `json:"active"`
	Waiting            int            `json:"waiting"`
	Review             int            `json:"review"`
	Stale              int            `json:"stale"`
	StaleActive        int            `json:"stale_active,omitempty"`
}

// MarshalJSON writes the delivery counts as null while delivery is unknown
// and omits them at zero.
func (v IssueCounts) MarshalJSON() ([]byte, error) {
	type counts IssueCounts
	delivery := func(n int) json.RawMessage {
		switch {
		case v.DeliveryIncomplete:
			return json.RawMessage("null")
		case n == 0:
			return nil
		}
		return json.RawMessage(strconv.Itoa(n))
	}
	return json.Marshal(struct {
		counts
		Landed   json.RawMessage `json:"landed,omitempty"`
		Released json.RawMessage `json:"released,omitempty"`
	}{counts(v), delivery(v.Landed), delivery(v.Released)})
}

func (l *IssueLock) Clone() *IssueLock {
	if l == nil {
		return nil
	}
	out := *l
	out.Repos = slices.Clone(l.Repos)
	out.Branches = slices.Clone(l.Branches)
	out.EndedAt = copyPointer(l.EndedAt)
	return &out
}
