package model

import (
	"cmp"
	"slices"
	"sort"
	"time"
)

// AgentAction retains only the operation name and its observation time.
type AgentAction struct {
	Operation string    `json:"operation"`
	At        time.Time `json:"at"`
}

// OnlineAgent is one scoped live claimant, with all its visible issue IDs.
// Transport session references and account metadata are never included.
type OnlineAgent struct {
	LastAction *AgentAction `json:"last_action,omitempty"`
	State      string       `json:"state"`
	Agent      string       `json:"agent"`
	Host       string       `json:"host"`
	Vendor     string       `json:"vendor"`
	Issues     []int64      `json:"issues"`
	LastSeen   time.Time    `json:"last_seen"`
	RunID      string       `json:"run_id,omitempty"`
	RunState   string       `json:"run_state,omitempty"`
	Step       string       `json:"step,omitempty"`
	// Connections the claims were taken through; never serialized. Helpers that
	// share one bridge keep their own labels but share its connection (#2614).
	SessionRefs []string `json:"-"`
}

// IssueAgents groups the same observed claims used by the Working view.
// It runs before issue filters and pagination, inside the scoped snapshot.
func IssueAgents(work map[int64]IssueLock, now time.Time) map[string]OnlineAgent {
	out := map[string]OnlineAgent{}
	vendors := LiveIssueLeaseAgents(work, now)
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
		key := lock.Session().Key()
		row, ok := out[key]
		if !ok {
			row = OnlineAgent{State: "gone", Agent: lock.Agent, Host: lock.Host, Vendor: vendors[key]}
			if row.Agent == "" {
				row.Agent = lock.Owner
			}
			if row.Vendor == "" {
				row.Vendor = "other"
			}
		}
		row.Issues = append(row.Issues, id)
		if lock.SessionRef != "" && !slices.Contains(row.SessionRefs, lock.SessionRef) {
			row.SessionRefs = append(row.SessionRefs, lock.SessionRef)
		}
		row.LastSeen = agentLastSeen(row.LastSeen, lock)
		if row.RunID == "" && lock.RunLive {
			row.RunID, row.RunState, row.Step = lock.RunID, lock.RunState, lock.RunStep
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
			out.Rows = append(out.Rows, row)
		}
		out.ByVendor[row.Vendor]++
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
		return b.Issues[0] < a.Issues[0]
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
	if lock.RunActivity.After(last) {
		last = lock.RunActivity
	}
	return last
}
