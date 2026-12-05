package argoworkflow

import (
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

// Ordering belongs to a call-site invocation, while taint and hold eligibility
// belong to a template. A repeated template is safe only if every pair of its
// invocations proves the same order.
type holdVolumeInvocation struct {
	node      *node
	call      *call
	route     []*holdVolumeInvocation
	uncertain bool
	repeated  bool
	hook      bool
	exitOwner *holdVolumeInvocation
}

type holdVolumeOrdering struct {
	reachable   map[*node]bool
	invocations map[*node][]*holdVolumeInvocation
	parents     map[*node]map[*call]map[*call]bool
	retry       *wf.RetryStrategy
	fresh       bool
	visits      int
	exhausted   bool
}

func (g *graph) holdVolumeOrder() *holdVolumeOrdering {
	gc := g.workflow.Spec.VolumeClaimGC
	o := &holdVolumeOrdering{
		reachable: map[*node]bool{}, invocations: map[*node][]*holdVolumeInvocation{},
		parents: map[*node]map[*call]map[*call]bool{}, retry: g.workflow.Spec.RetryStrategy,
		fresh: len(g.workflow.Spec.VolumeClaimTemplates) > 0 && gc != nil && gc.Strategy == wf.VolumeClaimGCOnCompletion,
	}
	var entry *holdVolumeInvocation
	for _, c := range g.roots {
		invocation := holdVolumeInvocation{call: c, uncertain: c.path != "spec.entrypoint", hook: c.path != "spec.entrypoint"}
		if o.fresh && c.suffix == "onExit" {
			invocation.uncertain, invocation.exitOwner = false, entry
		}
		visited := o.visit(invocation)
		if c.path == "spec.entrypoint" {
			entry = visited
		}
	}
	if o.exhausted {
		// No partial traversal may hide a writer. Without bounded complete
		// routes, every template is a possible volume user and none is ordered.
		for _, n := range g.nodes {
			o.reachable[n] = true
		}
	}
	return o
}

func (o *holdVolumeOrdering) visit(invocation holdVolumeInvocation) *holdVolumeInvocation {
	c := invocation.call
	if c.inspectionOnly || o.exhausted {
		return nil
	}
	invocation.repeated = invocation.repeated || c.dynamic || c.items != nil || len(c.candidates) > 0
	invocation.uncertain = invocation.uncertain || invocation.repeated
	visited := o.visitTarget(c.target, invocation)
	for _, n := range c.candidates {
		o.visitTarget(n, invocation)
	}
	for _, hook := range c.hooks {
		h := holdVolumeInvocation{call: hook, route: invocation.route, uncertain: true, repeated: invocation.repeated, hook: true}
		if o.fresh && hook.suffix == "onExit" && visited != nil {
			h.uncertain, h.exitOwner = visited.uncertain, visited
		}
		o.visit(h)
	}
	return visited
}

func (o *holdVolumeOrdering) visitTarget(n *node, invocation holdVolumeInvocation) *holdVolumeInvocation {
	if n == nil {
		return nil
	}
	o.visits++
	if o.exhausted || o.visits > maxInspectionNodes {
		o.exhausted = true
		return nil
	}
	for _, ancestor := range invocation.route {
		if ancestor.node == n {
			o.exhausted = true
			return nil
		}
	}
	invocation.node = n
	invocation.uncertain = invocation.uncertain || holdMayStillRun(n.template) || !o.fresh && holdFailureContinuation(n.template)
	i := &invocation
	i.route = append(slices.Clone(i.route), i)
	o.invocations[n] = append(o.invocations[n], i)
	o.reachable[n] = true
	o.visitChildren(i)
	return i
}

func (o *holdVolumeOrdering) visitChildren(i *holdVolumeInvocation) {
	n := i.node
	retry := n.template.RetryStrategy
	if retry == nil {
		retry = o.retry
	}
	mayReplay := retry != nil && !holdRetryDisabled(retry)
	for _, child := range n.calls {
		// A retrying group can replay S after P has already persisted bytes.
		o.visit(holdVolumeInvocation{call: child, route: i.route, uncertain: i.uncertain || mayReplay, repeated: i.repeated || mayReplay})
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
	if o == nil || o.exhausted || s == nil || p == nil || s == p || len(o.invocations[s]) == 0 || len(o.invocations[p]) == 0 {
		return false
	}
	if len(o.invocations[s]) > maxInspectionNodes/len(o.invocations[p]) {
		return false
	}
	for _, first := range o.invocations[s] {
		for _, second := range o.invocations[p] {
			if !o.beforeInvocation(first, second) {
				return false
			}
		}
	}
	return true
}

func (o *holdVolumeOrdering) beforeInvocation(s, p *holdVolumeInvocation) bool {
	if o.fresh && o.beforeExit(s, p) {
		return true
	}
	if s.uncertain || p.uncertain {
		return false
	}
	parent, first, second := holdDivergentCalls(s.route, p.route)
	if parent == nil || first.hook || second.hook {
		return false // Hooks are not step groups or DAG tasks of their parent.
	}
	if parent.template.DAG == nil {
		return first.call.stepGroup < second.call.stepGroup
	}
	dependencies, ok := o.parents[parent]
	if !ok {
		dependencies = holdVolumeDependencies(parent, o.fresh)
		o.parents[parent] = dependencies
	}
	return holdDependencyBefore(first.call, second.call, dependencies, map[*call]bool{})
}

func holdDivergentCalls(a, b []*holdVolumeInvocation) (*node, *holdVolumeInvocation, *holdVolumeInvocation) {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if i == 0 || i == len(a) || i == len(b) {
		return nil, nil, nil // Different roots or overlapping invocations.
	}
	return a[i-1].node, a[i], b[i]
}

// Exit hooks start after their owner finishes, retries included. This window
// cannot survive terminal resume on a kept claim; completion GC also makes
// terminal resume ineligible in internal/argojob.
func (o *holdVolumeOrdering) beforeExit(s, p *holdVolumeInvocation) bool {
	if s.repeated || p.repeated || holdMayStillRun(s.node.template) {
		return false
	}
	for _, hook := range p.route {
		owner := hook.exitOwner
		if owner == nil || owner.repeated || len(hook.route) > 1 && owner.uncertain {
			continue
		}
		if slices.Contains(s.route, owner) {
			return true
		}
		if len(hook.route) > 1 && o.beforeInvocation(s, owner) {
			return true
		}
	}
	return false
}

func holdVolumeDependencies(n *node, fresh bool) map[*call]map[*call]bool {
	if !fresh && holdFailureContinuation(n.template) {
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
