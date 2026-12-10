package argojob

import (
	"context"
	"encoding/json"
	"maps"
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

// Each removed native node opens one fresh receipt before Pod deletion.
func markUpstreamAttempts(w, retry *wf.Workflow) error {
	attempts, err := upstreamAttempts(w)
	if err != nil {
		return err
	}
	for id := range w.Status.Nodes {
		if _, kept := retry.Status.Nodes[id]; !kept {
			attempts[id] = upstreamAttempt{Attempt: max(1, attempts[id].Attempt) + 1}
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
		if advanced {
			byID[old.NodeID] = old
			out.Complete = false
		}
	}
	out.Nodes = nil
	for n := range maps.Values(byID) {
		out.Nodes = append(out.Nodes, n)
	}
}

// Restart markers apply only to explicitly reopened native nodes. Unmarked
// automatic retries retain Argo's ordinary attempt ordering.
func nativeAttempt(n wf.NodeStatus, paths nativePaths, attempts map[string]upstreamAttempt) upstreamAttempt {
	if a, ok := attempts[n.ID]; ok {
		return a
	}
	attempt := 1
	if order := paths[n.ID].order; len(order) > 0 {
		attempt = order[len(order)-1] + 1
	}
	return upstreamAttempt{Attempt: attempt}
}

func sameNativeAttempt(in projectionInput, old stepmodel.RunStep, n wf.NodeStatus) bool {
	if len(old.Attempts) == 0 {
		return false
	}
	return max(1, old.Attempts[len(old.Attempts)-1].Attempt) == nativeAttempt(n, in.paths, in.attempts).Attempt
}

func (e *Executor) retainUpstreamEvidence(ctx context.Context, in Projection) error {
	if _, ok := e.config.Progress.(nodeAttemptStore); !ok {
		return resumeRefusal("attempt store unavailable", "upstream retry requires durable attempt history")
	}
	previous, err := e.config.Progress.Nodes(ctx, in.RunID)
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
