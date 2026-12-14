package main

import (
	"encoding/json"
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
	"time"
)

func TestFailureEvidenceUnicodeWhitespaceFromRunReader(t *testing.T) {
	t.Parallel()
	// Evidence is withheld as a whole; retain ASCII and non-ASCII spacing for each shape and source.
	for _, r := range []rune{' ', '\u00a0'} {
		t.Run(fmt.Sprintf("U+%04X", r), func(t *testing.T) {
			t.Parallel()
			space := string(r)
			for _, tc := range []struct{ name, message, hidden string }{
				{"reference-bare", "admission denied by policy" + space + "other-tenant-SENTINEL", "other-tenant-"},
				{"reference-colon", "admission denied by policy" + space + ":" + space + "other-tenant-SENTINEL", "other-tenant-"},
				{"assignment-before", "password" + space + "=SECRET_SENTINEL", "SECRET_SENTINEL"},
				{"assignment-both", "password" + space + "=" + space + "SECRET_SENTINEL", "SECRET_SENTINEL"},
				{"assignment-after", "password=" + space + "SECRET_SENTINEL", "SECRET_SENTINEL"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					event := core.Event{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: "own-workflow"}, Reason: "FailedCreate", Message: tc.message}
					reasonEvent := event
					reasonEvent.Reason, reasonEvent.Message = tc.message, "admission denied"
					for _, source := range []struct {
						name, message string
						events        []core.Event
					}{
						{"workflow", tc.message, nil},
						{"event", "admission denied", []core.Event{event}},
						{"event-reason", "admission denied", []core.Event{reasonEvent}},
					} {
						t.Run(source.name, func(t *testing.T) {
							w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: source.message}}
							assertCapturedFailureSafeForReader(t, w, source.events, tc.hidden)
						})
					}
				})
			}
		})
	}
}

func TestFailureEvidenceHidesReferencedObjectsFromRunReader(t *testing.T) {
	t.Parallel()
	for _, message := range []string{
		`admission webhook "other-tenant-policy-SENTINEL" denied the request: secret "other-tenant-release-SENTINEL" is unavailable`,
		`policy other-tenant-policy-SENTINEL rejected node other-tenant-node-SENTINEL`,
		`exceeded quota: other-tenant-quota-SENTINEL`,
		`workflows.argoproj.io/other-tenant-workflow-SENTINEL not found`,
		`custom resource "other-tenant-resource-SENTINEL" rejected`,
		"admission denied by policy\nother-tenant-SENTINEL",
		"admission denied by policy\n:\nother-tenant-SENTINEL",
	} {
		t.Run(message, func(t *testing.T) {
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: "Pod creation was refused"}}
			event := core.Event{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: w.UID}, Reason: "FailedCreate", Message: message}
			assertCapturedFailureSafeForReader(t, w, []core.Event{event}, "other-tenant-")
		})
	}
}

func TestFailureEvidenceHidesCompoundSecretsFromRunReader(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ message, hidden string }{
		{"password: |\n  SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"password: [REDACTED] SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"password: >-\n  SECRET_SENTINEL\n  continuation", "SECRET_SENTINEL"},
		{`{"password":["first","SECRET_SENTINEL"]}`, "SECRET_SENTINEL"},
		{`token: {nested: [first, SECRET_SENTINEL]}`, "SECRET_SENTINEL"},
		{"password\x01=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"password:\n  - SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"password: first SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"password\n=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"password\n=\nSECRET_SENTINEL", "SECRET_SENTINEL"},
		{"{\"password\"\n: 847392613}", "847392613"},
	} {
		t.Run(tc.message, func(t *testing.T) {
			t.Parallel()
			for _, source := range []string{"workflow", "event"} {
				t.Run(source, func(t *testing.T) {
					w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: tc.message}}
					var events []core.Event
					if source == "event" {
						w.Status.Message = "admission denied"
						events = []core.Event{{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: w.UID}, Reason: "FailedCreate", Message: tc.message}}
					}
					assertCapturedFailureSafeForReader(t, w, events, tc.hidden)
				})
			}
		})
	}
}

func assertCapturedFailureSafeForReader(t *testing.T, w *wf.Workflow, events []core.Event, hidden string) apicontract.RunRecord {
	t.Helper()
	t.Parallel()
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "21622162216221622162216221622162")
	db := reader.owner.c.store
	binding := nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)}, RepositoryID: run.RepositoryID, RunID: run.ID, Revision: sourcecontract.Revision{Repository: run.Repo, Commit: *run.CommitSHA}, Ref: run.Ref, Trigger: string(run.Origin.Trigger), Identity: run.Admission.Digest, SpecSHA256: run.Admission.SpecDigest}
	if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: run.Origin.Actor}, binding); err != nil {
		t.Fatal(err)
	}
	run, err := db.Run(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := argojob.Project(t.Context(), argojob.Projection{Workflow: w, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: stepmodel.RunFailed, Diagnostic: out.Diagnostic, Detail: out.Detail}); err != nil {
		t.Fatal(err)
	}
	svc := failedMainLogService(t, reader)
	upstream, _, _ := strings.Cut(run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "cert", Scope: []string{upstream}}}
	get := readCapturedFailure(t, svc, caller, run.ID)
	body, err := json.Marshal(get)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), hidden) || !strings.Contains(get.Detail, "detail withheld: admin only") || !strings.Contains(get.Detail, "ask the operator for the raw evidence") {
		t.Fatalf("unsafe or missing authorized detail: %s", body)
	}
	caller.Actor.Admin = true
	raw := readCapturedFailure(t, svc, caller, run.ID)
	if !strings.Contains(raw.Detail, out.Diagnostic.Evidence) || strings.Contains(raw.Detail, "detail withheld: admin only") {
		t.Fatalf("admin lost raw evidence: %+v", raw)
	}

	return get

}

func TestFailureEvidenceStructuredForRunReader(t *testing.T) {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: "password=SECRET_SENTINEL"}}
	stamp := meta.NewTime(time.Unix(100, 0).UTC())
	own := core.Event{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", Name: "same-name", UID: w.UID}, Reason: "FailedCreate", Count: 3, FirstTimestamp: stamp, LastTimestamp: stamp, Message: "policy other-tenant-SENTINEL"}
	foreign := own
	foreign.InvolvedObject.UID, foreign.Reason, foreign.Message = "foreign-workflow", "OOMKilled", "FOREIGN_SENTINEL"
	get := assertCapturedFailureSafeForReader(t, w, []core.Event{own, foreign}, "SENTINEL")
	if get.Diagnostic == nil || len(get.Diagnostic.FailureFacts) != 1 {
		t.Fatalf("missing own structured evidence: %+v", get.Diagnostic)
	}
	fact := get.Diagnostic.FailureFacts[0]
	if fact.Kind != "Workflow" || fact.UID != "own-workflow" || fact.Reason != "FailedCreate" || fact.Count != 3 || !fact.FirstAt.Equal(stamp.Time) || !fact.LastAt.Equal(stamp.Time) || !strings.Contains(get.Detail, "Workflow FailedCreate") {
		t.Fatalf("wrong safe facts: %+v", get)
	}
}

func readCapturedFailure(t *testing.T, svc *service.Service, caller apicontract.Caller, id string) apicontract.RunRecord {
	t.Helper()
	read, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	get, err := read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return get
}
