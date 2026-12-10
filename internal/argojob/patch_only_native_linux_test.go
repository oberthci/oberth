package argojob

import (
	"io"
	"os/exec"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestPatchOnlyNativeRerun(t *testing.T) {
	for _, reason := range []admissioncontract.HoldRefusal{"shared storage", "reads a secret"} {
		t.Run(string(reason), func(t *testing.T) {
			checkPatchOnlyNativeRerun(t, reason)
		})
	}
}

func checkPatchOnlyNativeRerun(t *testing.T, reason admissioncontract.HoldRefusal) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners[h.PodName]
	old := o.runtime.env
	o.runtime.env = func(k string) string {
		if k == "OBERTH_HOLD_PATCH_ONLY" {
			return "1"
		}
		return old(k)
	}
	runtime := f.pods.runtimes[h.PodName]
	runtime.env = o.runtime.env
	f.pods.runtimes[h.PodName] = runtime
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries[0].HoldPatchOnly = reason
	f.runs.SeedRun(r)
	command := []string{"sh", "-c", `test "$(cat "$1")" = fixed`, "sh", filepath.Join(root, "a")}
	if err := exec.Command(command[0], command[1:]...).Run(); err == nil {
		t.Fatal("authored command did not fail")
	}
	request := HoldResumeRequest{Binding: f.binding, Hold: h, Patch: "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-C a\n+fixed\n"}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	if err := f.e.foldHeldPatch(t.Context(), request, w); err != nil {
		t.Fatal(err)
	}
	_, next := sendHold(t, filepath.Join(o.runtime.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"cat", "/cache/private"}})
	if frame := finalHold(t, next); frame.Type != "refused" {
		t.Fatal("patch-only exec accepted", frame)
	}
	podUID := o.config.uid
	o.runtime.command = command
	o.runtime.streams = HoldIO{Out: io.Discard, Err: io.Discard}
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: podUID, Generation: 1, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	o.startAuthored(<-o.dispatch)
	result := <-o.completed
	if result.code != 0 || !o.finishAuthored(t.Context(), result) || o.config.uid != podUID {
		t.Fatal("patch rerun did not pass in original Pod", result)
	}
	var c assistpatch.Capture
	if err := f.e.patchRPC(t.Context(), h, "rehydrate", &c); err == nil {
		t.Fatal("restricted filesystem was readable")
	}
}
