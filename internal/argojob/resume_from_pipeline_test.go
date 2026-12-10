package argojob

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Native Argo decides the reset set. Real helper capture, durable checkpoint
// recovery and fresh source delivery feed commands consuming generated artifacts.
func TestResumeFromStepGenBuildTestNative(t *testing.T) {
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "broken\n"})
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	h, heldRoot := f.hold(t, "test", f.base, nil)
	artifacts := t.TempDir()
	pipelineCommand(t, heldRoot, artifacts)("cat a > \"$1/generated\"", true)
	pipelineCommand(t, heldRoot, artifacts)("cp \"$1/generated\" \"$1/binary\"", true)
	// The held step can only consume the earlier artifact; editing source there
	// cannot make another in-Pod rerun succeed.
	pipelineCommand(t, heldRoot, artifacts)("test \"$(cat \"$1/binary\")\" = fixed", false)
	if err := os.WriteFile(filepath.Join(heldRoot, "a"), []byte("fixed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pipelineCommand(t, heldRoot, artifacts)("test \"$(cat \"$1/binary\")\" = fixed", false)
	q, native := preparePipelineResume(t, f, h)
	original := native.w.DeepCopy()
	if err := f.e.HoldResume(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	out := native.w
	// Drop all process-local overlay state: only the accepted checkpoint survives.
	f.e.patches = assistpatch.NewMemory()
	commands := map[string]string{"gen": "cat a > \"$1/generated\"", "build": "cp \"$1/generated\" \"$1/binary\"", "test": "test \"$(cat \"$1/binary\")\" = fixed"}
	reran := []string{}
	for _, step := range []string{"gen", "build", "test"} {
		if _, kept := out.Status.Nodes[step]; kept {
			t.Fatal("native retry kept stale artifact", step)
		}
		archive, _ := f.deliver(t, step+"-fresh")
		fresh := unpackPatchArchive(t, archive)
		pipelineCommand(t, fresh, artifacts)(commands[step], true)
		reran = append(reran, step)
		n := original.Status.Nodes[step]
		n.Phase = wf.NodeSucceeded
		out.Status.Nodes[step] = n
	}
	checkPipelineIdentity(t, reran, out, original)
	checkPipelinePassed(t, f, out)
}

func checkPipelineIdentity(t *testing.T, reran []string, out, original *wf.Workflow) {
	t.Helper()
	if !reflect.DeepEqual(reran, []string{"gen", "build", "test"}) || out.UID != original.UID || out.Name != original.Name || out.Status.Phase != wf.WorkflowRunning {
		t.Fatal(reran, out.ObjectMeta, out.Status.Phase)
	}
}

func checkPipelinePassed(t *testing.T, f *patchFixture, out *wf.Workflow) {
	t.Helper()
	root := out.Status.Nodes[out.Name]
	root.Phase = wf.NodeSucceeded
	out.Status.Nodes[root.ID] = root
	out.Status.Phase = wf.WorkflowSucceeded
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := Project(t.Context(), Projection{Plan: r.Admission.Plan, Workflow: out})
	if err != nil || observed.Status != stepmodel.RunPassed || !r.Origin.HasAssistance() {
		t.Fatal("fresh retry did not pass as assisted", observed.Status, r.Origin, err)
	}
}

func pipelineCommand(t *testing.T, root, artifacts string) func(string, bool) {
	t.Helper()
	return func(script string, wantSuccess bool) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script, "sh", artifacts)
		cmd.Dir = root
		body, err := cmd.CombinedOutput()
		if (err == nil) != wantSuccess {
			t.Fatalf("pipeline command success=%v: %s: %v", wantSuccess, body, err)
		}
	}
}
