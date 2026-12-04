package argoworkflow

import (
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

type holdVolumeOrdering struct {
	reachable map[*node]bool
	uncertain map[*node]bool
	routes    map[*node][]*call
	parents   map[*node]map[*call]map[*call]bool
	retry     *wf.RetryStrategy
}

func (g *graph) holdVolumeOrder() *holdVolumeOrdering {
	o := &holdVolumeOrdering{reachable: map[*node]bool{}, uncertain: map[*node]bool{}, routes: map[*node][]*call{}, parents: map[*node]map[*call]map[*call]bool{}, retry: g.workflow.Spec.RetryStrategy}
	for _, c := range g.roots {
		o.visit(c, nil, c.path != "spec.entrypoint")
	}
	return o
}

func (o *holdVolumeOrdering) visit(c *call, route []*call, uncertain bool) {
	if c.inspectionOnly {
		return
	}
	uncertain = uncertain || c.dynamic || c.items != nil || len(c.candidates) > 0
	for _, n := range append([]*node{c.target}, c.candidates...) {
		o.visitTarget(n, c, route, uncertain)
	}
	for _, hook := range c.hooks {
		o.visit(hook, route, true)
	}
}

func (o *holdVolumeOrdering) visitTarget(n *node, c *call, route []*call, uncertain bool) {
	if n == nil || o.uncertain[n] {
		return
	}
	uncertain = uncertain || o.reachable[n] || holdMayStillRun(n.template) || holdFailureContinuation(n.template)
	o.uncertain[n] = uncertain
	if !o.reachable[n] {
		o.routes[n] = append(slices.Clone(route), c)
	}
	o.reachable[n] = true
	retry := n.template.RetryStrategy
	if retry == nil {
		retry = o.retry
	}
	// A retrying group can replay S after P has already persisted bytes.
	for _, child := range n.calls {
		o.visit(child, o.routes[n], uncertain || retry != nil)
	}
}

func holdMayStillRun(t *wf.Template) bool {
	// Without a static termination proof, companions may outlive main.
	if t.Daemon != nil && *t.Daemon || len(t.Sidecars) > 0 || t.ContainerSet != nil && len(t.ContainerSet.Containers) > 1 {
		return true
	}
	return slices.ContainsFunc(t.InitContainers, func(c wf.UserContainer) bool {
		return c.RestartPolicy != nil && *c.RestartPolicy == core.ContainerRestartPolicyAlways
	})
}

func holdFailureContinuation(t *wf.Template) bool {
	// A tolerated failure can be resumed on the kept claim after later
	// writers, including when that failure belongs to a nested invocation.
	for _, group := range t.Steps {
		for _, step := range group.Steps {
			if step.ContinuesOn(wf.NodeFailed) || step.ContinuesOn(wf.NodeError) {
				return true
			}
		}
	}
	if t.DAG != nil {
		for _, task := range t.DAG.Tasks {
			_, successOnly := holdSuccessDependencies(&task)
			// A failure branch can let this DAG succeed with failed children.
			// Its success cannot prove those children safe from native replay.
			if !successOnly || task.ContinuesOn(wf.NodeFailed) || task.ContinuesOn(wf.NodeError) {
				return true
			}
		}
	}
	return false
}

func (o *holdVolumeOrdering) before(s, p *node) bool {
	if o == nil || s == nil || p == nil || s == p || o.uncertain[s] || o.uncertain[p] {
		return false
	}
	parent, first, second := holdDivergentCalls(o.routes[s], o.routes[p])
	if parent == nil {
		return false
	}
	if parent.template.DAG == nil {
		return first.stepGroup < second.stepGroup
	}
	dependencies, ok := o.parents[parent]
	if !ok {
		dependencies = holdVolumeDependencies(parent)
		o.parents[parent] = dependencies
	}
	return holdDependencyBefore(first, second, dependencies, map[*call]bool{})
}

func holdDivergentCalls(a, b []*call) (*node, *call, *call) {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if i == 0 || i == len(a) || i == len(b) {
		return nil, nil, nil // Different roots or overlapping invocations.
	}
	return a[i-1].target, a[i], b[i]
}

func holdVolumeDependencies(n *node) map[*call]map[*call]bool {
	if holdFailureContinuation(n.template) {
		return nil
	}
	parents := map[*call]map[*call]bool{}
	named := map[string]*call{}
	for _, c := range n.calls {
		named[c.name] = c
		parents[c] = map[*call]bool{}
	}
	for i := range n.template.DAG.Tasks {
		task := &n.template.DAG.Tasks[i]
		dependencies, ok := holdDependsTasks(task, named)
		if !ok {
			return nil // No proof from an unresolved or invalid depends expression.
		}
		for _, name := range dependencies {
			parents[named[task.Name]][named[name]] = true
		}
	}
	active, done := map[*call]bool{}, map[*call]bool{}
	for _, c := range n.calls {
		if holdDependencyCycle(c, parents, active, done) {
			return nil
		}
	}
	return parents
}

func holdDependencyCycle(c *call, parents map[*call]map[*call]bool, active, done map[*call]bool) bool {
	if done[c] {
		return false
	}
	if active[c] {
		return true
	}
	active[c] = true
	for p := range parents[c] {
		if holdDependencyCycle(p, parents, active, done) {
			return true
		}
	}
	delete(active, c)
	done[c] = true
	return false
}

func holdDependencyBefore(s, p *call, parents map[*call]map[*call]bool, visited map[*call]bool) bool {
	if visited[p] {
		return false
	}
	visited[p] = true
	for ancestor := range parents[p] {
		if ancestor == s || holdDependencyBefore(s, ancestor, parents, visited) {
			return true
		}
	}
	return false
}
