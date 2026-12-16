package argojob

import (
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Native Argo decides the reset set. Real helper capture, durable checkpoint
// recovery and fresh source delivery feed commands consuming generated artifacts.
func TestResumeFromStepGenBuildTestNative(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "success"
		if failed {
			name = "fresh-gen-fails"
		}
		t.Run(name, func(t *testing.T) { runPipelineRetry(t, failed) })
	}
}

func runPipelineRetry(t *testing.T, failed bool) {
	f := newPatchFixture(t)
	f.binding.RepositoryID, f.binding.Ref, f.binding.Trigger = 1, "refs/heads/work", "branch"
	f.binding.Identity = sourcecontract.Digest([]byte("pipeline admission"))
	f.binding.SpecSHA256 = sourcecontract.Digest([]byte("pipeline spec"))
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	_, r.Admission.Plan, _ = upstreamGraph()
	f.runs.SeedRun(r)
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
	pipelineObserve(t, f, original, nil)
	if err := f.e.HoldResume(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	out := native.w
	// Drop all process-local overlay state: only the accepted checkpoint survives.
	f.e.patches = assistpatch.NewMemory()
	commands := map[string]string{"gen": "cat a > \"$1/generated\"", "build": "cp \"$1/generated\" \"$1/binary\"", "test": "test \"$(cat \"$1/binary\")\" = fixed"}
	reran := []string{}
	for i, step := range []string{"gen", "build", "test"} {
		if _, kept := out.Status.Nodes[step]; kept {
			t.Fatal("native retry kept stale artifact", step)
		}
		archive, _ := f.deliver(t, step+"-fresh")
		fresh := unpackPatchArchive(t, archive)
		n := original.Status.Nodes[step]
		n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(200+int64(i)*20, 0)), meta.Time{}
		n.Phase, n.Outputs = wf.NodeRunning, nil
		out.Status.Nodes[step] = n
		pod := pipelineAttemptPod(out, n, "fresh-"+step)
		running := pipelineObserve(t, f, out, []*core.Pod{pod})
		requirePipelineStep(t, running, step, stepmodel.StepRunning)
		if failed && step == "gen" {
			pipelineCommand(t, fresh, artifacts)("exit 7", false)
			n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		} else {
			pipelineCommand(t, fresh, artifacts)(commands[step], true)
			n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		}
		n.FinishedAt = meta.NewTime(n.StartedAt.Add(5 * time.Second))
		out.Status.Nodes[step] = n
		observed := pipelineObserve(t, f, out, nil)
		if failed && step == "gen" {
			requirePipelineStep(t, observed, step, stepmodel.StepFailed)
			out.Status.Phase = wf.WorkflowFailed
			observed = pipelineObserve(t, f, out, nil)
			if observed.Status != stepmodel.RunFailed {
				t.Fatal("fresh failed run showed green", observed)
			}
			return
		}
		requirePipelineStep(t, observed, step, stepmodel.StepPassed)
		reran = append(reran, step)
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
	observed := pipelineObserve(t, f, out, nil)
	if observed.Status != stepmodel.RunPassed || !r.Origin.HasAssistance() {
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

// Every observation starts a fresh observer from durable rows/nodes, then uses
// the production projection and sequenced PutNodes path, including real times.
func pipelineObserve(t *testing.T, f *patchFixture, w *wf.Workflow, pods []*core.Pod) Observation {
	t.Helper()
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := f.runs.Steps(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := f.runs.Nodes(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	tr := &tracking{binding: f.binding, plan: r.Admission.Plan, previous: steps, previousNodes: nodes}
	observer := newTestExecutor(t, f.e.config)
	observed, err := observer.project(t.Context(), tr, w, pods)
	if err != nil {
		t.Fatal(err)
	}
	if err = observer.saveObservation(t.Context(), tr, observed); err != nil {
		t.Fatal("fresh receipt rejected", err)
	}
	return observed
}

func pipelineAttemptPod(w *wf.Workflow, n wf.NodeStatus, uid string) *core.Pod {
	return &core.Pod{ObjectMeta: meta.ObjectMeta{Name: argoutil.GeneratePodName(w.Name, n.Name, n.TemplateName, n.ID, argoutil.GetWorkflowPodNameVersion(w)), Namespace: w.Namespace, Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, UID: types.UID(uid), Annotations: map[string]string{"workflows.argoproj.io/node-id": n.ID, "workflows.argoproj.io/node-name": n.Name}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: n.StartedAt}}}}}}
}

func requirePipelineStep(t *testing.T, o Observation, path string, want stepmodel.StepStatus) {
	t.Helper()
	for _, s := range o.Steps {
		if s.Path != path {
			continue
		}
		if s.Status != want || len(s.Attempts) != 2 || s.Attempts[1].Attempt != 2 {
			t.Fatal("new attempt hidden in run_get/UI row", s)
		}
		for _, n := range o.Nodes {
			if n.Path == path && (n.Attempt != 2 || len(n.History) != 1 || n.History[0].Attempt != 1) {
				t.Fatal("prior native receipt lost", n)
			}
		}
		return
	}
	t.Fatal("missing step", path)
}
