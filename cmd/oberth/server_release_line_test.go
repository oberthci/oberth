package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

type releaseLineCase struct {
	proposed, known string
	blocked         bool
}

func TestStoredReleaseOrderIsScopedToLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []releaseLineCase{
		{"v5.15.221-r2", "v6.12.111-r4", false},
		{"v5.15.221-rc.2", "v6.12.111-rc.10", false},
		{"v5.15.221", "v5.16.0", false},
		{"v5.15.221", "v5.15.222", true},
		{"v5.15.221-r2", "v5.15.221-r10", true},
		{"v5.15.221-rc.2", "v5.15.221-rc.10", true},
		{"v5.15.221-rc.2", "v5.15.221", true},
		{"v5.15.221-r2", "v5.15.221-r2", true},
	} {
		for _, mode := range []string{"fresh", "rerun"} {
			t.Run(tc.proposed+"/"+tc.known+"/"+mode, func(t *testing.T) {
				checkStoredReleaseLine(t, tc, mode)
			})
		}
	}
}

func checkStoredReleaseLine(t *testing.T, tc releaseLineCase, mode string) {
	t.Helper()
	f := newDeliveryFixture(t)
	build, err := f.o.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.o.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: build.ID, Revision: build.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	r := app.Request{Repository: f.run.Repo, Release: true, Trigger: model.TriggerTag, Ref: gitport.Ref{Name: "refs/tags/" + tc.proposed, ObjectSHA: f.run.ObjectSHA, CommitSHA: *f.run.CommitSHA}, ReleaseHead: gitport.Ref{CommitSHA: *f.run.CommitSHA}}
	if mode == "rerun" {
		old := f.recordLineRelease(t, tc.proposed, stepmodel.RunFailed)
		r.Original = &old
	}
	f.recordLineRelease(t, tc.known, stepmodel.RunPassed)
	facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, f.o.c.store)
	if !tc.blocked {
		want := admissioncontract.ReleaseFacts{Version: tc.proposed, TestedCommit: r.Ref.CommitSHA, DefaultCommit: r.ReleaseHead.CommitSHA, BuildStatus: "passed"}
		if err != nil || facts != want {
			t.Fatal("another release line blocked the release", facts, err)
		}
		return
	}
	var refused *app.Refusal
	if !errors.As(err, &refused) || refused.Code != "release_old" {
		t.Fatal("same-line downgrade or replay was admitted", err)
	}
	checkReleaseBlocker(t, err, tc.known)
}

func checkReleaseBlocker(t *testing.T, err error, known string) {
	t.Helper()
	wire, encodeErr := json.Marshal(publicerr.Classify(err))
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	var diagnostic bytes.Buffer
	cli := application{diagnostic: &diagnostic}
	if renderErr := cli.renderRefusal(wire, commonOptions{}); renderErr != nil {
		t.Fatal(renderErr)
	}
	if !strings.Contains(diagnostic.String(), known) {
		t.Fatalf("default CLI refusal omits blocking version %q: %s", known, diagnostic.String())
	}
	if !strings.Contains(string(wire), known) || !strings.Contains(err.Error(), known) {
		t.Fatal("blocking version missing from public refusal", err, string(wire), encodeErr)
	}
}

func (f deliveryFixture) recordLineRelease(t *testing.T, version string, status stepmodel.RunStatus) stateport.Run {
	t.Helper()
	v := f.run.Admission.Clone()
	v.RunID, v.Ref, v.Trigger, v.SelectedFile = "release-"+version+"-"+string(status), "refs/tags/"+version, model.TriggerTag, workflowpolicy.ReleaseFile
	facts := admissioncontract.ReleaseFacts{Version: version, TestedCommit: v.CommitSHA, DefaultCommit: v.CommitSHA, BuildStatus: "passed"}
	for name, value := range facts.Parameters() {
		v.Workflow.Spec.Arguments.Parameters = append(v.Workflow.Spec.Arguments.Parameters, wf.Parameter{Name: name, Value: wf.AnyStringPtr(value)})
	}
	prepared, err := admissioncontract.Seal(v)
	if err != nil {
		t.Fatal(err)
	}
	a := actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}
	ci := model.CIRequest{ReceiveID: v.RunID, Repo: v.Repository, Ref: v.Ref, ObjectSHA: v.ObjectSHA, CommitSHA: &v.CommitSHA, Trigger: v.Trigger, Actor: a}
	accepted, err := f.o.c.store.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID, Repository: ci.Repo, Actor: a, Runs: []stateport.Acceptance{{Request: ci, Prepared: prepared, Release: true}}})
	if err != nil {
		t.Fatal(err)
	}
	r := accepted.Runs[0]
	if err := f.o.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}); err != nil {
		t.Fatal(err)
	}
	r, err = f.o.c.store.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
