package argojob_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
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
	if err := argojob.New(f.config).HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(workflow, f.config.Workflows.(*fake.Workflows).Object) || !reflect.DeepEqual(pod, f.pods.Object) {
		t.Fatal("fix changed native identity, deadline, status or Pod")
	}
}
