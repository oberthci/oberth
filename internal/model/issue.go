package model

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/stepmodel"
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
	IssueWaiting IssueWorkStatus = "waiting"
	IssueReview  IssueWorkStatus = "review"
)

func (v IssueWorkStatus) Valid() bool {
	return v == "" || v == IssueWaiting || v == IssueReview
}

// ValidFilter includes observed delivery states without making them writable.
func (v IssueWorkStatus) ValidFilter() bool {
	return v != "" && v != "all" && (ValidIssueView(string(v)) || v == "released")
}

// Issue is the public issue record. View, Lock, Delivery and Activity are read observations;
// observing them never changes revision, lock expiry or timestamps.
type Issue struct {
	Priority IssuePriority       `json:"priority"`
	RunLive  bool                `json:"-"`
	Next     *stepmodel.NextStep `json:"next,omitempty"`
	// ReleasedIn records the release accepted by an explicit code link.
	ReleasedIn    string          `json:"released_in,omitempty"`
	View          string          `json:"view,omitempty"`
	WaitingReason string          `json:"waiting_reason,omitempty"`
	WaitingDetail string          `json:"waiting_detail,omitempty"`
	ReopenedAt    *time.Time      `json:"reopened_at,omitempty"`
	Delivery      string          `json:"delivery,omitempty"`
	Activity      []IssueActivity `json:"activity,omitempty"`
	Agents        *AgentsOnline   `json:"agents,omitempty"`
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
	WorkStatus             IssueWorkStatus        `json:"work_status"`
	Upstream               string                 `json:"upstream"`
	Repo                   string                 `json:"repo"`
	Branch                 string                 `json:"branch"`
	Occurrences            int64                  `json:"occurrences"`
	CIOrigin               string                 `json:"ci_origin"`
	CIWorkID               string                 `json:"ci_work_id"`
	LastWorker             *IssueLock             `json:"last_worker,omitempty"`
	Lock                   *IssueLock             `json:"lock"`
	CreatedAt              time.Time              `json:"created_at"`
	UpdatedAt              time.Time              `json:"updated_at"`
	ClosedAt               *time.Time             `json:"closed_at"`
}

func (v Issue) Clone() Issue {
	v.Next = v.Next.Clone()
	v.MilestoneSummary = copyPointer(v.MilestoneSummary)
	if v.MilestoneSummary != nil {
		v.MilestoneSummary.Counts = copyPointer(v.MilestoneSummary.Counts)
		if c := v.MilestoneSummary.Counts; c != nil {
			c.Views = maps.Clone(c.Views)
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
	// AgentRun carries the newest visible run for the claimant session.
	AgentRun *IssueLeaseRun `json:"-"`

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
	High               int            `json:"high,omitempty"`
	Medium             int            `json:"medium,omitempty"`
	Low                int            `json:"low,omitempty"`
	Views              map[string]int `json:"views,omitempty"`
	Agents             int            `json:"agents,omitempty"`
	LeaseAgents        []string       `json:"-"`
	Working            int            `json:"working,omitempty"`
	DeliveryIncomplete bool           `json:"-"`
	Merged             int            `json:"merged,omitempty" nullable:"true"`
	Released           int            `json:"released,omitempty" nullable:"true"`
	Open               int            `json:"open"`
	Closed             int            `json:"closed"`
	Blocked            int            `json:"blocked"`
	Idle               int            `json:"idle"`
	Backlog            int            `json:"backlog"`
	Review             int            `json:"review"`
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
		Merged   json.RawMessage `json:"merged,omitempty"`
		Released json.RawMessage `json:"released,omitempty"`
	}{counts(v), delivery(v.Merged), delivery(v.Released)})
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
