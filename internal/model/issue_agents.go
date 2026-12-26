package model

import (
	"cmp"
	"slices"
	"sort"
	"time"
)

// AgentLeaseAttribution identifies the acting agent under the audit row's uplink.
type AgentLeaseAttribution struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Host  string `json:"host,omitempty"`
	Issue int64  `json:"issue,omitempty"`
}

// AgentAction retains only the operation name and its observation time.
type AgentAction struct {
	Operation string    `json:"operation"`
	At        time.Time `json:"at"`
}

// OnlineAgent is one scoped roster row with its visible issue IDs.
// Transport session references and account metadata are never included.
type OnlineAgent struct {
	LastAction *AgentAction `json:"last_action,omitempty"`
	State      string       `json:"state"`
	Agent      string       `json:"agent"`
	Host       string       `json:"host"`
	Vendor     string       `json:"vendor"`
	Issues     []int64      `json:"issues"`
	LastSeen   time.Time    `json:"last_seen"`
	StartedAt  time.Time    `json:"started_at,omitzero"`
	RunID      string       `json:"run_id,omitempty"`
	RunState   string       `json:"run_state,omitempty"`
	Step       string       `json:"step,omitempty"`
	// Connections the claims were taken through; never serialized. Helpers that
	// share one bridge keep their own labels but share its connection (#2614).
	SessionRefs       []string `json:"-"`
	NextExpirySeconds float64  `json:"-"`
	LabelIsOwner      bool     `json:"-"`
}

// workerDisplay runs after roster grouping, so equal display names never merge owners.
func (a OnlineAgent) workerDisplay() (string, string) {
	if a.LabelIsOwner {
		return uplinkDisplay(a.Agent, a.Host)
	}
	return a.Agent, a.Host
}

func (a OnlineAgent) WorkerLabel() string { return workerLabel(a.workerDisplay()) }

// ObserveExpiry retains the earliest future end among observations in the row.
func (a *OnlineAgent) ObserveExpiry(seconds float64) {
	a.NextExpirySeconds = earlierAgentExpiry(a.NextExpirySeconds, seconds)
}

func (a *OnlineAgent) ObserveClaimExpiry(lock IssueLock, now time.Time) {
	if !lock.RunLive {
		a.ObserveExpiry(lock.ExpiresAt.Sub(now).Seconds())
	}
}

func earlierAgentExpiry(current, candidate float64) float64 {
	if candidate > 0 && (current == 0 || candidate < current) {
		return candidate
	}
	return current
}

// IssueAgents groups the same observed claims used by the in-progress view.
// It runs before issue filters and pagination, inside the scoped snapshot.
func IssueAgents(work map[int64]IssueLock, now time.Time) map[string]OnlineAgent {
	out := map[string]OnlineAgent{}
	display := map[string]int64{}
	newest := map[string]*IssueLeaseRun{}
	ids := make([]int64, 0, len(work))
	for id := range work {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int64) int { return cmp.Compare(b, a) })
	for _, id := range ids {
		lock := work[id]
		if !lock.Live(now) {
			continue
		}
		session := lock.Session()
		key := session.AgentKey()
		row := out[key]
		previous, found := display[key]
		// Higher issue IDs break ties because ids are visited in descending order.
		if !found || lock.AcquiredAt.After(work[previous].AcquiredAt) {
			display[key] = id
			row.State, row.Agent, row.Host, row.Vendor = "gone", session.AgentLabel(), lock.Host, lock.Vendor
			row.LabelIsOwner = row.Agent == session.Owner
			if row.Vendor == "" {
				row.Vendor = "other"
			}
		}
		row.Issues = append(row.Issues, id)
		if lock.SessionRef != "" && !slices.Contains(row.SessionRefs, lock.SessionRef) {
			row.SessionRefs = append(row.SessionRefs, lock.SessionRef)
		}
		row.LastSeen = agentLastSeen(row.LastSeen, lock)
		row.ObserveClaimExpiry(lock, now)
		if run := lock.AgentRun; run != nil && run.NewerThan(newest[key]) {
			newest[key] = run
			row.RunID, row.RunState, row.Step = run.ID, run.State, run.Step
		}
		out[key] = row
	}
	return out
}

// OnlineAgents derives summaries and optional workspace rows from one cohort.
func OnlineAgents(agents map[string]OnlineAgent, includeRows bool) AgentsOnline {
	out := AgentsOnline{Count: len(agents), ByVendor: map[string]int{}}
	for _, row := range agents {
		if includeRows {
			row.Agent, row.Host = row.workerDisplay()
			out.Rows = append(out.Rows, row)
		}
		out.ByVendor[row.Vendor]++
		out.NextExpirySeconds = earlierAgentExpiry(out.NextExpirySeconds, row.NextExpirySeconds)
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if n := b.LastSeen.Compare(a.LastSeen); n != 0 {
			return n < 0
		}
		if n := cmp.Compare(a.Agent, b.Agent); n != 0 {
			return n < 0
		}
		if n := cmp.Compare(a.Host, b.Host); n != 0 {
			return n < 0
		}
		return slices.Compare(b.Issues, a.Issues) < 0
	})
	return out
}

func agentLastSeen(last time.Time, lock IssueLock) time.Time {
	seen := lock.RenewedAt()
	if seen.Before(lock.AcquiredAt) {
		seen = lock.AcquiredAt
	}
	if seen.After(last) {
		last = seen
	}
	if run := lock.AgentRun; run != nil && run.ActivityAt.After(last) {
		last = run.ActivityAt
	}
	return last
}
