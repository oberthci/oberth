package argojob_test

import (
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func sharedVolumeTaintWorkflow(shape string) *wf.Workflow {
	w := secretTaintWorkflow(shape)
	w.Spec.Volumes = []core.Volume{{Name: "shared", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "build-cache"}}}}
	for i := range 2 {
		w.Spec.Templates[i].Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/shared"}}
	}
	return w
}

func perRunVolumeTaintWorkflow(shape string) *wf.Workflow {
	w := sharedVolumeTaintWorkflow(shape)
	w.Spec.Volumes = nil
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "shared"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	return w
}

func TestHoldSharedVolumeTimeAndMountModeAdmission(t *testing.T) {
	for _, shape := range []string{"tasks", "steps"} {
		for _, scenario := range []string{"ancestor", "named ancestor", "descendant", "concurrent", "readonly producer", "readonly claim", "readonly consumer", "readonly producer with writer", "workflow exit", "parent retry", "continue failed", "continue errored"} {
			t.Run(shape+"/"+scenario, func(t *testing.T) { checkHoldVolumeScenario(t, shape, scenario) })
		}
	}
}

func checkHoldVolumeScenario(t *testing.T, shape, scenario string) {
	t.Helper()
	w := perRunVolumeTaintWorkflow(shape)
	if scenario == "named ancestor" || scenario == "readonly claim" {
		w = sharedVolumeTaintWorkflow(shape)
	}
	setHoldVolumeOrdering(w, scenario)
	setHoldVolumeMode(w, scenario)
	safe := map[string]bool{"ancestor": true, "readonly producer": true, "readonly claim": true}[scenario]
	view := prepareDeadlineHold(t, w).View()
	armed, total := map[bool]int{true: 2, false: 1}[safe], 2
	if counts, ok := map[string][2]int{"workflow exit": {2, 3}, "parent retry": {0, 2}}[scenario]; ok {
		armed, total = counts[0], counts[1]
	}
	checkArmingFloor(t, view.Plan, armed, total)
	for _, entry := range view.Plan.Entries {
		if entry.Name == "consume" && (entry.HoldArmed != safe || entry.HoldEligible != safe || entry.SecretRoute == safe) {
			t.Fatal("shared storage ordering or mount mode classified incorrectly", entry)
		}
	}
	if !safe {
		reason := "input from a secret step"
		if scenario == "parent retry" {
			reason = "inside replayable group"
		}
		checkTaintAdmission(t, view, "consumer", reason)
	}
	checkArmedWrappers(t, view)
}

func setHoldVolumeOrdering(w *wf.Workflow, scenario string) {
	group := &w.Spec.Templates[2]
	switch scenario {
	case "ancestor", "named ancestor", "workflow exit", "parent retry", "continue failed", "continue errored":
		setHoldVolumeAncestor(group)
	case "concurrent":
		if group.DAG != nil {
			group.DAG.Tasks[1].Dependencies = nil
		} else {
			group.Steps[0].Steps = append(group.Steps[0].Steps, group.Steps[1].Steps...)
			group.Steps = group.Steps[:1]
		}
	}
	if scenario == "workflow exit" {
		w.Spec.OnExit = w.Spec.Templates[0].Name
	}
	if scenario == "parent retry" {
		group.RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(1)), RetryPolicy: wf.RetryPolicyOnError}
	}
	if scenario == "continue failed" || scenario == "continue errored" {
		continuation := &wf.ContinueOn{Failed: scenario == "continue failed", Error: scenario == "continue errored"}
		if group.DAG != nil {
			group.DAG.Tasks[1].ContinueOn = continuation
		} else {
			group.Steps[0].Steps[0].ContinueOn = continuation
		}
	}
}

func setHoldVolumeAncestor(group *wf.Template) {
	if group.DAG != nil {
		group.DAG.Tasks[1].Dependencies = nil
		group.DAG.Tasks[0].Dependencies = []string{"consume"}
	} else {
		group.Steps[0], group.Steps[1] = group.Steps[1], group.Steps[0]
	}
}

func setHoldVolumeMode(w *wf.Workflow, scenario string) {
	producer, consumer := &w.Spec.Templates[0], &w.Spec.Templates[1]
	switch scenario {
	case "named ancestor":
		// Named claims can retain secrets even for read-only readers that
		// precede this run's writer. Keep that taint fence observable.
		consumer.Container.VolumeMounts[0].ReadOnly = true
	case "readonly producer", "readonly producer with writer":
		producer.Container.VolumeMounts[0].ReadOnly = true
		if scenario == "readonly producer with writer" {
			producer.Sidecars = []wf.UserContainer{{Container: core.Container{Name: "writer", Image: "example.test/writer:1", Command: []string{"true"}, VolumeMounts: consumer.Container.VolumeMounts}}}
		}
	case "readonly claim":
		w.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly = true
	case "readonly consumer":
		consumer.Container.VolumeMounts[0].ReadOnly = true
	}
}

func TestHoldSharedVolumeDependsAdmission(t *testing.T) {
	for _, tc := range []struct {
		expression string
		safe       bool
	}{
		{"consume.Succeeded", true},
		{"(consume.Succeeded && other.Succeeded)", true},
		{"consume", true},
		{"consume.Failed", false},
		{"consume.Errored", false},
		{"consume.Skipped", false},
		{"consume.Omitted", false},
		{"consume.Daemoned", false},
		{"!consume.Failed", false},
		{"(consume.Succeeded || consume.Skipped) && !consume.Failed", false},
		{"consume.Succeeded || other.Succeeded", false},
	} {
		t.Run(tc.expression, func(t *testing.T) {
			w := perRunVolumeTaintWorkflow("tasks")
			group := &w.Spec.Templates[2]
			group.DAG.Tasks[1].Dependencies = nil
			group.DAG.Tasks[0].Depends = tc.expression
			other := *w.Spec.Templates[1].DeepCopy()
			other.Name = "other"
			other.Container.VolumeMounts = nil
			group.DAG.Tasks = append(group.DAG.Tasks, wf.DAGTask{Name: "other", Template: "other"})
			w.Spec.Templates = append(w.Spec.Templates, other)
			view := prepareDeadlineHold(t, w).View()
			armed := 2
			if tc.safe {
				armed = 3
			} else {
				// Failed tasks can be retried on the kept claim after the
				// secret writer has run; completion alone is not a proof.
				checkTaintAdmission(t, view, "consumer", "input from a secret step")
			}
			checkArmingFloor(t, view.Plan, armed, 3)
			checkArmedWrappers(t, view)
		})
	}
}

func TestHoldRepeatedVolumeTemplateRefusedAsOneUnit(t *testing.T) {
	w := perRunVolumeTaintWorkflow("tasks")
	group := &w.Spec.Templates[2]
	setHoldVolumeAncestor(group)
	group.DAG.Tasks = append(group.DAG.Tasks, wf.DAGTask{Name: "concurrent", Template: w.Spec.Templates[1].Name})
	view := prepareDeadlineHold(t, w).View()
	// One call precedes the writer and another can overlap it. They share a
	// template and wrapper, so both calls retain the conservative decision.
	checkArmingFloor(t, view.Plan, 1, 3)
	checkTaintAdmission(t, view, "consumer", "input from a secret step")
	checkArmedWrappers(t, view)
}

func TestHoldSharedVolumeNestedTemplateRefOrderAdmission(t *testing.T) {
	for _, shape := range []string{"tasks", "steps"} {
		for _, ancestor := range []bool{false, true} {
			t.Run(shape+"/"+map[bool]string{false: "descendant", true: "ancestor"}[ancestor], func(t *testing.T) {
				checkNestedHoldVolumeOrder(t, shape, ancestor)
			})
		}
	}
}

func checkNestedHoldVolumeOrder(t *testing.T, shape string, ancestor bool) {
	t.Helper()
	w := perRunVolumeTaintWorkflow(shape)
	worker := *w.Spec.Templates[1].DeepCopy()
	worker.Name = "worker"
	ref := &wf.TemplateRef{Name: "tools", Template: worker.Name}
	relay := wf.Template{Name: "consumer", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "worker", TemplateRef: ref}}}}
	if shape == "steps" {
		relay.DAG = nil
		relay.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "worker", TemplateRef: ref}}}}
	}
	w.Spec.Templates[1] = relay
	if ancestor {
		setHoldVolumeAncestor(&w.Spec.Templates[2])
	}
	tools := &wf.WorkflowTemplate{ObjectMeta: meta.ObjectMeta{Name: "tools", Namespace: "ci", UID: "tools-uid", ResourceVersion: "1"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{worker}}}
	document, err := json.Marshal(w)
	compositionOK(t, err)
	view := prepareDeadlineDocument(t, document, tools).View()
	found := false
	for _, entry := range view.Plan.Entries {
		if entry.Name == "worker" {
			found = true
			// External templates are not rewritten by the native hold hook.
			if entry.HoldArmed || entry.HoldEligible != ancestor || entry.SecretRoute == ancestor {
				t.Fatal("nested frozen templateRef lost storage ordering", entry)
			}
		}
	}
	if !found || len(view.Templates) != 1 {
		t.Fatal("nested step or frozen template snapshot missing", view.Plan)
	}
	checkArmedWrappers(t, view)
}

func TestHoldSharedVolumeRelayTimeWindowAdmission(t *testing.T) {
	for _, ancestor := range []bool{false, true} {
		for _, named := range []string{"none", "shared", "other"} {
			t.Run(map[bool]string{false: "descendant", true: "ancestor"}[ancestor]+"/named-"+named, func(t *testing.T) {
				checkHoldVolumeRelay(t, ancestor, named)
			})
		}
	}
}

func checkHoldVolumeRelay(t *testing.T, ancestor bool, named string) {
	t.Helper()
	w := perRunVolumeTaintWorkflow("tasks")
	other := *w.Spec.VolumeClaimTemplates[0].DeepCopy()
	other.Name = "other"
	w.Spec.VolumeClaimTemplates = append(w.Spec.VolumeClaimTemplates, other)
	if named != "none" {
		for i, claim := range w.Spec.VolumeClaimTemplates {
			if claim.Name == named {
				w.Spec.VolumeClaimTemplates = append(w.Spec.VolumeClaimTemplates[:i], w.Spec.VolumeClaimTemplates[i+1:]...)
				break
			}
		}
		w.Spec.Volumes = []core.Volume{{Name: named, VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "build-cache"}}}}
	}
	consumer, group := &w.Spec.Templates[1], &w.Spec.Templates[2]
	consumer.Container.VolumeMounts[0].Name = "other"
	relay := *consumer.DeepCopy()
	relay.Name = "relay"
	relay.Container.VolumeMounts = []core.VolumeMount{{Name: "shared", MountPath: "/first", ReadOnly: true}, {Name: "other", MountPath: "/second"}}
	group.DAG.Tasks = append(group.DAG.Tasks, wf.DAGTask{Name: "relay", Template: "relay", Dependencies: []string{"produce"}})
	group.DAG.Tasks[1].Dependencies = []string{"relay"}
	if ancestor {
		setHoldVolumeAncestor(group)
		group.DAG.Tasks[2].Dependencies = nil // Relay can overlap either side.
	}
	w.Spec.Templates = append(w.Spec.Templates, relay)
	view := prepareDeadlineHold(t, w).View()
	armed := 1
	if ancestor && named == "none" {
		armed = 2
	}
	checkArmingFloor(t, view.Plan, armed, 3)
	checkArmedWrappers(t, view)
}
