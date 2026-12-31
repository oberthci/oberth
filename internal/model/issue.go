package model

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"maps"
	"slices"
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

// IssueState is the durable open/closed state, separate from observed list views.
type IssueState string

const (
	IssueOpen   IssueState = "open"
	IssueClosed IssueState = "closed"
)

func (v IssueState) Valid() bool { return v == IssueOpen || v == IssueClosed }

// Issue is the public issue record. View, Lock, Delivery and Activity are read observations;
// observing them never changes revision, lock expiry or timestamps.
type Issue struct {
	stepmodel.ReviewPage
	Priority IssuePriority       `json:"priority"`
	RunAgent string              `json:"-"`
	RunID    string              `json:"-"`
	RunLive  bool                `json:"-"`
	Next     *stepmodel.NextStep `json:"next,omitempty"`

	VerifyLive           bool               `json:"verify_live,omitempty"`
	AwaitingVerification *IssueVerification `json:"awaiting_verification,omitempty"`

	// ReleasedIn records the release accepted by an explicit code link.
	ReleasedIn     string     `json:"released_in,omitempty"`
	Agent          string     `json:"agent,omitempty"`
	Host           string     `json:"host,omitempty"`
	LeaseExpiresAt *time.Time `json:"lease_expires_at,omitempty"`
	LeaseSeconds   int64      `json:"lease_seconds,omitempty"`
	WorkedSeconds  int64      `json:"worked_seconds,omitempty"`
	IdleSince      *time.Time `json:"idle_since,omitempty"`
	ClosedBy       string     `json:"closed_by,omitempty"`
	View           string     `json:"view,omitempty"`

	ReopenedAt *time.Time      `json:"reopened_at,omitempty"`
	Delivery   string          `json:"delivery,omitempty"`
	Activity   []IssueActivity `json:"activity,omitempty"`
	Agents     *AgentsOnline   `json:"agents,omitempty"`
	// Owner routes notifications independently of the current worker.
	Owner string `json:"owner,omitempty"`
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
	Milestones             []int64                `json:"milestones,omitempty"`
	Due                    string                 `json:"due,omitempty"`
	ID                     int64                  `json:"id"`
	Revision               int64                  `json:"revision"`
	Kind                   IssueKind              `json:"kind"`
	ShortTitle             string                 `json:"short_title,omitempty"`
	Title                  string                 `json:"title"`
	Body                   string                 `json:"body"`
	State                  IssueState             `json:"state"`

	Upstream    string     `json:"upstream"`
	Repo        string     `json:"repo"`
	Branch      string     `json:"branch"`
	Occurrences int64      `json:"occurrences"`
	CIOrigin    string     `json:"ci_origin"`
	CIWorkID    string     `json:"ci_work_id"`
	LastWorker  *IssueLock `json:"last_worker,omitempty"`
	Lock        *IssueLock `json:"lock"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	ClosedAt    *time.Time `json:"closed_at"`
}

func (v Issue) Clone() Issue {
	v.Reviews = slices.Clone(v.Reviews)
	v.Next = v.Next.Clone()
	v.AwaitingVerification = copyPointer(v.AwaitingVerification)
	v.LeaseExpiresAt = copyPointer(v.LeaseExpiresAt)
	v.IdleSince = copyPointer(v.IdleSince)
	v.MilestoneSummary = copyPointer(v.MilestoneSummary)
	if v.MilestoneSummary != nil {
		v.MilestoneSummary.Counts = copyPointer(v.MilestoneSummary.Counts)
		if c := v.MilestoneSummary.Counts; c != nil {
			c.Views = maps.Clone(c.Views)
			c.Priorities = maps.Clone(c.Priorities)
			c.Owners = maps.Clone(c.Owners)
			c.LeaseAgents = slices.Clone(c.LeaseAgents)
		}
	}
	v.Activity = slices.Clone(v.Activity)
	v.Agents = copyPointer(v.Agents)
	if v.Agents != nil {
		v.Agents.ByVendor = maps.Clone(v.Agents.ByVendor)
		v.Agents.Rows = slices.Clone(v.Agents.Rows)
		for i := range v.Agents.Rows {
			row := &v.Agents.Rows[i]
			row.Issues = slices.Clone(row.Issues)
			row.LastAction = copyPointer(row.LastAction)
		}
	}
	v.Imported = copyPointer(v.Imported)
	v.SourceClosedAt = copyPointer(v.SourceClosedAt)
	v.History = slices.Clone(v.History)
	v.Labels = slices.Clone(v.Labels)
	v.Milestones = slices.Clone(v.Milestones)
	v.Lock = v.Lock.Clone()
	v.LastWorker = v.LastWorker.Clone()
	v.ClosedAt = copyPointer(v.ClosedAt)
	v.ReopenedAt = copyPointer(v.ReopenedAt)
	return v
}

// IssueLock is an explicitly acquired coordination lock.
type IssueLock struct {
	// FromPush records how this lease was acquired, independently of any current run.
	FromPush bool `json:"-"`

	// AgentRun carries the newest visible run for the claimant session.
	AgentRun *IssueLeaseRun `json:"-"`

	// Merged marks an end that a landing proves. It is observed on read and never stored.
	Merged bool `json:"-"`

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

// IssueCounts are a list's totals: open and closed issues and, among the
// open ones, each derived view.
type IssueCounts struct {
	Owners      map[string]int `json:"owners,omitempty"`
	Priorities  map[string]int `json:"priorities"`
	High        int            `json:"-"`
	Medium      int            `json:"-"`
	Low         int            `json:"-"`
	Views       map[string]int `json:"views,omitempty"`
	Agents      int            `json:"-"`
	LeaseAgents []string       `json:"-"`
	Open        int            `json:"-"`
	Closed      int            `json:"-"`
	Idle        int            `json:"-"`
	Backlog     int            `json:"-"`
}

func (c *IssueCounts) CountOwner(owner string) {
	if owner == "" {
		return
	}
	if c.Owners == nil {
		c.Owners = map[string]int{}
	}
	c.Owners[owner]++
}

func (l *IssueLock) Clone() *IssueLock {
	if l == nil {
		return nil
	}
	out := *l
	out.Repos = slices.Clone(l.Repos)
	out.Branches = slices.Clone(l.Branches)
	out.EndedAt = copyPointer(l.EndedAt)
	out.AgentRun = copyPointer(l.AgentRun)
	return &out
}
