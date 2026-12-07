package service_test

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailureEvidenceReachesAuthorizedRunReaders(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		r.Origin.WorkflowUID = "own-workflow"
		d := &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", WorkflowUID: "own-workflow", Evidence: "Container: main OOMKilled memory cgroup exceeded\nPod event: OOMKilling memory limit reached"}
		r.Diagnostic = d
		f.store.native.SeedRun(r)
		f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: "out of memory", Diagnostic: d}})
		get, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, detail := range []string{get.Detail, get.Steps[0].Detail} {
			if !strings.Contains(detail, "Failure evidence:\n"+d.Evidence) {
				t.Fatal("run detail lost captured evidence", detail)
			}
		}
		if d.Evidence == "" {
			t.Fatal("view mutated stored diagnostic")
		}
	}
}

func TestFailureEvidenceStaysInsideRunScope(t *testing.T) {
	f := setup(t)
	hidden := f.seed(stepmodel.RunFailed)
	hidden.ID, hidden.Repo = strings.Repeat("b", 32), "private/team/hidden"
	hidden.Diagnostic = &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", Evidence: "private failure evidence"}
	f.store.native.SeedRepository(stateport.Repository{Upstream: "private", Name: "hidden", Canonical: hidden.Repo})
	f.store.native.SeedRun(hidden)
	_, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: hidden.ID})
	requireCode(t, err, publicerr.NotFound)
	shown, err := f.s.RunGet(t.Context(), admin(), viewQuery{ID: hidden.ID})
	if err != nil || !strings.Contains(shown.Detail, "private failure evidence") {
		t.Fatal(shown, err)
	}
}

func TestFailureEvidenceLeavesLogMetadataUnchanged(t *testing.T) {
	step := stepmodel.RunStep{DisplayReason: "out of memory", Diagnostic: &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", Evidence: "captured failure evidence"}}
	before := service.NativeLogMeta(step, logcontract.Meta{})
	step.Diagnostic.Evidence = ""
	after := service.NativeLogMeta(step, logcontract.Meta{})
	if !reflect.DeepEqual(before, after) || strings.Contains(before.Detail, "captured failure evidence") {
		t.Fatal("run evidence changed log metadata", before, after)
	}
}

func TestFailureEvidenceHidesReferencedObjectsFromRunReader(t *testing.T) {
	for _, message := range []string{
		`admission webhook "other-tenant-policy-SENTINEL" denied the request: secret "other-tenant-release-SENTINEL" is unavailable`,
		`policy other-tenant-policy-SENTINEL rejected node other-tenant-node-SENTINEL`,
		`exceeded quota: other-tenant-quota-SENTINEL`,
		`workflows.argoproj.io/other-tenant-workflow-SENTINEL not found`,
		`custom resource "other-tenant-resource-SENTINEL" rejected`,
	} {
		t.Run(message, func(t *testing.T) {
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: "Pod creation was refused"}}
			event := core.Event{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: w.UID}, Reason: "FailedCreate", Message: message}
			assertCapturedFailureSafeForReader(t, w, []core.Event{event}, "other-tenant-")
		})
	}
}

func TestFailureEvidenceHidesCompoundSecretsFromRunReader(t *testing.T) {
	for _, message := range []string{
		"password: |\n  SECRET_SENTINEL", "password: [REDACTED] SECRET_SENTINEL", "password: >-\n  SECRET_SENTINEL\n  continuation",
		`{"password":["first","SECRET_SENTINEL"]}`, `token: {nested: [first, SECRET_SENTINEL]}`,
		"password\x01=SECRET_SENTINEL", "password:\n  - SECRET_SENTINEL", "password: first SECRET_SENTINEL",
	} {
		t.Run(message, func(t *testing.T) {
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: message}}
			assertCapturedFailureSafeForReader(t, w, nil, "SECRET_SENTINEL")
		})
	}
}

func assertCapturedFailureSafeForReader(t *testing.T, w *wf.Workflow, events []core.Event, hidden string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.WorkflowUID = string(w.UID)
	out, err := argojob.Project(t.Context(), argojob.Projection{Workflow: w, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	// Round-trip the actual captured diagnostic through its persisted representation.
	body, err := json.Marshal(out.Diagnostic)
	if err != nil {
		t.Fatal(err)
	}
	var saved stepmodel.NativeDiagnostic
	if err = json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), hidden) || strings.Contains(out.Detail, hidden) {
		t.Fatalf("unsafe capture: %s; %s", body, out.Detail)
	}
	r.Diagnostic, r.Detail = &saved, out.Detail
	f.store.native.SeedRun(r)
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(get)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), hidden) || !strings.Contains(get.Detail, "Failure evidence:") {
		t.Fatalf("unsafe or missing authorized detail: %s", body)
	}
}
