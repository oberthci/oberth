package argojob

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/runlog"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func patchSequenceWorkflow() *wf.Workflow {
	return &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "workflow", UID: "native"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{
		"a": {ID: "a", Name: "workflow.a", TemplateName: "leaf", Type: wf.NodeTypePod, Phase: wf.NodeRunning},
	}}}
}

func TestHeldPatchLinearRerunIsFresh(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := logs.Close(); err != nil {
			t.Error(err)
		}
	})
	f.e.config.Infrastructure = logs
	f.recordManifest(t, h, f.pods.owners[h.PodName].manifestDigest)
	before := f.e.config.Now().Add(-time.Second)
	if err := logs.RecordInfrastructure(t.Context(), runlog.InfrastructureReceipt{RunID: h.RunID, WorkflowUID: "native", NodeID: "a", Step: "a", PodUID: h.PodUID, Kind: "source", StartedAt: before, FinishedAt: before, Delivered: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fixed a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h}, patchSequenceWorkflow()); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || len(r.Origin.PassedBeforePatch) != 0 || len(r.Origin.PrePatchInFlight) != 0 {
		t.Fatal("linear rerun invalidated its own patched source", r.Origin, err)
	}
	archive, _ := f.deliver(t, "b")
	later := unpackPatchArchive(t, archive)
	if got, err := os.ReadFile(filepath.Join(later, "a")); err != nil || string(got) != "fixed a\n" {
		t.Fatal("downstream step missed the fix", string(got), err)
	}
}

func TestHeldPatchSequentialHoldsInvalidateFirstPass(t *testing.T) {
	f := newPatchFixture(t)
	a, root := f.hold(t, "a", f.base, nil)
	w := patchSequenceWorkflow()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fixed a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: a}, w); err != nil {
		t.Fatal(err)
	}
	archive, manifest := f.deliver(t, "b")
	b, root := f.hold(t, "b", archive, manifest)
	n := w.Status.Nodes["a"]
	n.Phase = wf.NodeSucceeded
	w.Status.Nodes["a"] = n
	w.Status.Nodes["b"] = wf.NodeStatus{ID: "b", Name: "workflow.b", TemplateName: "leaf", Type: wf.NodeTypePod, Phase: wf.NodeRunning}
	if err := os.WriteFile(filepath.Join(root, "b"), []byte("fixed b\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: b}, w); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), a.RunID)
	if err != nil || !reflect.DeepEqual(r.Origin.PassedBeforePatch, []string{"a"}) || len(r.Origin.PrePatchInFlight) != 0 {
		t.Fatal("later patch must invalidate the first hold's pass only", r.Origin, err)
	}
}

func TestHeldPatchOtherHoldInvalidationSurvivesResume(t *testing.T) {
	f := newPatchFixture(t)
	a, ra := f.hold(t, "a", f.base, nil)
	b, rb := f.hold(t, "b", f.base, nil)
	w := patchSequenceWorkflow()
	w.Status.Nodes["b"] = wf.NodeStatus{ID: "b", Name: "workflow.b", TemplateName: "leaf", Type: wf.NodeTypePod, Phase: wf.NodeRunning}
	for root, path := range map[string]string{ra: "a", rb: "b"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte("fixed "+path+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []string{"a", "b"} {
		hold := a
		if h == "b" {
			hold = b
		}
		if err := f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: hold}, w); err != nil {
			t.Fatal(err)
		}
	}
	// B's private rerun tree still lacks A's edit, despite B's own capture.
	if got, err := os.ReadFile(filepath.Join(rb, "a")); err != nil || string(got) != "C a\n" {
		t.Fatal("fixture did not retain the older sibling tree", string(got), err)
	}
	r, err := f.runs.Run(t.Context(), a.RunID)
	if err != nil || !reflect.DeepEqual(r.Origin.PrePatchInFlight, []string{"b", "a"}) {
		t.Fatal("own capture cleared another hold's invalidation", r.Origin, err)
	}
}

func TestPatchFlightPathIndexScales(t *testing.T) {
	allocations := func(count int) float64 {
		w := patchSequenceWorkflow()
		in := patchFlight{workflow: w, changed: true}
		for i := range count {
			path := strconv.Itoa(i)
			w.Status.Nodes[path] = wf.NodeStatus{ID: path, Name: "workflow." + path, Type: wf.NodeTypePod, Phase: wf.NodeRunning}
			in.run.Admission.Plan.Entries = append(in.run.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: path})
		}
		return testing.AllocsPerRun(3, func() {
			paths, err := inFlightSourceSteps(t.Context(), in)
			if err != nil || len(paths) != count {
				t.Fatal("lost native paths", len(paths), err)
			}
		})
	}
	small, large := allocations(64), allocations(256)
	t.Logf("64/256 native steps: %.0f/%.0f allocations", small, large)
	// Map growth can allocate; rebuilding the index for each Pod must not.
	if large-small > 256-64 {
		t.Fatal("path indexing grows quadratically under the patch gate", small, large)
	}
}
