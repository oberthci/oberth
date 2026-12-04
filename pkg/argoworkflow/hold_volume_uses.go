package argoworkflow

import (
	"encoding/json"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

// Native hold wrappers apply to a template. Isolate repeated public leaf calls
// from a single static entrypoint so concurrent and ancestor uses can differ.
// Uses under loops, retries, hooks or shared groups retain their existing fence.
// This happens before admission, source binding and the frozen hold decision.
func (g *graph) isolateHoldVolumeUses() {
	raw, err := json.Marshal(g.workflow.Spec)
	if err != nil {
		return
	}
	remaining := admissioncontract.MaxSourceSpecBytes - len(raw)
	if remaining <= 0 {
		return // Keep large/shared invocations conservative without expansion.
	}
	public := g.holdIsolatedVolumeTemplates()
	for i := range g.workflow.Spec.Templates {
		holdLocalCalls(&g.workflow.Spec.Templates[i], func(name *string, inline **wf.Template, _ bool) {
			if t := public[*name]; t != nil && inline != nil {
				raw, err := json.Marshal(t)
				if err != nil || len(raw) > remaining {
					return
				}
				remaining -= len(raw)
				*inline, *name = t.DeepCopy(), ""
			}
		})
	}
}

func (g *graph) holdIsolatedVolumeTemplates() map[string]*wf.Template {
	uses := map[string]int{}
	dynamic := false
	for i := range g.workflow.Spec.Templates {
		holdNestedLocalCalls(&g.workflow.Spec.Templates[i], func(name *string, _ **wf.Template, _ bool) {
			uses[*name]++
			dynamic = dynamic || strings.Contains(*name, "{{")
		})
	}
	uses[g.workflow.Spec.OnExit]++
	for _, hook := range g.workflow.Spec.Hooks {
		uses[hook.Template]++
	}
	rootUses := g.holdStaticRootUses(uses)
	if dynamic || rootUses == nil {
		return nil
	}
	public := map[string]*wf.Template{}
	for i := range g.workflow.Spec.Templates {
		t := &g.workflow.Spec.Templates[i]
		if uses[t.Name] < 2 || uses[t.Name] != rootUses[t.Name] || !t.IsLeaf() {
			continue
		}
		if g.holdPublicVolumeTemplate(t) {
			public[t.Name] = t
		}
	}
	return public
}

func holdNestedLocalCalls(t *wf.Template, visit func(*string, **wf.Template, bool)) {
	holdLocalCalls(t, visit)
	for _, group := range t.Steps {
		for _, step := range group.Steps {
			if step.Inline != nil {
				holdNestedLocalCalls(step.Inline, visit)
			}
		}
	}
	if t.DAG != nil {
		for _, task := range t.DAG.Tasks {
			if task.Inline != nil {
				holdNestedLocalCalls(task.Inline, visit)
			}
		}
	}
}

func (g *graph) holdPublicVolumeTemplate(t *wf.Template) bool {
	effective, err := defaults.Template(g.workflow.Spec.TemplateDefaults, t)
	if err != nil || UsesCredentials(effective) || holdReadsSecret(effective, g.workflow.Spec.Volumes) || effective.Resource != nil || effective.ServiceAccountName != "" || effective.RetryStrategy != nil || holdVolumeGrant(g.request.Grants, t.Name) {
		return false
	}
	return len(g.holdSharedMounts(effective)) > 0
}

func holdVolumeGrant(grants []admissioncontract.GrantEvidence, name string) bool {
	for _, grant := range grants {
		if (grant.Kind == "secret" || grant.Kind == "identity") && (grant.Step == name || grant.Step == "*") {
			return true
		}
	}
	return false
}

func (g *graph) holdStaticRootUses(uses map[string]int) map[string]int {
	if g.workflow.Spec.RetryStrategy != nil || uses[g.workflow.Spec.Entrypoint] > 0 {
		return nil
	}
	for i := range g.workflow.Spec.Templates {
		t := &g.workflow.Spec.Templates[i]
		if t.Name != g.workflow.Spec.Entrypoint {
			continue
		}
		effective, err := defaults.Template(g.workflow.Spec.TemplateDefaults, t)
		if err != nil || effective.RetryStrategy != nil {
			return nil
		}
		rootUses := map[string]int{}
		holdLocalCalls(t, func(name *string, _ **wf.Template, static bool) {
			if static {
				rootUses[*name]++
			}
		})
		return rootUses
	}
	return nil
}

func holdLocalCalls(t *wf.Template, visit func(*string, **wf.Template, bool)) {
	holdStepCalls(t.Steps, visit)
	if t.DAG == nil {
		return
	}
	for i := range t.DAG.Tasks {
		s := &t.DAG.Tasks[i]
		holdHookUses(s.OnExit, s.Hooks, visit)
		if s.TemplateRef == nil && s.Inline == nil {
			visit(&s.Template, &s.Inline, s.WithItems == nil && s.WithParam == "" && s.WithSequence == nil)
		}
	}
}

func holdStepCalls(steps []wf.ParallelSteps, visit func(*string, **wf.Template, bool)) {
	for i := range steps {
		for j := range steps[i].Steps {
			s := &steps[i].Steps[j]
			holdHookUses(s.OnExit, s.Hooks, visit)
			if s.TemplateRef == nil && s.Inline == nil {
				visit(&s.Template, &s.Inline, s.WithItems == nil && s.WithParam == "" && s.WithSequence == nil)
			}
		}
	}
}

func holdHookUses(onExit string, hooks wf.LifecycleHooks, visit func(*string, **wf.Template, bool)) {
	if onExit != "" {
		visit(&onExit, nil, false)
	}
	for _, hook := range hooks {
		name := hook.Template
		visit(&name, nil, false)
	}
}
