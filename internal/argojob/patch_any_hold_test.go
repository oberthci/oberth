package argojob

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestExecHoldResumeSubmission(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "applies", true: "conflict"}[conflict], func(t *testing.T) {
			checkExecHoldResumeSubmission(t, conflict)
		})
	}
}

func checkExecHoldResumeSubmission(t *testing.T, conflict bool) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	changed := "b"
	if conflict {
		changed = "a"
	}
	if err := os.WriteFile(filepath.Join(root, changed), []byte("local edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := submitFixturePatch(t, f, h.PodName, recoveryPatch)
	if conflict {
		if err == nil || publicerr.Classify(err).Reason() != "patch does not match source" {
			t.Fatal("conflicting submission changed refusal", err)
		}
		checkSubmittedFiles(t, root, map[string]string{"a": "local edit\n", "b": "C b\n"})
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "fixed\n", "b": "local edit\n"})
	if refusal := f.pods.owners[h.PodName].checkRerun(t.Context()); refusal != nil {
		t.Fatal(refusal)
	}
}

func TestExecHoldExportedPatchAcceptedByAnotherRun(t *testing.T) {
	source := newPatchFixture(t)
	h, root := source.hold(t, "a", source.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fixed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := source.fold(t, h); err != nil {
		t.Fatal(err)
	}
	r, err := source.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	finished := source.e.config.Now()
	r.Status, r.FinishedAt = stepmodel.RunPassed, &finished
	source.runs.SeedRun(r)
	exported, err := source.e.RunPatch(t.Context(), source.binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(exported.Patch, "+fixed\n") {
		t.Fatal(exported.Patch, err)
	}
	target := newPatchFixture(t)
	targetRun, err := target.runs.Run(t.Context(), target.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	targetRun.ID = "another-run"
	target.binding.RunID = targetRun.ID
	target.runs.SeedRun(targetRun)
	targetHold, targetRoot := target.hold(t, "a", target.base, nil)
	if err := submitFixturePatch(t, target, targetHold.PodName, exported.Patch); err != nil {
		t.Fatal(err)
	}
	checkSubmittedFiles(t, targetRoot, map[string]string{"a": "fixed\n", "b": "C b\n"})
	if refusal := target.pods.owners[targetHold.PodName].checkRerun(t.Context()); refusal != nil {
		t.Fatal(refusal)
	}
}

func submitFixturePatch(t *testing.T, f *patchFixture, pod, patch string) error {
	t.Helper()
	o := f.pods.owners[pod]
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.binding.RunID, Step: pod, NodeID: pod, PodUID: "uid-" + pod, Generation: o.generation}, PodName: pod, State: "held"}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	return f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h, Patch: patch}, w)
}
