package argojob_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
)

// Reconcile admitted workflows through the pinned production controller. The
// created Pod must already be bounded while init runs and main has not started.
func TestTimeoutHoldNativeStartupDeadline(t *testing.T) {
	for _, kind := range []string{"container", "script", "inherited", "init"} {
		t.Run(kind, func(t *testing.T) { checkTimeoutHoldNativeStartup(t, kind) })
	}
}

func checkTimeoutHoldNativeStartup(t *testing.T, kind string) {
	t.Helper()
	w := deadlineHoldWorkflow(kind, 60)
	if kind == "init" {
		w.Spec.Templates[0].InitContainers = []wf.UserContainer{{Container: core.Container{Name: "prepare", Image: "example.test/build:1", Command: []string{"sh", "-c", "read line"}}}}
	}
	prepared := prepareDeadlineHold(t, w).View()
	if !prepared.Plan.Entries[0].HoldArmed {
		t.Fatal("startup fixture did not arm")
	}
	directory := t.TempDir()
	raw, err := json.Marshal(prepared.Workflow)
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(filepath.Join(directory, "default.json"), raw, 0600))
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthPodEvidencePods$/^default$")
	command.Env = append(os.Environ(), "OBERTH_POD_EVIDENCE_CASES="+directory)
	if raw, err := controllertest.Output(command); err != nil {
		t.Fatalf("native startup Pod: %v\n%s", err, raw)
	}
	var pods core.PodList
	readNativeJSON(t, filepath.Join(directory, "default.pods.json"), &pods)
	if len(pods.Items) != 1 {
		t.Fatal("missing startup Pod", pods)
	}
	pod := &pods.Items[0]
	if len(pod.Spec.InitContainers) == 0 || len(pod.Status.ContainerStatuses) != 0 {
		t.Fatal("fixture did not observe pre-main startup", pod.Status)
	}
	if pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != 60 {
		t.Error("startup lost authored native deadline", pod.Spec.ActiveDeadlineSeconds)
	}
}
