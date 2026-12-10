package argojob

import (
	"cmp"
	"maps"
	"slices"
	"sort"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type attemptKey struct {
	node    string
	attempt int
}

func attemptIdentity(a stepmodel.StepAttempt) attemptKey {
	return attemptKey{a.NodeID, max(1, a.Attempt)}
}

func sameLatestAttempt(a, b []stepmodel.StepAttempt) bool {
	return len(a) > 0 && len(b) > 0 && attemptIdentity(a[len(a)-1]) == attemptIdentity(b[len(b)-1])
}

type attemptMerge struct {
	all   map[attemptKey]stepmodel.StepAttempt
	facts map[attemptKey]stateport.Node
	order map[attemptKey]int
}

func mergeAttempts(current, old stepmodel.RunStep, nodes map[string]stateport.Node) []stepmodel.StepAttempt {
	m := attemptMerge{all: map[attemptKey]stepmodel.StepAttempt{}, facts: attemptFacts(nodes), order: map[attemptKey]int{}}
	m.addStep(old, nodes)
	m.addStep(current, nodes)
	m.includeOpened(current.Path, nodes)
	m.alignFacts()
	out := slices.Collect(maps.Values(m.all))
	sort.Slice(out, func(i, j int) bool { return m.less(out[i], out[j]) })
	return out
}

func attemptFacts(nodes map[string]stateport.Node) map[attemptKey]stateport.Node {
	facts := map[attemptKey]stateport.Node{}
	for id, n := range nodes {
		n.NodeID = id
		for _, n := range append(slices.Clone(n.History), n) {
			facts[attemptKey{n.NodeID, max(1, n.Attempt)}] = n
		}
	}
	return facts
}

func (m *attemptMerge) addStep(s stepmodel.RunStep, nodes map[string]stateport.Node) {
	for _, a := range s.Attempts {
		if n, ok := nodes[a.NodeID]; ok && a.Attempt == 0 && len(n.History) == 0 {
			a.Attempt = n.Attempt
		}
		key := attemptIdentity(a)
		if saved, ok := m.all[key]; ok {
			a.PodName = cmp.Or(a.PodName, saved.PodName)
			a.Status = mergeStatus(saved.Status, a.Status)
		} else {
			m.order[key] = len(m.order) + 1
		}
		m.all[key] = a
	}
}

// A reset has a queued receipt even before Argo recreates its native node.
func (m *attemptMerge) includeOpened(path string, nodes map[string]stateport.Node) {
	for key, n := range m.facts {
		if n.Path != path {
			continue
		}
		if _, ok := m.all[key]; !ok && (n.RestartCycle > 0 || len(nodes[n.NodeID].History) > 0) {
			m.all[key] = stepmodel.StepAttempt{NodeID: n.NodeID, Attempt: n.Attempt, PodName: n.PodName, Status: n.Status}
		}
	}
}

func (m *attemptMerge) alignFacts() {
	for key, a := range m.all {
		if n, ok := m.facts[key]; ok {
			a.Status, a.PodName = n.Status, cmp.Or(n.PodName, a.PodName)
			m.order[key] = n.Attempt
			m.all[key] = a
		}
	}
}

func (m *attemptMerge) less(left, right stepmodel.StepAttempt) bool {
	a, b := attemptIdentity(left), attemptIdentity(right)
	x, y := m.facts[a], m.facts[b]
	if c := stateport.CompareRestartedAttempts(x, y); c != 0 {
		return c < 0
	}
	if a.node == b.node && a.attempt != b.attempt {
		return a.attempt < b.attempt
	}
	if len(x.Order) > 0 && len(y.Order) > 0 {
		if c := slices.Compare(x.Order, y.Order); c != 0 {
			return c < 0
		}
	}
	if x.StartedAt != nil && y.StartedAt != nil && !x.StartedAt.Equal(*y.StartedAt) {
		return x.StartedAt.Before(*y.StartedAt)
	}
	return cmp.Or(cmp.Compare(m.order[a], m.order[b]), cmp.Compare(a.node, b.node)) < 0
}

func mergeStatus(old, next stepmodel.StepStatus) stepmodel.StepStatus {
	if terminalStep(old) || old == stepmodel.StepRunning && next == stepmodel.StepQueued || next == stepmodel.StepUnknown {
		return old
	}
	return next
}

// The latest observation of a selector ends the list, including after a
// repeated startup state. Readers use that order to select the failure source.
func mergeLogs(current, old []stepmodel.LogSelector) []stepmodel.LogSelector {
	seen := map[stepmodel.LogSelector]bool{}
	out := []stepmodel.LogSelector{}
	all := slices.Concat(old, current)
	for i := len(all) - 1; i >= 0; i-- {
		entry := all[i]
		if !seen[entry] {
			out = append(out, entry)
			seen[entry] = true
		}
	}
	slices.Reverse(out)
	return out
}
