package argojob

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	core "k8s.io/api/core/v1"
)

// Argo Stop admits exit handlers but also blocks authored failure dependencies.
// Narrow native DAG targets along the failure path in the same write as the lift.
// Argo still evaluates every depends/when expression, retry and exit handler.
// Including the failed task itself keeps the DAG failed even if cleanup passes.
const holdCleanupAnnotation = "oberth.ci/hold-cleanup"

type holdPauseGraph struct {
	workflow *wf.Workflow
	pods     []*core.Pod
}

func holdStopChanges(ctx context.Context, graph holdPauseGraph, annotations map[string]string) ([]map[string]any, error) {
	w := graph.workflow
	targets, retired := graph.cleanupTargets(w, pausedNodes(w.Annotations))
	if len(targets) == 0 {
		return []map[string]any{{"op": "add", "path": "/spec/shutdown", "value": wf.ShutdownStrategyStop}}, nil
	}
	annotations[holdCleanupAnnotation] = w.Annotations[holdPauseAnnotation]
	var changes []map[string]any
	for _, i := range slices.Sorted(maps.Keys(targets)) {
		changes = append(changes, map[string]any{"op": "add", "path": targetPath(i), "value": targets[i]})
	}
	if len(retired) != 0 {
		pruned := w.DeepCopy()
		for _, id := range retired {
			n := pruned.Status.Nodes[id]
			n.Phase, n.Message = wf.NodeOmitted, reasonNotReached
			pruned.Status.Nodes[id] = n
		}
		if err := packer.CompressWorkflowIfNeeded(ctx, pruned); err != nil {
			return nil, err
		}
		changes = append(changes, map[string]any{"op": "add", "path": "/status", "value": pruned.Status})
	}
	return changes, nil
}

func targetPath(i int) string {
	return fmt.Sprintf("/spec/templates/%d/dag/target", i)
}

// Accept only the exact target derived from the admitted graph and failed
// attempts. A successor must get the original target along with the full graph.
func restoreCleanupTarget(sealed, live *wf.Workflow) {
	holds := nodeList[pausedHold](live.Annotations, holdCleanupAnnotation)
	if len(holds) == 0 {
		return
	}
	targets, _ := (holdPauseGraph{workflow: live}).cleanupTargets(sealed, holds)
	for i, target := range targets {
		if i >= len(live.Spec.Templates) {
			return
		}
		if dag := live.Spec.Templates[i].DAG; dag != nil && dag.Target == target {
			dag.Target = sealed.Spec.Templates[i].DAG.Target
		}
	}
}

// At each enclosing DAG, retain the failed invocation as a target. This
// prevents a parent which resumes to run a child's cleanup from also starting
// a sibling. A shared template cannot express two different restrictions.
func (g holdPauseGraph) cleanupTargets(source *wf.Workflow, holds []pausedHold) (map[int]string, []string) {
	live := g.workflow
	branches := failureBranches(live, holds)
	targets := map[int]string{}
	var retired []string
	hasCleanup := false
	for id, selected := range branches {
		parent := live.Status.Nodes[id]
		i := slices.IndexFunc(source.Spec.Templates, func(t wf.Template) bool { return t.Name == parent.TemplateName && t.DAG != nil })
		if i < 0 {
			return nil, nil
		}
		original := len(selected)
		target, waiting := g.failureTargets(source.Spec.Templates[i].DAG, parent, selected)
		if target == "" || targets[i] != "" && targets[i] != target {
			return nil, nil
		}
		targets[i] = target
		retired = append(retired, waiting...)
		hasCleanup = hasCleanup || len(selected) > original
	}
	if !hasCleanup {
		return nil, nil
	}
	return targets, retired
}

func failureBranches(w *wf.Workflow, holds []pausedHold) map[string]map[string]bool {
	branches := map[string]map[string]bool{}
	for _, h := range holds {
		n := w.Status.Nodes[h.Node]
		if !n.Phase.FailedOrError() {
			continue
		}
		for depth := 0; n.ID != w.Name; depth++ {
			parent, ok := w.Status.Nodes[n.BoundaryID]
			if !ok || parent.Type != wf.NodeTypeDAG || depth >= len(w.Status.Nodes) {
				return nil
			}
			if branches[parent.ID] == nil {
				branches[parent.ID] = map[string]bool{}
			}
			branches[parent.ID][strings.TrimPrefix(n.Name, parent.Name+".")] = true
			n = parent
		}
	}
	return branches
}

func (g holdPauseGraph) failureTargets(dag *wf.DAGTemplate, parent wf.NodeStatus, selected map[string]bool) (string, []string) {
	w := g.workflow
	statuses := map[string]wf.NodeStatus{}
	done := map[string]bool{}
	for _, n := range w.Status.Nodes {
		if n.BoundaryID == parent.ID && !n.IsExitNode() {
			name := strings.TrimPrefix(n.Name, parent.Name+".")
			statuses[name] = n
			done[name] = n.Fulfilled() && !retiredLockWait(n)
		}
	}
	target := dependentTargets(dag, done, selected)
	var retired []string
	for name, n := range statuses {
		if n.Fulfilled() || selected[name] {
			continue
		}
		// Argo's DAG assessment visits existing children even when they are
		// outside its targets. Retire only a waiter with no execution to drain.
		if waitingLock(n) == "" || n.Outputs != nil || n.FailedPodRestarts != 0 || boundPod(w, n, g.pods) != nil {
			return "", nil
		}
		retired = append(retired, n.ID)
	}
	return target, retired
}

// Only holdStopChanges omits a node with this message. Argo clears the waiter's
// lock status when the Workflow ends, so it cannot identify the node by then.
func retiredLockWait(n wf.NodeStatus) bool {
	return n.Phase == wf.NodeOmitted && n.Message == reasonNotReached
}

// Argo keeps omitted nodes on retry and drops failed execution nodes. Mark
// retired waiters on the retry input so the restored DAG can visit them again.
// The predecessor's native record keeps the omission.
func resetRetiredLockWaiters(w *wf.Workflow) {
	if w.Annotations[holdCleanupAnnotation] == "" || heldRunEnd(w) == "" {
		return
	}
	for id, n := range w.Status.Nodes {
		if retiredLockWait(n) {
			n.Phase = wf.NodeFailed
			w.Status.Nodes[id] = n
		}
	}
}

// A cleanup path may use settled inputs. Never pull in a new independent
// prerequisite to make the path runnable, or widen an explicit DAG target.
func dependentTargets(dag *wf.DAGTemplate, done, selected map[string]bool) string {
	deps := make(map[string][]string, len(dag.Tasks))
	for i := range dag.Tasks {
		task := &dag.Tasks[i]
		deps[task.Name] = task.Dependencies
		if task.Depends != "" {
			deps[task.Name] = dependencyNames(task.Depends)
		}
	}
	allowed := originalTargets(dag.Target, deps)
	for {
		before := len(selected)
		for name, inputs := range deps {
			if cleanupCandidate(name, selected, allowed) && cleanupInputs(inputs, done, selected) {
				selected[name] = true
			}
		}
		if len(selected) == before {
			break
		}
	}
	var targets []string
	for i := range dag.Tasks {
		if name := dag.Tasks[i].Name; selected[name] {
			targets = append(targets, name)
		}
	}
	if len(targets) != len(selected) {
		return ""
	} // No exact task for a fan-out item or retry attempt.
	return strings.Join(targets, " ")
}

func cleanupCandidate(name string, selected, allowed map[string]bool) bool {
	return !selected[name] && (allowed == nil || allowed[name])
}

func cleanupInputs(inputs []string, done, selected map[string]bool) bool {
	dependent := false
	for _, name := range inputs {
		if selected[name] {
			dependent = true
		} else if !done[name] {
			return false
		}
	}
	return dependent
}

func dependencyNames(expr string) []string {
	fields := strings.FieldsFunc(expr, func(r rune) bool { return strings.ContainsRune("()&!| \t\n\r", r) })
	for i, operand := range fields {
		fields[i], _, _ = strings.Cut(operand, ".")
	}
	return fields
}

func originalTargets(target string, deps map[string][]string) map[string]bool {
	if target == "" {
		return nil
	}
	allowed := map[string]bool{}
	queue := strings.Fields(target)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if !allowed[name] {
			allowed[name] = true
			queue = append(queue, deps[name]...)
		}
	}
	return allowed
}

// Restore the observer's spec changes in the successor's fenced write.
func resumeHoldChanges(w, successor *wf.Workflow) []map[string]any {
	if heldRunEnd(w) == "" {
		return nil
	}
	var changes []map[string]any
	// Argo's retry cleared the stop only in its own copy: the stop that ended
	// a held run (#2618) must leave the live spec too, or the successor stops.
	if w.Spec.Shutdown.Enabled() {
		changes = append(changes, map[string]any{"op": "remove", "path": "/spec/shutdown"})
	}
	if w.Annotations[holdCleanupAnnotation] != "" {
		for i := range successor.Spec.Templates {
			t := &successor.Spec.Templates[i]
			if t.DAG != nil && i < len(w.Spec.Templates) && w.Spec.Templates[i].DAG != nil && t.DAG.Target != w.Spec.Templates[i].DAG.Target {
				changes = append(changes, map[string]any{"op": "add", "path": targetPath(i), "value": t.DAG.Target})
			}
		}
	}
	return changes
}
