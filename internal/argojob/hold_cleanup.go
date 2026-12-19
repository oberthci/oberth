package argojob

import (
	"fmt"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

// Argo Stop admits exit handlers but also blocks authored failure dependencies.
// For an entry DAG, narrow its native targets in the same write as the lift.
// Argo still evaluates every depends/when expression, retry and exit handler.
// Including the failed task itself keeps the DAG failed even if cleanup passes.
const holdCleanupAnnotation = "oberth.ci/hold-cleanup"

func holdStopChanges(w *wf.Workflow, annotations map[string]string) []map[string]any {
	i, target := cleanupTarget(w, w, pausedNodes(w.Annotations))
	if target == "" {
		return []map[string]any{{"op": "add", "path": "/spec/shutdown", "value": wf.ShutdownStrategyStop}}
	}
	annotations[holdCleanupAnnotation] = w.Annotations[holdPauseAnnotation]
	return []map[string]any{{"op": "add", "path": targetPath(i), "value": target}}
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
	i, target := cleanupTarget(sealed, live, holds)
	if target == "" || i >= len(live.Spec.Templates) {
		return
	}
	if dag := live.Spec.Templates[i].DAG; dag != nil && dag.Target == target {
		dag.Target = sealed.Spec.Templates[i].DAG.Target
	}
}

func cleanupTarget(source, live *wf.Workflow, holds []pausedHold) (int, string) {
	for i := range source.Spec.Templates {
		t := &source.Spec.Templates[i]
		if t.Name != source.Spec.Entrypoint || t.DAG == nil {
			continue
		}
		return i, failureTargets(t.DAG, live, holds)
	}
	return 0, ""
}

func failureTargets(dag *wf.DAGTemplate, w *wf.Workflow, holds []pausedHold) string {
	done, selected := map[string]bool{}, map[string]bool{}
	for _, n := range w.Status.Nodes {
		if n.BoundaryID != w.Name || n.IsExitNode() {
			continue
		}
		// Dropping an existing unfinished node from the targets could leave
		// Argo waiting on that node forever. Use Stop to drain it instead.
		if !n.Fulfilled() {
			return ""
		}
		done[strings.TrimPrefix(n.Name, w.Name+".")] = true
	}
	for _, h := range holds {
		n := w.Status.Nodes[h.Node]
		if n.BoundaryID == w.Name && n.Phase.FailedOrError() {
			selected[strings.TrimPrefix(n.Name, w.Name+".")] = true
		}
	}
	if len(selected) == 0 {
		return ""
	}
	return dependentTargets(dag, done, selected)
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
	failed := len(selected)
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
	if len(selected) == failed {
		return ""
	}
	var targets []string
	for i := range dag.Tasks {
		if name := dag.Tasks[i].Name; selected[name] {
			targets = append(targets, name)
		}
	}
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
			if t.Name == successor.Spec.Entrypoint && t.DAG != nil {
				changes = append(changes, map[string]any{"op": "add", "path": targetPath(i), "value": t.DAG.Target})
			}
		}
	}
	return changes
}
