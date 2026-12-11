package model

import (
	"cmp"
	"slices"
	"time"
)

// OnlineAgent is one scoped live claimant, with all its visible issue IDs.
// Transport session references and account metadata are never included.
type OnlineAgent struct {
	Agent    string    `json:"agent"`
	Host     string    `json:"host"`
	Vendor   string    `json:"vendor"`
	Issues   []int64   `json:"issues"`
	LastSeen time.Time `json:"last_seen"`
	RunID    string    `json:"run_id,omitempty"`
	RunState string    `json:"run_state,omitempty"`
	Step     string    `json:"step,omitempty"`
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
			row = OnlineAgent{Agent: lock.Agent, Host: lock.Host, Vendor: vendors[key]}
			if row.Agent == "" {
				row.Agent = lock.Owner
			}
			if row.Vendor == "" {
				row.Vendor = "other"
			}
		}
		row.Issues = append(row.Issues, id)
		row.LastSeen = agentLastSeen(row.LastSeen, lock)
		if row.RunID == "" && lock.RunLive {
			row.RunID, row.RunState, row.Step = lock.RunID, lock.RunState, lock.RunStep
		}
		out[key] = row
	}
	return out
}

// OnlineAgents derives the displayed count and vendor totals from these rows.
func OnlineAgents(agents map[string]OnlineAgent) AgentsOnline {
	out := AgentsOnline{ByVendor: map[string]int{}, Rows: make([]OnlineAgent, 0, len(agents))}
	for _, row := range agents {
		out.Rows = append(out.Rows, row)
		out.ByVendor[row.Vendor]++
	}
	slices.SortFunc(out.Rows, func(a, b OnlineAgent) int {
		if n := b.LastSeen.Compare(a.LastSeen); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Agent, b.Agent); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Host, b.Host); n != 0 {
			return n
		}
		return cmp.Compare(b.Issues[0], a.Issues[0])
	})
	out.Count = len(out.Rows)
	return out
}

func agentLastSeen(last time.Time, lock IssueLock) time.Time {
	seen := lock.ExpiresAt.Add(-IssueLeaseDuration)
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
