package argojob_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
)

func TestScheduledChildRunSlotNative(t *testing.T) {
	t.Parallel()
	// Cases stay serial: both phases mutate the same child adoption fixture.
	f := newChildFixture(t)
	directory := t.TempDir()
	raw, err := json.Marshal(f.child)
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(filepath.Join(directory, "child.json"), raw, 0600))
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthScheduledChildRunSlot$", "-test.v")
	command.Env = append(command.Env, "OBERTH_SLOTLABEL_CASES="+directory)
	output, err := controllertest.Output(command)
	if err != nil {
		t.Fatalf("native slot reproduction: %v\n%s", err, output)
	}
	var pending, running wf.Workflow
	var pod core.Pod
	readSlotlabelJSON(t, directory, "pending.json", &pending)
	readSlotlabelJSON(t, directory, "running.json", &running)
	readSlotlabelJSON(t, directory, "pod.json", &pod)
	pod.UID = "native-pod-uid"
	if pending.Labels[nativebinding.RunLabel] != "" || running.Labels[nativebinding.RunLabel] != "" || !slices.Contains(running.Finalizers, nativebinding.RecordFinalizer) {
		t.Fatal("native evidence did not reproduce the missing label with retained metadata")
	}
	if r, err := argojob.DeliveryIdentity(&running, &pod); !errors.Is(err, argojob.ErrDeliveryMetadataPending) || r.RunID != "" {
		t.Fatal("Pod starting ahead of repair did not defer delivery", r, err)
	}
	for _, observed := range []*wf.Workflow{&pending, &running} {
		t.Run(string(observed.Status.Phase), func(t *testing.T) { checkSlotChildAdoption(t, f, observed, &pod) })
	}
}

func checkSlotChildAdoption(t *testing.T, f *childFixture, observed *wf.Workflow, pod *core.Pod) {
	t.Helper()
	f.child = observed
	c := f.executorConfig()
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecordChildForTest(t.Context(), observed))
	proof, err := f.s.ChildProof(t.Context(), observed.Name)
	compositionOK(t, err)
	adopted, err := e.Adopt(t.Context(), proof.Run)
	compositionOK(t, err)
	if adopted.Labels[nativebinding.RunLabel] != observed.Name || c.Workflows.(*nativefake.Workflows).Patches != 1 {
		t.Fatal("native child not repaired")
	}
	if observed.Status.Phase == wf.WorkflowRunning {
		r, err := argojob.DeliveryIdentity(adopted, pod)
		compositionOK(t, err)
		if r.RunID != observed.Name || r.PodUID != string(pod.UID) {
			t.Fatal("native Pod delivery did not recover", r)
		}
	}
}

func readSlotlabelJSON(t *testing.T, directory, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(directory, name))
	compositionOK(t, err)
	compositionOK(t, json.Unmarshal(raw, out))
}
