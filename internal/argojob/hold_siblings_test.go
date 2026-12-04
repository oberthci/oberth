package argojob_test

import (
	"context"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type heldSiblings struct {
	*fake.Pods
	second     *core.Pod
	additional []*core.Pod
}

func (p heldSiblings) List(ctx context.Context, _ meta.ListOptions) (*core.PodList, error) {
	list := &core.PodList{Items: []core.Pod{*p.Object.DeepCopy(), *p.second.DeepCopy()}}
	for _, pod := range p.additional {
		list.Items = append(list.Items, *pod.DeepCopy())
	}
	return list, ctx.Err()
}
func (p heldSiblings) Get(ctx context.Context, name string, o meta.GetOptions) (*core.Pod, error) {
	if name == p.second.Name {
		return p.second.DeepCopy(), ctx.Err()
	}
	for _, pod := range p.additional {
		if name == pod.Name {
			return pod.DeepCopy(), ctx.Err()
		}
	}
	return p.Pods.Get(ctx, name, o)
}
func addSiblingSpec(w *wf.Workflow, name string) {
	for i := range w.Spec.Templates {
		dag := w.Spec.Templates[i].DAG
		if dag == nil {
			continue
		}
		sibling := dag.Tasks[0].DeepCopy()
		sibling.Name = name
		dag.Tasks = append(dag.Tasks, *sibling)
	}
}
func nativeHeldSiblings(t *testing.T, f *liveResumeFixture) model.LiveHold {
	t.Helper()
	return nativeHeldSibling(t, f, "other")
}
func nativeHeldSibling(t *testing.T, f *liveResumeFixture, name string) model.LiveHold {
	t.Helper()
	w := f.config.Workflows.(*fake.Workflows).Object
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	view := r.Admission.Clone()
	entry := view.Plan.Entries[0]
	entry.Path, entry.Name = name, name
	view.Plan.Entries = append(view.Plan.Entries, entry)
	addSiblingSpec(view.Workflow, name)
	addSiblingSpec(w, name)
	prepared, err := admissioncontract.Seal(view)
	compositionOK(t, err)
	r.Admission = prepared.View()
	owner.SeedRun(r)
	f.request.Binding.Identity, f.request.Binding.SpecSHA256 = r.Admission.Digest, r.Admission.SpecDigest
	w.Annotations[nativebinding.AdmissionAnnotation] = r.Admission.Digest
	w.Annotations[nativebinding.IdentityAnnotation] = r.Admission.SpecDigest
	original := w.Status.Nodes["held"]
	n := original.DeepCopy()
	n.ID, n.Name, n.DisplayName = name, w.Name+"."+name, name
	w.Status.Nodes[n.ID] = *n
	pod := nativePod(w, *n, 0)
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(time.Unix(100, 0))}}
	pod.Status.ContainerStatuses[0].Ready = true
	if siblings, ok := f.config.Pods.(heldSiblings); ok {
		siblings.additional = append(siblings.additional, pod)
		f.config.Pods = siblings
	} else {
		f.config.Pods = heldSiblings{Pods: f.pods, second: pod}
	}
	h := f.request.Hold
	h.Step, h.NodeID, h.PodName, h.PodUID = name, n.ID, pod.Name, string(pod.UID)
	return h
}
func TestSameRunTwoNativeHeldStepsResumeAfterCompletion(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	first := f.request.Hold
	firstAccepted, secondAccepted := false, false
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		isSecond := q.Pod == second.PodName
		f.accepted = firstAccepted
		if isSecond {
			f.accepted = secondAccepted
		}
		err := transport(ctx, q)
		if isSecond {
			secondAccepted = f.accepted
		} else {
			firstAccepted = f.accepted
		}
		return err
	}
	e := argojob.New(f.config)
	for _, h := range []model.LiveHold{second, first} {
		f.request.Hold = h
		if err := e.HoldResume(t.Context(), f.request); err != nil {
			t.Fatal("held sibling prevented explicit fix", err)
		}
		if h.PodUID == second.PodUID {
			finishWaitSibling(t, f)
		}
	}
	if f.dispatches != 2 || f.pods.Deletes != 0 {
		t.Fatal("siblings did not retain independent held Pods", f.dispatches, f.pods.Deletes)
	}
}
