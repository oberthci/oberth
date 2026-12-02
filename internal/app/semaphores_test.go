package app_test

import (
	"errors"
	"reflect"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/workflowpolicy"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestSynchronizationAdmissionInEveryWorkflowFile(t *testing.T) {
	t.Parallel()
	for _, file := range []string{workflowpolicy.BuildFile, workflowpolicy.ReleaseFile, ".oberth/selected.yaml"} {
		for _, placement := range []string{"workflow", "template"} {
			for _, kind := range []string{"resources", "mutex", "semaphore"} {
				for _, mode := range []string{"check", "push"} {
					t.Run(file+"/"+placement+"/"+kind+"/"+mode, func(t *testing.T) {
						checkSynchronizationFile(t, synchronizationCase{file, placement, kind, mode})
					})
				}
			}
		}
	}
}

type synchronizationCase struct{ file, placement, kind, mode string }

func checkSynchronizationFile(t *testing.T, tc synchronizationCase) {
	t.Helper()
	f, r := synchronizationFixture(t, tc.file)
	w, path := synchronizationWorkflow(tc.kind, tc.placement)
	f.setDocument(w)
	r.Source = f.source
	prepared, err := prepareSynchronization(t, f, r, tc.mode)
	if tc.kind == "semaphore" {
		if prepared != nil || f.creates.Load() != 0 || saved(f, r.ID) {
			t.Fatal("semaphore reached execution", err)
		}
		assertSemaphoreRefusal(t, err, path+".semaphores[0]")
		return
	}
	if err != nil || prepared == nil {
		t.Fatal("native controls refused", err)
	}
	got := prepared.View()
	if got.SelectedFile != tc.file || !reflect.DeepEqual(got.Workflow.Spec.Affinity, w.Spec.Affinity) || !reflect.DeepEqual(got.Workflow.Spec.Templates[0].Container.Resources, w.Spec.Templates[0].Container.Resources) || !reflect.DeepEqual(got.Workflow.Spec.Synchronization, w.Spec.Synchronization) || !reflect.DeepEqual(got.Workflow.Spec.Templates[0].Synchronization, w.Spec.Templates[0].Synchronization) {
		t.Fatal("admission changed native controls or selected file")
	}
}

func synchronizationFixture(t *testing.T, file string) (*fixture, app.Receive) {
	t.Helper()
	if file == workflowpolicy.ReleaseFile {
		f, r := releaseFixture(t)
		r.Forge = &tagForge{f: f, receive: r.ID}
		return f, r
	}
	f, r := newFixture(t), receive()
	if file != workflowpolicy.BuildFile {
		r.Updates[0].Run, r.Updates[0].Request.File = true, file
	}
	return f, r
}

func synchronizationWorkflow(kind, placement string) (*wfv1.Workflow, string) {
	w := workflow()
	w.Spec.Templates[0].Container.Resources.Requests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")}
	w.Spec.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
		PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{{
			Weight: 1,
			Preference: corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{
				Key: "pool", Operator: corev1.NodeSelectorOpIn, Values: []string{"build"},
			}}},
		}},
	}}
	sync := &wfv1.Synchronization{}
	switch kind {
	case "mutex":
		sync.Mutexes = []*wfv1.Mutex{{Name: request().Repository + "/publish"}}
	case "semaphore":
		sync.Semaphores = []*wfv1.SemaphoreRef{{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "oberth-sync-limits"}, Key: "build"}}}
	}
	if placement == "workflow" {
		w.Spec.Synchronization = sync
		return w, "spec.synchronization"
	}
	w.Spec.Templates[0].Synchronization = sync
	return w, `spec.templates["build"].synchronization`
}

func prepareSynchronization(t *testing.T, f *fixture, r app.Receive, mode string) (*admissioncontract.PreparedAdmission, error) {
	t.Helper()
	s := f.new(t)
	if mode == "check" {
		return s.Check(t.Context(), r.Updates[0].Request)
	}
	if _, err := s.Gate(t.Context(), r); err != nil {
		return nil, err
	}
	if _, err := s.Deliver(t.Context(), r); err != nil {
		return nil, err
	}
	a, ok := f.runs.Admission("r1")
	if !ok {
		t.Fatal("push lost its admitted workflow")
	}
	return a.Prepared, nil
}

func assertSemaphoreRefusal(t *testing.T, err error, path string) {
	t.Helper()
	var refused *argoworkflow.AdmissionError
	if !errors.As(err, &refused) {
		t.Fatal("semaphore lost its refusal", err)
	}
	for _, finding := range refused.Findings {
		if finding.Code == "semaphore" && finding.Path == path && !finding.Advisory {
			return
		}
	}
	t.Fatal("missing semaphore refusal at declaration", err)
}
