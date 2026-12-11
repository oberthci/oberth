package stateport

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"time"
)

// NextNodeAttempt opens an empty attempt and retains the complete prior receipt.
// History is flat: each entry owns only that attempt's evidence.
func NextNodeAttempt(old Node, attempt int, cycle int64) Node {
	// The explicit reset can replace the live held Pod only after its command
	// failed. Finalize that receipt as it enters history, never before dispatch.
	if old.Status == stepmodel.StepRunning {
		old.Status, old.Message = stepmodel.StepFailed, "failed (held)"
	}
	history := append([]Node(nil), old.History...)
	old.History = nil
	history = append(history, old)
	return Node{NodeID: old.NodeID, Path: old.Path, Template: old.Template,
		Boundary: old.Boundary, RetryOf: old.RetryOf, Order: old.Order,
		Attempt: attempt, RestartCycle: cycle, History: history,
		Status: stepmodel.StepQueued, Credential: old.Credential}
}

// RetainsAttemptNumbers fences stale native snapshots after an explicit restart.
// Older projections without an attempt number describe the first attempt.
func RetainsAttemptNumbers(previous, next []stepmodel.RunStep) bool {
	type key struct{ path, node string }
	latest := map[key]int{}
	for _, s := range next {
		for _, a := range s.Attempts {
			k := key{s.Path, a.NodeID}
			latest[k] = max(latest[k], a.Attempt, 1)
		}
	}
	for _, s := range previous {
		for _, a := range s.Attempts {
			if a.Attempt > 1 && latest[key{s.Path, a.NodeID}] < a.Attempt {
				return false
			}
		}
	}
	return true
}

// SameNodeHistory treats native timestamps as instants, including after a store
// round trip changes their location. Every other historical fact is immutable.
func SameNodeHistory(a, b []Node) bool {
	if len(a) != len(b) {
		return false
	}
	for i, x := range a {
		if !sameHistoricalNode(x, b[i]) {
			return false
		}
	}
	return true
}

// CompareRestartedAttempts places real executions after the empty receipts
// opened for native IDs which Argo has not recreated in this cycle.
func CompareRestartedAttempts(a, b Node) int {
	if a.RestartCycle < b.RestartCycle {
		return -1
	}
	if a.RestartCycle > b.RestartCycle {
		return 1
	}
	empty := func(n Node) bool {
		return n.RestartCycle > 0 && len(n.History) > 0 && n.StartedAt == nil && n.PodUID == "" && n.Exit == nil
	}
	if empty(a) != empty(b) {
		if empty(a) {
			return -1
		}
		return 1
	}
	return 0
}

// NodeAttemptChange is one atomic, replayable opening of a native reset set.
type NodeAttemptChange struct{ Nodes, Changed []Node }

func OpenNodeAttemptSet(nodes []Node, cycle int64, attempts map[string]int) (NodeAttemptChange, bool) {
	change := NodeAttemptChange{Nodes: append([]Node{}, nodes...)}
	if cycle < 1 || len(attempts) == 0 {
		return change, false
	}
	for id, attempt := range attempts {
		if id == "" || attempt < 2 {
			return change, false
		}
	}
	for i, old := range nodes {
		attempt, selected := attempts[old.NodeID]
		if !selected {
			continue
		}
		if old.RestartCycle == cycle && old.Attempt == attempt {
			continue
		}
		if attempt != old.Attempt+1 || old.RestartCycle >= cycle {
			return change, false
		}
		n := NextNodeAttempt(old, attempt, cycle)
		change.Nodes[i] = n
		change.Changed = append(change.Changed, n)
	}
	return change, true
}

// RestartedSteps refreshes reset paths while preserving unrelated diagnoses.
func RestartedSteps(r Run, previous []stepmodel.RunStep, nodes []Node, cycle int64) []stepmodel.RunStep {
	reset := map[string]bool{}
	saved := map[string]stepmodel.RunStep{}
	for _, n := range nodes {
		if n.RestartCycle == cycle {
			reset[n.Path] = true
		}
	}
	for _, s := range previous {
		saved[s.Path] = s
	}
	steps := ProjectSteps(r, nodes)
	for i, s := range steps {
		if old, ok := saved[s.Path]; ok && !reset[s.Path] {
			steps[i] = old
		}
	}
	return steps
}

func sameHistoricalNode(x, y Node) bool {
	if len(x.History) > 0 || len(y.History) > 0 {
		return false
	}
	if !sameNodeInstant(x.StartedAt, y.StartedAt) || !sameNodeInstant(x.FinishedAt, y.FinishedAt) {
		return false
	}
	x.StartedAt, y.StartedAt, x.FinishedAt, y.FinishedAt = nil, nil, nil, nil
	return reflect.DeepEqual(x, y)
}
func sameNodeInstant(x, y *time.Time) bool {
	if x == nil || y == nil {
		return x == nil && y == nil
	}
	return x.Equal(*y)
}
