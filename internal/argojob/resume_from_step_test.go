package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestResumeFromStepNeverFallsBackToHeldPod(t *testing.T) {
	f := liveResume(t)
	// Decode the new optional argument so this regression also compiles on the release.
	if err := json.Unmarshal([]byte(`{"FromStep":"missing"}`), &f.request); err != nil {
		t.Fatal(err)
	}
	err := argojob.New(f.config).HoldResume(t.Context(), f.request)
	if err == nil || f.dispatches != 0 || f.writes != 0 || f.pods.Deletes != 0 {
		t.Fatal("upstream request silently reran held command", err, f.dispatches, f.writes, f.pods.Deletes)
	}
}

// A real Argo retry plan is written against native UID/RV; the old helper is
// never asked to rerun. The physical held Pod must disappear before unpausing.
func TestResumeFromStepNativeDispatch(t *testing.T) {
	f := upstreamResumeFixture(t)
	e := argojob.New(f.config)
	if err := e.HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	w := f.config.Workflows.(*fake.Workflows).Object
	if f.dispatches != 0 || f.pods.Deletes != 1 || f.writes != 1 || w.Spec.Suspend != nil && *w.Spec.Suspend {
		t.Fatal("fresh retry not dispatched", f.dispatches, f.pods.Deletes, f.writes, w.Spec.Suspend)
	}
	for _, id := range []string{"gen", "build", "held"} {
		if _, kept := w.Status.Nodes[id]; kept {
			t.Fatal("native retry kept stale node", id)
		}
	}
	if w.UID != types.UID(f.request.Binding.Workflow.UID) || w.Labels[nativebinding.RunLabel] != f.request.Binding.RunID {
		t.Fatal("retry changed run ownership", w.ObjectMeta)
	}
	if err := e.HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("stale original request replayed the retry")
	}
}

func upstreamResumeFixture(t *testing.T) *liveResumeFixture {
	t.Helper()
	f := liveResume(t)
	f.request.FromStep = "gen"
	f.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	w := f.config.Workflows.(*fake.Workflows).Object
	root := w.Status.Nodes[w.Name]
	root.Children = []string{"gen"}
	w.Status.Nodes[root.ID] = root
	held := w.Status.Nodes["held"]
	original := w.Spec.Templates[0].DAG.Tasks[0].DeepCopy()
	for _, name := range []string{"gen", "build"} {
		task := original.DeepCopy()
		task.Name = name
		w.Spec.Templates[0].DAG.Tasks = append(w.Spec.Templates[0].DAG.Tasks, *task)
		n := *held.DeepCopy()
		n.ID, n.Name, n.DisplayName, n.Phase = name, w.Name+"."+name, name, wf.NodeSucceeded
		if name == "gen" {
			n.Children = []string{"build"}
		} else {
			n.Children = []string{"held"}
		}
		w.Status.Nodes[name] = n
	}
	// Use native Pod naming, as real Argo retry does.
	f.pods.Object.Name = argoutil.GeneratePodName(w.Name, held.Name, held.TemplateName, held.ID, argoutil.GetWorkflowPodNameVersion(w))
	f.request.Hold.PodName = f.pods.Object.Name
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	view := r.Admission.Clone()
	view.Workflow.Spec = w.Spec
	entry := view.Plan.Entries[0]
	for _, name := range []string{"gen", "build"} {
		e := entry
		e.Path, e.Name = name, name
		view.Plan.Entries = append(view.Plan.Entries, e)
	}
	view.Plan.Exact = true
	prepared, err := admissioncontract.Seal(view)
	compositionOK(t, err)
	r.Admission = prepared.View()
	owner.SeedRun(r)
	owner.SeedNodes(r.ID, []stateport.Node{{NodeID: "gen", Status: stepmodel.StepPassed}, {NodeID: "build", Status: stepmodel.StepPassed}})
	f.request.Binding.Identity, f.request.Binding.SpecSHA256 = r.Admission.Digest, r.Admission.SpecDigest
	w.Annotations[nativebinding.AdmissionAnnotation] = r.Admission.Digest
	w.Annotations[nativebinding.IdentityAnnotation] = r.Admission.SpecDigest
	return f
}

type interruptedUpstreamPods struct {
	*fake.Pods
	fail bool
}

func (p *interruptedUpstreamPods) Delete(ctx context.Context, name string, o meta.DeleteOptions) error {
	if p.fail {
		return errors.New("delete reply unavailable")
	}
	return p.Pods.Delete(ctx, name, o)
}

func TestResumeFromStepExplicitContinuation(t *testing.T) {
	f := upstreamResumeFixture(t)
	p := &interruptedUpstreamPods{Pods: f.pods, fail: true}
	f.config.Pods = p
	if err := argojob.New(f.config).HoldResume(t.Context(), f.request); err == nil {
		t.Fatal("interrupted dispatch reported success")
	}
	w := f.config.Workflows.(*fake.Workflows).Object
	if w.Spec.Suspend == nil || !*w.Spec.Suspend || f.pods.Deletes != 0 {
		t.Fatal("interrupted retry did not stay paused")
	}
	// A process restart only observes. The next explicit request completes the
	// accepted cleanup, without reserving or counting a second intervention.
	p.fail = false
	sequence, found, err := argojob.New(f.config).ContinueHoldResume(t.Context(), f.request)
	if err != nil || !found || sequence != 1 {
		t.Fatal(sequence, found, err, f.writes, f.pods.Deletes)
	}
	checkFromResumeCounts(t, f)
	_, found, err = argojob.New(f.config).ContinueHoldResume(t.Context(), f.request)
	if found || err != nil || f.pods.Deletes != 1 {
		t.Fatal("finished retry repeated", found, err)
	}
}

func TestResumeFromStepContinuationFences(t *testing.T) {
	for _, scenario := range []string{"pod", "generation", "target", "spec", "cancel", "replacement"} {
		t.Run(scenario, func(t *testing.T) {
			f := upstreamResumeFixture(t)
			p := &interruptedUpstreamPods{Pods: f.pods, fail: true}
			f.config.Pods = p
			if err := argojob.New(f.config).HoldResume(t.Context(), f.request); err == nil {
				t.Fatal("expected interrupted cleanup")
			}
			p.fail = false
			q := f.request
			w := f.config.Workflows.(*fake.Workflows).Object
			switch scenario {
			case "pod":
				q.Hold.PodUID = "another-pod"
			case "generation":
				q.Hold.Generation++
			case "target":
				q.FromStep = "build"
			case "spec":
				w.Spec.ServiceAccountName = "different"
			case "cancel":
				w.Spec.Shutdown = wf.ShutdownStrategyTerminate
			case "replacement":
				f.pods.Object.UID = "replacement"
			}
			_, found, err := argojob.New(f.config).ContinueHoldResume(t.Context(), q)
			if !found || err == nil || f.pods.Deletes != 0 {
				t.Fatal("changed request or native state escaped fence", found, err, f.pods.Deletes)
			}
		})
	}
}

func TestResumeFromStepWorkflowFencePrecedesDeletion(t *testing.T) {
	f := upstreamResumeFixture(t)
	native := f.config.Workflows.(*fake.Workflows)
	native.BeforePatch = func() { native.Object.ResourceVersion = "changed" }
	if err := argojob.New(f.config).HoldResume(t.Context(), f.request); err == nil || f.pods.Deletes != 0 {
		t.Fatal("stale Workflow deleted a Pod", err, f.pods.Deletes)
	}
}

func checkFromResumeCounts(t *testing.T, f *liveResumeFixture) {
	t.Helper()
	if f.writes != 1 || f.pods.Deletes != 1 || f.dispatches != 0 {
		t.Fatal("continuation repeated dispatch", f.writes, f.pods.Deletes, f.dispatches)
	}
}
