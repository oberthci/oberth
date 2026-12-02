package app_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestSynchronizationAdmissionInEveryWorkflowFile(t *testing.T) {
	t.Parallel()
	for _, file := range []string{workflowpolicy.BuildFile, workflowpolicy.ReleaseFile, ".oberth/selected.yaml"} {
		for _, placement := range []string{"workflow", "template", "defaults steps", "defaults DAG"} {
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

func TestBranchSynchronizationIgnoresUnselectedRelease(t *testing.T) {
	t.Parallel()
	for _, placement := range []string{"workflow", "template", "defaults steps", "defaults DAG"} {
		for _, mode := range []string{"check", "push"} {
			t.Run(placement+"/"+mode, func(t *testing.T) {
				checkUnselectedRelease(t, placement, mode)
			})
		}
	}
}

func checkUnselectedRelease(t *testing.T, placement, mode string) {
	t.Helper()
	f, r := synchronizationFixture(t, workflowpolicy.BuildFile)
	build := workflow()
	release, _ := synchronizationWorkflow("semaphore", placement)
	files := map[string][]byte{
		workflowpolicy.BuildFile:   document(build),
		workflowpolicy.ReleaseFile: document(release),
	}
	f.source.Read = func(ctx context.Context, rev gitport.Revision, file string) (gitport.File, error) {
		raw, ok := files[file]
		if !ok {
			return missingFile(ctx, rev, file)
		}
		return gitport.File{Path: file, Blob: strings.Repeat("c", 40), Mode: 0100644, Bytes: append([]byte(nil), raw...)}, nil
	}
	r.Source = f.source
	prepared, err := prepareSynchronization(t, f, r, mode)
	if err != nil || prepared == nil {
		t.Fatal("unselected release semaphore refused branch workflow", err)
	}
	view := prepared.View()
	if view.SelectedFile != workflowpolicy.BuildFile || view.SourceReceipt.File != workflowpolicy.BuildFile {
		t.Fatal("branch admission changed selected workflow", view.SelectedFile, view.SourceReceipt)
	}
	assertNativeSynchronizationPreserved(t, view.Workflow, build, "workflow")
	if mode == "push" && (f.creates.Load() != 1 || !saved(f, r.ID)) {
		t.Fatal("branch push did not start and retain its build workflow")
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
	if got.SelectedFile != tc.file {
		t.Fatal("admission changed selected file")
	}
	assertNativeSynchronizationPreserved(t, got.Workflow, w, tc.placement)
}

func assertNativeSynchronizationPreserved(t *testing.T, got, want *wfv1.Workflow, placement string) {
	t.Helper()
	if !reflect.DeepEqual(got.Spec.Affinity, want.Spec.Affinity) || !reflect.DeepEqual(got.Spec.Templates[0].Container.Resources, want.Spec.Templates[0].Container.Resources) || !reflect.DeepEqual(got.Spec.Synchronization, want.Spec.Synchronization) || !reflect.DeepEqual(got.Spec.Templates[0].Synchronization, want.Spec.Templates[0].Synchronization) {
		t.Fatal("admission changed native controls")
	}
	if want.Spec.TemplateDefaults != nil {
		want, got := synchronizationDefaultLeaf(want, placement), synchronizationDefaultLeaf(got, placement)
		if !reflect.DeepEqual(got.Synchronization, want.Synchronization) || !reflect.DeepEqual(got.Container.Resources, want.Container.Resources) {
			t.Fatal("admission changed native controls in defaults")
		}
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
	if placement == "defaults steps" || placement == "defaults DAG" {
		leaf := w.Spec.Templates[0].DeepCopy()
		leaf.Synchronization = sync
		if placement == "defaults steps" {
			w.Spec.TemplateDefaults = &wfv1.Template{Steps: []wfv1.ParallelSteps{{Steps: []wfv1.WorkflowStep{{Name: "child", Inline: leaf}}}}}
			return w, `spec.templateDefaults.steps[0]["child"].inline.synchronization`
		}
		w.Spec.TemplateDefaults = &wfv1.Template{DAG: &wfv1.DAGTemplate{Tasks: []wfv1.DAGTask{{Name: "child", Inline: leaf}}}}
		return w, "spec.templateDefaults.dag.tasks[child].inline.synchronization"
	}
	w.Spec.Templates[0].Synchronization = sync
	return w, `spec.templates["build"].synchronization`
}

func synchronizationDefaultLeaf(w *wfv1.Workflow, placement string) *wfv1.Template {
	if placement == "defaults steps" {
		return w.Spec.TemplateDefaults.Steps[0].Steps[0].Inline
	}
	return w.Spec.TemplateDefaults.DAG.Tasks[0].Inline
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
