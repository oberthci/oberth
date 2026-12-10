package argojob

import (
	"encoding/json"
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

// Native status caches only resolved library calls. The sealed admission also
// supplies calls that were skipped or have not yet been materialized by Argo.
func checkFromRetryScope(w, retry *wf.Workflow, snapshots []admissioncontract.TemplateSnapshot) error {
	if err := checkFromRetries(w, retry); err != nil || len(snapshots) == 0 {
		return err
	}
	sealed := w.DeepCopy()
	if sealed.Status.StoredTemplates == nil {
		sealed.Status.StoredTemplates = map[string]wf.Template{}
	}
	for _, snapshot := range snapshots {
		var spec wf.WorkflowSpec
		if err := json.Unmarshal(snapshot.Spec, &spec); err != nil {
			return resumeRefusal("upstream retry unavailable", "sealed templates are unresolved")
		}
		for _, authored := range spec.Templates {
			t, err := defaults.Template(w.Spec.TemplateDefaults, &authored)
			if err != nil {
				return err
			}
			sealed.Status.StoredTemplates["namespaced/"+snapshot.Name+"/"+t.Name] = *t
		}
	}
	return checkFromRetries(sealed, retry)
}

// Inspect Argo's pure reset plan before accepting an operation. Retained
// ancestors can recreate descendants, so their retry declarations also matter.
func checkFromRetries(w, retry *wf.Workflow) error {
	if w.Spec.RetryStrategy != nil || w.Spec.TemplateDefaults != nil && w.Spec.TemplateDefaults.RetryStrategy != nil {
		return fromRetryRefusal()
	}
	for id, n := range w.Status.Nodes {
		if _, kept := retry.Status.Nodes[id]; kept {
			continue
		}
		if n.Type == wf.NodeTypeRetry || resetTemplateRetries(w, n, nodeTemplate(w, n, admissioncontract.MaxNestingDepth), admissioncontract.MaxNestingDepth) || resetAncestorRetry(w, n) {
			return fromRetryRefusal()
		}
	}
	return nil
}

func resetAncestorRetry(w *wf.Workflow, n wf.NodeStatus) bool {
	for _, parent := range w.Status.Nodes {
		if !underPath(n.Name, parent.Name) {
			continue
		}
		t := nodeTemplate(w, parent, admissioncontract.MaxNestingDepth)
		if parent.Type == wf.NodeTypeRetry || t != nil && (t.RetryStrategy != nil || resetInvocationHooks(w, parent, t, n.Name)) {
			return true
		}
	}
	return false
}

// A removed DAG/steps node can recreate calls absent from native status.
// Resolve those calls within the same sealed local or library template scope.
func resetTemplateRetries(w *wf.Workflow, n wf.NodeStatus, t *wf.Template, depth int) bool {
	if t == nil {
		return false
	}
	if t.RetryStrategy != nil {
		return true
	}
	if depth == 0 {
		return false
	}
	n = retryTemplateOwner(n)
	callRetries := func(call wf.TemplateReferenceHolder) bool {
		child := n
		child.TemplateName, child.TemplateRef = call.GetTemplateName(), call.GetTemplateRef()
		target := call.GetTemplate()
		if target == nil {
			target = nodeTemplate(w, child, admissioncontract.MaxNestingDepth)
		}
		return resetTemplateRetries(w, child, target, depth-1)
	}
	for _, call := range resetCalls(t) {
		if callRetries(&call) || resetHooksRetry(w, n, call, depth-1) {
			return true
		}
	}

	return false
}

func resetCalls(t *wf.Template) []wf.WorkflowStep {
	calls := []wf.WorkflowStep{}
	if t.DAG != nil {
		for _, call := range t.DAG.Tasks {
			calls = append(calls, wf.WorkflowStep{Template: call.Template, TemplateRef: call.TemplateRef, Inline: call.Inline, Hooks: call.Hooks, OnExit: call.OnExit})
		}
	}
	for _, group := range t.Steps {
		calls = append(calls, group.Steps...)
	}
	return calls
}

// Invocation hooks live on the caller, outside the called template.
func resetInvocationHooks(w *wf.Workflow, parent wf.NodeStatus, t *wf.Template, name string) bool {
	parent = retryTemplateOwner(parent)
	if t.DAG != nil {
		for _, call := range t.DAG.Tasks {
			if underPath(name, parent.Name+"."+call.Name) && resetHooksRetry(w, parent, wf.WorkflowStep{Hooks: call.Hooks, OnExit: call.OnExit}, admissioncontract.MaxNestingDepth) {
				return true
			}
		}
	}
	for i, group := range t.Steps {
		for _, call := range group.Steps {
			if underPath(name, fmt.Sprintf("%s[%d].%s", parent.Name, i, call.Name)) && resetHooksRetry(w, parent, call, admissioncontract.MaxNestingDepth) {
				return true
			}
		}
	}
	return false
}

func resetHooksRetry(w *wf.Workflow, parent wf.NodeStatus, call wf.WorkflowStep, depth int) bool {
	check := func(name string, ref *wf.TemplateRef) bool {
		n := parent
		n.TemplateName, n.TemplateRef = name, ref
		return resetTemplateRetries(w, n, nodeTemplate(w, n, admissioncontract.MaxNestingDepth), depth)
	}
	if call.OnExit != "" && check(call.OnExit, nil) {
		return true
	}
	for _, hook := range call.Hooks {
		if check(hook.Template, hook.TemplateRef) {
			return true
		}
	}
	return false
}

func retryTemplateOwner(n wf.NodeStatus) wf.NodeStatus {
	if ref := n.TemplateRef; ref != nil {
		scope := wf.ResourceScopeNamespaced
		if ref.ClusterScope {
			scope = wf.ResourceScopeCluster
		}
		n.TemplateScope = string(scope) + "/" + ref.Name
	}
	return n
}

func fromRetryRefusal() error {
	return publicerr.New(publicerr.InvalidTransition, "rerun from step: retry in reset scope", "fix the step and push, or remove retryStrategy from the reset scope", nil)
}
