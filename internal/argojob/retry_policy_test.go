package argojob_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/yaml"
)

const helmRetryYAML = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: checks
  templates:
  - name: checks
    dag:
      tasks:
      - {name: validate, template: validate}
      - {name: verify-immutability, template: verify-immutability}
  - name: validate
    retryStrategy: &errorRetry
      limit: 2
      retryPolicy: OnError
      backoff: {duration: 30s, factor: 2}
    container:
      image: example.test/shell:1
      command: [bash, -c]
      args: ['exit 7']
  - name: verify-immutability
    retryStrategy: *errorRetry
    container:
      image: example.test/tools:1
      command: [bash, -c]
      args: ['exit 7']
`

const terraformRetryYAML = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: checks
  templates:
  - name: checks
    dag:
      tasks:
      - {name: validate, template: validate}
      - {name: build-tfplan, template: build-tfplan}
      - {name: contract-copies, template: contract-copies}
      - {name: bash-tests, template: bash-tests}
      - {name: tfplan-test, template: tfplan-test}
      - {name: release-index, template: release-index}
      - {name: residue-lint, template: residue-lint}
  - name: validate
    container:
      image: example.test/tools:1
      command: [bash, -c]
      args: ['exit 0']
  - name: build-tfplan
    container:
      image: example.test/tools:1
      command: [bash, -c]
      args: ['exit 0']
  - name: contract-copies
    retryStrategy: &errorRetry
      limit: 2
      retryPolicy: OnError
      backoff: {duration: 30s, factor: 2}
    container:
      image: example.test/shell:1
      command: [/usr/bin/env, bash, -c]
      args: ['exit 7']
  - name: bash-tests
    retryStrategy: *errorRetry
    container:
      image: example.test/shell:1
      command: [/usr/bin/env]
      args: [bash, -euo, pipefail, -c, 'exit 7']
  - name: tfplan-test
    retryStrategy: *errorRetry
    container:
      image: example.test/tools:1
      command: [/usr/bin/env, bash]
      args: [-c, 'exit 7']
  - name: release-index
    retryStrategy: *errorRetry
    container:
      image: example.test/shell:1
      command: [/usr/bin/env, bash, -euo, pipefail, -c]
      args: ['exit 7']
  - name: residue-lint
    retryStrategy: *errorRetry
    container:
      image: example.test/tools:1
      command: [/usr/bin/env, MODE=check, bash, -c]
      args: ['exit 7']
`

func retryRunWorkflow(t *testing.T, run string) *wf.Workflow {
	t.Helper()
	document := helmRetryYAML
	if run == "terraform" {
		document = terraformRetryYAML
	}
	var w wf.Workflow
	if err := yaml.UnmarshalStrict([]byte(document), &w); err != nil {
		t.Fatal(err)
	}
	return &w
}

func TestAssistProductionRetryShapes(t *testing.T) {
	t.Parallel()
	for _, run := range []string{"helm", "terraform"} {
		t.Run(run, func(t *testing.T) {
			w := retryRunWorkflow(t, run)
			checkErrorRetryArming(t, w, prepareExplicitCommands(t, w))
		})
	}
}

func checkErrorRetryArming(t *testing.T, w *wf.Workflow, view admissioncontract.PreparedView) {
	t.Helper()
	if len(view.Plan.Entries) != len(w.Spec.Templates)-1 {
		t.Fatal(view.Plan)
	}
	for _, entry := range view.Plan.Entries {
		original := w.GetTemplateByName(entry.Template)
		leaf := view.Workflow.GetTemplateByName(entry.Template)
		want := append([]string{"/oberth-hold/bin/oberth-hold", "run", "--"}, original.Container.Command...)
		if !entry.HoldArmed || !entry.HoldEligible || entry.HoldRefusal != "" {
			t.Fatal(entry)
		}
		if !slices.Equal(leaf.Container.Command, want) || !slices.Equal(leaf.Container.Args, original.Container.Args) || leaf.Container.Image != original.Container.Image {
			t.Fatal(leaf.Container)
		}
		if original.RetryStrategy != nil && !reflect.DeepEqual(leaf.RetryStrategy, original.RetryStrategy) {
			t.Fatal("authored retry/backoff changed", leaf.RetryStrategy, original.RetryStrategy)
		}
		checkFirstFailureHoldGate(t, leaf)
	}
}

func TestAssistFailureRetryPoliciesStayUnarmed(t *testing.T) {
	t.Parallel()
	for _, run := range []string{"helm", "terraform"} {
		for _, policy := range []wf.RetryPolicy{"", wf.RetryPolicyAlways, wf.RetryPolicyOnFailure, wf.RetryPolicyOnTransientError} {
			for _, limit := range []int{0, 2} {
				t.Run(fmt.Sprintf("%s/%s/%d", run, policy, limit), func(t *testing.T) {
					w := retryRunWorkflow(t, run)
					for i := range w.Spec.Templates {
						if retry := w.Spec.Templates[i].RetryStrategy; retry != nil {
							retry.RetryPolicy = policy
							retry.Limit = new(intstr.FromInt(limit))
						}
					}
					checkFailureRetryArming(t, w, prepareExplicitCommands(t, w))
				})
			}
		}
	}
}

func checkFailureRetryArming(t *testing.T, w *wf.Workflow, view admissioncontract.PreparedView) {
	t.Helper()
	for _, entry := range view.Plan.Entries {
		original := w.GetTemplateByName(entry.Template)
		armed := view.Workflow.GetTemplateByName(entry.Template).Container.Command[0] == "/oberth-hold/bin/oberth-hold"
		if original.RetryStrategy == nil {
			if !armed || !entry.HoldArmed {
				t.Fatal("ordinary leaf unarmed", entry)
			}
			continue
		}
		if armed || entry.HoldArmed || entry.HoldEligible || entry.UnarmedReason() != "not armed: retries on failure" {
			t.Fatal(entry)
		}
	}
}

func TestAssistInheritedErrorRetryPolicies(t *testing.T) {
	t.Parallel()
	w := errorRetryWorkflow(t, wf.RetryPolicyOnError, "leaf")
	checkErrorRetryArming(t, w, prepareExplicitCommands(t, w))
}

func TestAssistErrorRetryAncestorsStayUnarmed(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"workflow", "defaults", "group", "override"} {
		for _, kind := range []string{"dag", "steps"} {
			t.Run(scope+"/"+kind, func(t *testing.T) {
				checkErrorRetryAncestor(t, scope, kind)
			})
		}
	}
}

func errorRetryWorkflow(t *testing.T, policy wf.RetryPolicy, scope string) *wf.Workflow {
	t.Helper()
	w := retryRunWorkflow(t, "helm")
	retry := w.Spec.Templates[1].RetryStrategy.DeepCopy()
	retry.RetryPolicy = policy
	for i := 1; i < len(w.Spec.Templates); i++ {
		w.Spec.Templates[i].RetryStrategy = nil
	}
	switch scope {
	case "leaf":
		for i := 1; i < len(w.Spec.Templates); i++ {
			w.Spec.Templates[i].RetryStrategy = retry.DeepCopy()
		}
	case "workflow":
		w.Spec.RetryStrategy = retry
	case "defaults":
		w.Spec.TemplateDefaults = &wf.Template{RetryStrategy: retry}
	case "group":
		w.Spec.Templates[0].RetryStrategy = retry
	case "override":
		w.Spec.RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyAlways}
		for i := range w.Spec.Templates {
			w.Spec.Templates[i].RetryStrategy = retry.DeepCopy()
		}
	}
	return w
}

func TestAssistFailureRetryAncestorRefusesErrorOnlyLeaf(t *testing.T) {
	t.Parallel()
	w := retryRunWorkflow(t, "helm")
	w.Spec.Templates[0].RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyOnFailure}
	view := prepareExplicitCommands(t, w)
	for _, entry := range view.Plan.Entries {
		if entry.HoldArmed || entry.HoldEligible || entry.UnarmedReason() != "not armed: retries on failure" {
			t.Fatal(entry)
		}
	}
}

func checkFirstFailureHoldGate(t *testing.T, leaf *wf.Template) {
	t.Helper()
	values := map[string]string{}
	for _, env := range leaf.Container.Env {
		values[env.Name] = env.Value
	}
	if values["OBERTH_HOLD_ATTEMPT"] != "0" || values["OBERTH_HOLD_LIMIT"] != "0" {
		t.Fatal("failed exit would wait for error retries", values)
	}
}

func TestAssistTransientRetryPoliciesStayUnarmed(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"leaf", "workflow", "defaults", "group", "override"} {
		t.Run(scope, func(t *testing.T) {
			w := errorRetryWorkflow(t, wf.RetryPolicyOnTransientError, scope)
			view := prepareExplicitCommands(t, w)
			for _, entry := range view.Plan.Entries {
				leaf := view.Workflow.GetTemplateByName(entry.Template)
				if entry.HoldArmed || entry.HoldEligible || entry.UnarmedReason() != "not armed: retries on failure" || leaf.Container.Command[0] == "/oberth-hold/bin/oberth-hold" {
					t.Fatal("transient errors can retry a failed main exit", scope, entry, leaf.Container)
				}
			}
		})
	}
}

func checkErrorRetryAncestor(t *testing.T, scope, kind string) {
	t.Helper()
	w := errorRetryWorkflow(t, wf.RetryPolicyOnError, scope)
	group := &w.Spec.Templates[0]
	if kind == "steps" {
		group.DAG = nil
		group.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "validate", Template: "validate"}, {Name: "verify-immutability", Template: "verify-immutability"}}}}
	} else {
		group.DAG.FailFast = new(false)
	}
	view := prepareExplicitCommands(t, w)
	for _, entry := range view.Plan.Entries {
		leaf := view.Workflow.GetTemplateByName(entry.Template)
		if entry.HoldArmed || entry.HoldEligible || entry.UnarmedReason() != "not armed: retries on failure" || leaf.Container.Command[0] == "/oberth-hold/bin/oberth-hold" {
			t.Fatal("retried group can replay a released child", entry, leaf.Container)
		}
	}
	for i := range w.Spec.Templates {
		if !reflect.DeepEqual(view.Workflow.Spec.Templates[i].RetryStrategy, w.Spec.Templates[i].RetryStrategy) {
			t.Fatal("authored group retry changed")
		}
	}
}
