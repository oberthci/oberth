package argojob

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const upstreamAttemptsAnnotation = "oberth.ci/upstream-attempts"

type upstreamAttempt struct {
	Attempt int
	Cycle   int64
}

func upstreamAttempts(w *wf.Workflow) (map[string]upstreamAttempt, error) {
	out := map[string]upstreamAttempt{}
	if raw := w.Annotations[upstreamAttemptsAnnotation]; raw != "" {
		if json.Unmarshal([]byte(raw), &out) != nil || out == nil {
			return nil, ownership(nil)
		}
		for id, a := range out {
			if id == "" || a.Attempt < 2 || a.Cycle < 0 {
				return nil, ownership(nil)
			}
		}
	}
	return out, nil
}

// A receipt belongs to (native node ID, restart cycle). The reset set includes
// durable children which Argo may recreate, even when absent from this snapshot.
// Attempt remains a monotonic display ordinal for that node's flat history.
func markUpstreamAttempts(w, retry *wf.Workflow, nodes []stateport.Node) error {
	attempts, err := upstreamAttempts(w)
	if err != nil {
		return err
	}
	paths := indexPaths(w)
	previous := maps.Clone(attempts)
	resetPaths := map[string]bool{}
	retries := indexRetryPrefixes(w)
	for id, n := range w.Status.Nodes {
		if _, kept := retry.Status.Nodes[id]; kept {
			continue
		}
		resetPaths[paths[id].name] = true
		a := nativeAttempt(n, paths, retries, previous)
		attempts[id] = upstreamAttempt{Attempt: a.Attempt + 1}
	}
	reset := slices.Collect(maps.Keys(resetPaths))
	for _, n := range nodes {
		if _, kept := retry.Status.Nodes[n.NodeID]; kept {
			continue
		}
		if slices.ContainsFunc(reset, func(path string) bool { return underPath(n.Path, path) }) {
			attempts[n.NodeID] = upstreamAttempt{Attempt: n.Attempt + 1}
		}
	}
	return saveUpstreamAttempts(retry, attempts)
}

func saveUpstreamAttempts(w *wf.Workflow, attempts map[string]upstreamAttempt) error {
	raw, err := json.Marshal(attempts)
	if err != nil {
		return err
	}
	if w.Annotations == nil {
		w.Annotations = map[string]string{}
	}
	w.Annotations[upstreamAttemptsAnnotation] = string(raw)
	return nil
}

func bindUpstreamAttempts(retry *wf.Workflow, operation string) error {
	cycle, err := strconv.ParseInt(strings.TrimPrefix(operation, "cycle-"), 10, 64)
	if err != nil || cycle < 1 {
		return ownership(err)
	}
	attempts, err := upstreamAttempts(retry)
	if err != nil {
		return err
	}
	for id, a := range attempts {
		if a.Cycle == 0 {
			a.Cycle = cycle
			attempts[id] = a
		}
	}
	return saveUpstreamAttempts(retry, attempts)
}

type nodeAttemptStore interface {
	OpenNodeAttempts(context.Context, string, int64, map[string]int) error
}

func (e *Executor) openUpstreamAttempts(ctx context.Context, id string, w *wf.Workflow, pending upstreamRetry) error {
	store, ok := e.config.Progress.(nodeAttemptStore)
	if !ok {
		return resumeRefusal("attempt store unavailable", "upstream retry requires durable attempt history")
	}
	attempts, err := upstreamAttempts(w)
	if err != nil {
		return err
	}
	cycle, err := strconv.ParseInt(strings.TrimPrefix(pending.Operation, "cycle-"), 10, 64)
	if err != nil || cycle < 1 {
		return ownership(err)
	}
	selected := map[string]int{}
	for id, a := range attempts {
		if a.Cycle == cycle {
			selected[id] = a.Attempt
		}
	}
	return store.OpenNodeAttempts(ctx, id, cycle, selected)
}

func projectUpstreamAttempts(out *Observation, previous []stateport.Node, attempts map[string]upstreamAttempt) {
	if len(attempts) == 0 {
		return
	}
	byID := map[string]stateport.Node{}
	for _, n := range out.Nodes {
		byID[n.NodeID] = n
	}
	paths := indexPaths(out.workflow)
	for _, old := range previous {
		a := attempts[old.NodeID]
		advanced := a.Attempt > old.Attempt && a.Cycle >= old.RestartCycle
		if advanced {
			old = stateport.NextNodeAttempt(old, a.Attempt, a.Cycle)
		}
		if n, ok := byID[old.NodeID]; ok {
			if advanced {
				n.History, n.RestartCycle = old.History, old.RestartCycle
				byID[old.NodeID] = n
			}
			continue
		}
		if unusedUpstreamRetryChild(out.workflow, old, attempts, paths) {
			old.Status, old.NeverRunSkip = stepmodel.StepSkipped, true
			byID[old.NodeID] = old
		} else if advanced {
			byID[old.NodeID] = old
			out.Complete = false
		}
	}
	out.Nodes = nil
	for n := range maps.Values(byID) {
		out.Nodes = append(out.Nodes, n)
	}
}

// A reset opens every old retry child, but Argo may finish using fewer children.
// Only the matching completed retry parent proves an empty child never ran.
// Missing execution receipts and incomplete native snapshots remain incomplete.
func unusedUpstreamRetryChild(w *wf.Workflow, n stateport.Node, attempts map[string]upstreamAttempt, paths nativePaths) bool {
	if w.Status.OffloadNodeStatusVersion != "" || !emptyUpstreamRetryChild(n, attempts[n.NodeID]) {
		return false
	}
	// Retain the completed proof when a later cycle replaces the retry parent.
	if n.Status == stepmodel.StepSkipped && n.NeverRunSkip {
		return true
	}
	for id, parent := range w.Status.Nodes {
		if completedUpstreamRetryParent(parent, paths[id], n, attempts[id].Cycle) {
			return true
		}
	}
	return false
}

func emptyUpstreamRetryChild(n stateport.Node, a upstreamAttempt) bool {
	opened := n.RestartCycle > 0 && a.Cycle == n.RestartCycle && a.Attempt == n.Attempt && len(n.History) > 0 && len(n.Order) > 0
	return opened && unexecutedUpstreamReceipt(n) && (n.Status == stepmodel.StepQueued || n.Status == stepmodel.StepSkipped && n.NeverRunSkip)
}

func unexecutedUpstreamReceipt(n stateport.Node) bool {
	return n.StartedAt == nil && n.FinishedAt == nil && n.PodName == "" && n.PodUID == "" && n.Exit == nil
}

func completedUpstreamRetryParent(parent wf.NodeStatus, p nativePath, n stateport.Node, cycle int64) bool {
	return parent.Type == wf.NodeTypeRetry && parent.Phase.Completed() && cycle == n.RestartCycle && p.name == n.Path && slices.Equal(p.order, n.Order[:len(n.Order)-1]) && !slices.Contains(parent.Children, n.NodeID)
}

// A new automatic retry child inherits its restarted parent's cycle. Native
// retry order still determines which child is latest within that cycle.
func nativeAttempt(n wf.NodeStatus, paths nativePaths, retries map[string]retryPrefix, attempts map[string]upstreamAttempt) upstreamAttempt {
	attempt := 1
	if order := paths[n.ID].order; len(order) > 0 {
		attempt = order[len(order)-1] + 1
	}
	own, marked := attempts[n.ID]
	out := own
	if !marked {
		out.Attempt = attempt
	}
	name := n.Name
	for range len(retries) + 1 {
		parent, ok := retries[name]
		if !ok {
			break
		}
		if a, ok := attempts[parent.nodeID]; ok && (!marked || a.Cycle > out.Cycle) {
			out = upstreamAttempt{Attempt: attempt + a.Attempt - 1, Cycle: a.Cycle}
			if own.Attempt > 0 && own.Cycle < a.Cycle {
				out.Attempt = max(out.Attempt, own.Attempt+1)
			}
			marked = true
		}
		name = parent.parent
	}
	return out
}

func sameNativeAttempt(in projectionInput, old stepmodel.RunStep, n wf.NodeStatus) bool {
	if len(old.Attempts) == 0 {
		return false
	}
	return max(1, old.Attempts[len(old.Attempts)-1].Attempt) == nativeAttempt(n, in.paths, in.retries, in.attempts).Attempt
}

func (e *Executor) upstreamEvidenceNodes(ctx context.Context, id string) ([]stateport.Node, error) {
	if _, ok := e.config.Progress.(nodeAttemptStore); !ok {
		return nil, resumeRefusal("attempt store unavailable", "upstream retry requires durable attempt history")
	}
	return e.config.Progress.Nodes(ctx, id)
}

func (e *Executor) retainUpstreamEvidence(ctx context.Context, in Projection) error {
	previous, err := e.upstreamEvidenceNodes(ctx, in.RunID)
	if err != nil {
		return err
	}
	in.PreviousNodes = previous
	out, err := Project(ctx, in)
	if err != nil {
		return err
	}
	out.Complete = false
	return e.writeEvidence(ctx, in.RunID, out)
}

func priorTerminalAttempt(in projectionInput, old stepmodel.RunStep, n wf.NodeStatus) bool {
	return latestNode(old.Attempts) == n.ID && sameNativeAttempt(in, old, n) && terminalStep(old.Status)
}
