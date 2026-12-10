package argojob_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func prepareChannelFixture(t *testing.T, w *wf.Workflow) admissioncontract.PreparedView {
	t.Helper()
	document, err := json.Marshal(w)
	compositionOK(t, err)
	r := armingRequest(t, document)
	r.IdentityRequest.Namespace = "pipeline"
	r.Grants = []admissioncontract.GrantEvidence{{Repository: r.Repository, File: r.SelectedFile, Step: "tok", Kind: "cluster-secret", Path: "s", Revision: "operator-approval", State: admissioncontract.StateVerified}}
	policy := argoworkflow.Policy{ServerNamespace: "oberth", ArgoNamespace: "argo",
		Capability: &argoworkflow.Capability{Namespace: "ci", ServiceAccount: "resources", ResourceKinds: []argoworkflow.ResourceKind{{APIVersion: "v1", Kind: "ConfigMap", Actions: []string{"create", "get", "apply"}}}}}
	return prepareArmingRequest(t, r, policy).View()
}

func channelWorkflow(t *testing.T, name string) *wf.Workflow {
	t.Helper()
	document, err := os.ReadFile("testdata/hold-arming/" + name + ".yaml")
	compositionOK(t, err)
	w, err := argoworkflow.Decode(document)
	compositionOK(t, err)
	return w
}

func checkChannelEntry(t *testing.T, view admissioncontract.PreparedView, name, reason string) {
	t.Helper()
	for _, entry := range view.Plan.Entries {
		if entry.Name == name {
			if entry.HoldArmed != (reason == "") || entry.HoldRefusal != admissioncontract.HoldRefusal(reason) {
				t.Fatalf("%s: armed=%t reason=%q, want %q", name, entry.HoldArmed, entry.HoldRefusal, reason)
			}
			t.Logf("%s: armed=%t reason=%q", name, entry.HoldArmed, entry.HoldRefusal)
			return
		}
	}
	t.Fatal("missing channel consumer", name)
}

func TestHoldResourceObjectRelayArming(t *testing.T) {
	for _, file := range []string{"relay", "relay-jq"} {
		for _, action := range []string{"create", "apply"} {
			t.Run(file+"/"+action, func(t *testing.T) {
				w := channelWorkflow(t, file)
				w.Spec.Templates[2].Resource.Action = action
				view := prepareChannelFixture(t, w)
				checkChannelEntry(t, view, "use", "input from a secret step")
				checkArmingFloor(t, view.Plan, 1, 4)
				checkArmedWrappers(t, view)
			})
		}
	}
}

func TestHoldLiteralExpressionArming(t *testing.T) {
	view := prepareChannelFixture(t, channelWorkflow(t, "expr"))
	checkChannelEntry(t, view, "lit", "")
	checkChannelEntry(t, view, "sec", "input from a secret step")
	checkChannelEntry(t, view, "dyn", "input origin unknown")
	checkArmingFloor(t, view.Plan, 2, 4)
	checkArmedWrappers(t, view)
}

func TestHoldExitExpressionSharedClaimArming(t *testing.T) {
	w := channelWorkflow(t, "expr")
	first := *w.Spec.Templates[3].DeepCopy()
	first.Name, first.Inputs, first.Container.Args = "first", wf.Inputs{}, nil
	first.Container.Command = []string{"sh", "-c", "true"}
	first.Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/work"}}
	exit := *first.DeepCopy()
	exit.Name = "exit"
	exit.Container.Args = []string{"{{=workflow.parameters['mode']=='a' ? workflow.parameters['other'] : ''}}"}
	w.Spec.Templates = []wf.Template{first, exit, {Name: "main", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "first", Template: "first"}}}}}
	w.Spec.OnExit = "exit"
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}}}
	view := prepareChannelFixture(t, w)
	checkChannelEntry(t, view, "first", "")
	checkArmingFloor(t, view.Plan, 2, 2)
	checkArmedWrappers(t, view)
}

func TestHoldFailureMessageExitArming(t *testing.T) {
	for _, reference := range []string{"workflow.failures", "=toJson(workflow.failures)"} {
		t.Run(reference, func(t *testing.T) {
			w := channelWorkflow(t, "expr")
			w.Spec.Templates[0].Steps = w.Spec.Templates[0].Steps[:1]
			w.Spec.Templates[1].Outputs = wf.Outputs{}
			exit := &w.Spec.Templates[3]
			exit.Inputs = wf.Inputs{}
			exit.Container.Command = []string{"sh", "-c"}
			exit.Container.Args = []string{"{{" + reference + "}}"}
			w.Spec.OnExit = exit.Name
			view := prepareChannelFixture(t, w)
			checkChannelEntry(t, view, "onExit", "input origin unknown")
			checkArmingFloor(t, view.Plan, 1, 2)
			checkArmedWrappers(t, view)
		})
	}
}

func TestHoldExitRouterClaimArming(t *testing.T) {
	for _, tc := range []struct {
		file         string
		armed, total int
	}{
		{"exit-router-claim", 3, 4},
		{"exit-router-merged-claim", 3, 5},
		{"neg-exit-router-kept-claim", 0, 4},
		{"neg-task-exit-hook-relay", 1, 3},
	} {
		t.Run(tc.file, func(t *testing.T) {
			w := channelWorkflow(t, tc.file)
			if tc.file == "neg-task-exit-hook-relay" {
				// workflow.failures is only available to workflow exit handlers.
				// Use supported task diagnostic text at the native boundary.
				w.Spec.Templates[0].DAG.Tasks[0].Hooks[wf.ExitLifecycleEvent].Arguments.Parameters[0].Value = wf.AnyStringPtr("{{tasks.first.exitCode}}")
			}
			view := prepareChannelFixture(t, w)
			checkArmingFloor(t, view.Plan, tc.armed, tc.total)
			if tc.armed > 0 {
				checkChannelEntry(t, view, "first", "")
			}
			if tc.file == "exit-router-merged-claim" {
				checkChannelEntry(t, view, "second", "")
				checkChannelEntry(t, view, "fence-a", "input origin unknown")
				checkChannelEntry(t, view, "fence-b", "input origin unknown")
			}
			if tc.file == "neg-task-exit-hook-relay" {
				checkChannelEntry(t, view, "reader", "input origin unknown")
			}
			checkArmedWrappers(t, view)
		})
	}
}

func TestHoldNamedResourceRelayArming(t *testing.T) {
	w := channelWorkflow(t, "relay")
	for _, i := range []int{2, 3} {
		w.Spec.Templates[i].Resource.Manifest = strings.ReplaceAll(w.Spec.Templates[i].Resource.Manifest, "relay-{{workflow.name}}", "relay")
	}
	view := prepareChannelFixture(t, w)
	checkChannelEntry(t, view, "use", "input origin unknown")
	checkArmingFloor(t, view.Plan, 1, 4)
	checkArmedWrappers(t, view)
}
