package argojob_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAssistNativeDeadlineUnchanged(t *testing.T) {
	f := liveResume(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	view := r.Admission.Clone()
	view.Workflow.Spec.ActiveDeadlineSeconds = new(int64(120))
	w.Spec.ActiveDeadlineSeconds = new(int64(120))
	prepared, err := admissioncontract.Seal(view)
	compositionOK(t, err)
	r.Admission = prepared.View()
	owner.SeedRun(r)
	f.request.Binding.Identity, f.request.Binding.SpecSHA256 = r.Admission.Digest, r.Admission.SpecDigest
	w.Annotations[nativebinding.AdmissionAnnotation], w.Annotations[nativebinding.IdentityAnnotation] = r.Admission.Digest, r.Admission.SpecDigest
	w.Status.StartedAt = meta.NewTime(compositionClock().Add(-10 * time.Second))
	f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(60))
	f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock().Add(-5 * time.Second)))
	workflow, pod := w.DeepCopy(), f.pods.Object.DeepCopy()
	if err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(workflow, f.config.Workflows.(*fake.Workflows).Object) || !reflect.DeepEqual(pod, f.pods.Object) {
		t.Fatal("fix changed native identity, deadline, status or Pod")
	}
}

func TestListedHoldUsesEarlierNativeDeadline(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock().Add(-50 * time.Second)))
	f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(60))
	rows, err := newTestExecutor(t, f.config).Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	if len(rows) != 1 || rows[0].RemainingMS != 10000 || rows[0].OpenedMS != 10000 || !rows[0].OpenBy.Equal(compositionClock().Add(10*time.Second)) || !rows[0].Actionable {
		t.Fatal("hold listing ignored the native Pod deadline", rows)
	}
	f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(50))
	rows, err = newTestExecutor(t, f.config).Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	if len(rows) != 1 || rows[0].RemainingMS != 0 || rows[0].Actionable {
		t.Fatal("expired native Pod remained actionable", rows)
	}
}

func TestListedHoldUsesEarliestOfHoldPodAndWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name          string
		pod, workflow int64
		want          int64
	}{
		{"hold", 120, 180, 60000},
		{"pod", 30, 180, 30000},
		{"workflow", 120, 20, 20000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock()))
			f.pods.Object.Spec.ActiveDeadlineSeconds = new(tc.pod)
			w := f.config.Workflows.(*fake.Workflows).Object
			w.Status.StartedAt = meta.NewTime(compositionClock())
			w.Spec.ActiveDeadlineSeconds = new(tc.workflow)
			rows, err := newTestExecutor(t, f.config).Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(rows) != 1 || rows[0].RemainingMS != tc.want {
				t.Fatal("listing did not report the effective deadline", rows)
			}
		})
	}
}
