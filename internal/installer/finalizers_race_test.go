package installer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argofake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/installer"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ktest "k8s.io/client-go/testing"
)

func finalizerRaceObject(kind string) runtime.Object {
	metadata := meta.ObjectMeta{Name: "worker", Namespace: "jobs", UID: "original", ResourceVersion: "1", Labels: map[string]string{"oberth.ci/engine": "argo", "app.kubernetes.io/managed-by": "oberth", "workflows.argoproj.io/controller-instanceid": "frontdoor"}}
	if kind == "cronworkflows" {
		return &wf.CronWorkflow{ObjectMeta: metadata, Spec: wf.CronWorkflowSpec{WorkflowMetadata: &meta.ObjectMeta{Finalizers: []string{"oberth.ci/run-record", "other.ci/guard"}}}}
	}
	metadata.Finalizers = []string{"oberth.ci/run-record", "other.ci/guard"}
	return &wf.Workflow{ObjectMeta: metadata}
}

func TestFinalizerListedObjectChanges(t *testing.T) {
	for _, kind := range []string{"workflows", "cronworkflows"} {
		for _, mode := range []string{"changes", "gone", "removed", "uncertain", "forbidden", "invalid", "owner", "uid", "exhausted"} {
			t.Run(kind+"/"+mode, func(t *testing.T) { checkFinalizerRace(t, kind, mode) })
		}
	}
}

type finalizerRace struct {
	t        *testing.T
	client   *argofake.Clientset
	resource schema.GroupVersionResource
	mode     string
	attempts int
}

func checkFinalizerRace(t *testing.T, kind, mode string) {
	t.Helper()
	f := &finalizerRace{t: t, client: argofake.NewSimpleClientset(finalizerRaceObject(kind)), resource: schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: kind}, mode: mode}
	verb := "patch"
	if kind == "cronworkflows" {
		verb = "update"
	}
	f.client.PrependReactor(verb, kind, f.react)
	err := installer.ReleaseRunFinalizers(t.Context(), f.client, installer.FinalizerScope{Namespace: "jobs", Instance: "frontdoor"})
	f.assertReads()
	f.assertOutcome(err)
}

func (f *finalizerRace) react(ktest.Action) (bool, runtime.Object, error) {
	f.attempts++
	switch f.mode {
	case "uncertain":
		return true, nil, fmt.Errorf("reply lost")
	case "invalid":
		return true, nil, apierrors.NewGenericServerResponse(422, "PATCH", f.resource.GroupResource(), "worker", "invalid patch", 0, false)
	case "forbidden":
		return true, nil, apierrors.NewForbidden(f.resource.GroupResource(), "worker", fmt.Errorf("mutation refused"))
	}
	if f.attempts > 1 && f.mode != "exhausted" {
		return false, nil, nil
	}
	if f.mode == "gone" {
		if err := f.client.Tracker().Delete(f.resource, "jobs", "worker"); err != nil {
			f.t.Fatal(err)
		}
		return true, nil, apierrors.NewNotFound(f.resource.GroupResource(), "worker")
	}
	f.advance()
	if f.resource.Resource == "workflows" {
		return true, nil, apierrors.NewGenericServerResponse(422, "PATCH", f.resource.GroupResource(), "worker", "resourceVersion test failed", 0, false)
	}
	return true, nil, apierrors.NewConflict(f.resource.GroupResource(), "worker", fmt.Errorf("resource version changed"))
}

func (f *finalizerRace) advance() {
	object, err := f.client.Tracker().Get(f.resource, "jobs", "worker")
	if err != nil {
		f.t.Fatal(err)
	}
	object = object.DeepCopyObject()
	objectMeta := object.(meta.Object)
	objectMeta.SetResourceVersion(fmt.Sprint(f.attempts + 1))
	if f.mode == "owner" {
		objectMeta.GetLabels()["workflows.argoproj.io/controller-instanceid"] = "elsewhere"
	}
	if f.mode == "uid" {
		objectMeta.SetUID(types.UID("replacement"))
	}
	if f.resource.Resource == "workflows" {
		object.(*wf.Workflow).Status.Phase = wf.WorkflowRunning
		objectMeta.SetFinalizers(append(objectMeta.GetFinalizers(), "concurrent.ci/guard"))
	} else {
		object.(*wf.CronWorkflow).Spec.WorkflowMetadata.Finalizers = append(object.(*wf.CronWorkflow).Spec.WorkflowMetadata.Finalizers, "concurrent.ci/guard")
	}
	if f.mode == "removed" {
		if f.resource.Resource == "workflows" {
			objectMeta.SetFinalizers([]string{"other.ci/guard", "concurrent.ci/guard"})
		} else {
			object.(*wf.CronWorkflow).Spec.WorkflowMetadata.Finalizers = []string{"other.ci/guard", "concurrent.ci/guard"}
		}
	}
	objectMeta.SetAnnotations(map[string]string{"concurrent": "preserved"})
	if err := f.client.Tracker().Update(f.resource, object, "jobs"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *finalizerRace) assertReads() {
	f.t.Helper()
	reads := 0
	for _, action := range f.client.Actions() {
		if action.GetVerb() == "get" && action.GetResource() == f.resource {
			reads++
		}
	}
	want := 1
	if f.mode == "forbidden" || f.mode == "uncertain" {
		want = 0
	}
	if f.mode == "exhausted" {
		want = 3
	}
	if reads != want {
		f.t.Fatal("non-concurrency failure refreshed or refresh not bounded", f.mode, reads, want)
	}
}

func (f *finalizerRace) assertOutcome(err error) {
	f.t.Helper()
	if f.mode == "changes" || f.mode == "gone" || f.mode == "removed" {
		if err != nil {
			f.t.Fatal("ordinary controller movement stopped removal", err)
		}
		if f.mode != "gone" {
			assertFinalizerRaceResult(f.t, f.client, f.resource)
		}
		return
	}
	if err == nil {
		f.t.Fatal("real refusal or exhausted conflict accepted", f.mode)
	}
	f.assertDiagnostic(err)
	want := 1
	if f.mode == "exhausted" {
		want = 3
	}
	if f.attempts != want {
		f.t.Fatal("refusal was repeated or retries not bounded", f.mode, f.attempts, want)
	}

}

func (f *finalizerRace) assertDiagnostic(err error) {
	f.t.Helper()
	if f.mode == "uncertain" && !strings.Contains(err.Error(), "failed request may also have applied") {
		f.t.Fatal("lost reply reported as unchanged", err)
	}
	for _, text := range []string{"Step:", "worker", "Changes:", "Cause:"} {
		if !strings.Contains(err.Error(), text) {
			f.t.Fatal("refusal lost operation context", text, err)
		}
	}
}

func assertFinalizerRaceResult(t *testing.T, client *argofake.Clientset, resource schema.GroupVersionResource) {
	t.Helper()
	object, err := client.Tracker().Get(resource, "jobs", "worker")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "oberth.ci/run-record") || !strings.Contains(string(raw), "other.ci/guard") || !strings.Contains(string(raw), "concurrent.ci/guard") || object.(meta.Object).GetAnnotations()["concurrent"] != "preserved" || object.(meta.Object).GetResourceVersion() != "2" {
		t.Fatal("retry overwrote fresh metadata or unrelated finalizer", string(raw))
	}
}

func TestFinalizerPartialProgressIsReportedAndNotReplayed(t *testing.T) {
	client := argofake.NewSimpleClientset(finalizerRaceObject("workflows"), finalizerRaceObject("cronworkflows"))
	parentUpdates := 0
	client.PrependReactor("update", "cronworkflows", func(ktest.Action) (bool, runtime.Object, error) { parentUpdates++; return false, nil, nil })
	deny := true
	client.PrependReactor("patch", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		if deny {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "argoproj.io", Resource: "workflows"}, "worker", fmt.Errorf("mutation refused"))
		}
		return false, nil, nil
	})
	scope := installer.FinalizerScope{Namespace: "jobs", Instance: "frontdoor"}
	err := installer.ReleaseRunFinalizers(t.Context(), client, scope)
	if err == nil || !strings.Contains(err.Error(), "Changes: 1 objects confirmed updated.") || !strings.Contains(err.Error(), "Workflow jobs/worker") || parentUpdates != 1 {
		t.Fatal("partial progress not reported", err, parentUpdates)
	}
	deny = false
	if err := installer.ReleaseRunFinalizers(t.Context(), client, scope); err != nil || parentUpdates != 1 {
		t.Fatal("retry replayed completed parent mutation", err, parentUpdates)
	}
}

func TestFinalizerCancellationStopsObjectRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := argofake.NewSimpleClientset(finalizerRaceObject("workflows"))
	calls := 0
	client.PrependReactor("patch", "workflows", func(ktest.Action) (bool, runtime.Object, error) {
		calls++
		cancel()
		return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "workflows"}, "worker", fmt.Errorf("changed"))
	})
	err := installer.ReleaseRunFinalizers(ctx, client, installer.FinalizerScope{Namespace: "jobs", Instance: "frontdoor"})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("cancellation repeated object write", calls, err)
	}
}
