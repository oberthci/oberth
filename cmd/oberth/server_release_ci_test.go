package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestServerCISuffixRerunRechecksReleaseRouting(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v6.12.111-r4", "v2.0.0-rc.2"} {
		f := newDeliveryFixture(t)
		old := acceptCISuffixRun(t, f, version, *f.run.CommitSHA)
		repo, err := f.o.c.store.Repository(t.Context(), old.Repo, nil)
		if err != nil {
			t.Fatal(err)
		}
		f.o.settings.Routes = workflowpolicy.ReleaseRoutes{old.Repo: {{Pattern: "v*", File: ".oberth/a.yaml"}, {Pattern: "*", File: ".oberth/b.yaml"}}}
		r := app.Request{Repository: old.Repo, Ref: gitport.Ref{Name: old.Ref, ObjectSHA: old.ObjectSHA, CommitSHA: *old.CommitSHA}, Trigger: model.TriggerTag}
		err = f.o.resolveRelease(t.Context(), repo, &r, old.ID)
		if err == nil || r.Original != nil {
			t.Fatal("CI rerun skipped fresh release routing", r, err)
		}
	}
}

func acceptCISuffixRun(t *testing.T, f deliveryFixture, version, commit string) stateport.Run {
	t.Helper()
	old, err := f.o.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	v := old.Admission.Clone()
	v.RunID, v.Ref, v.ObjectSHA, v.CommitSHA, v.Trigger = "old-ci-tag", "refs/tags/"+version, commit, commit, model.TriggerTag
	v.SourceBindings = []sourcecontract.Binding{{Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}, Revision: sourcecontract.Revision{Repository: old.Repo, Commit: commit}}}
	prepared, err := admissioncontract.Seal(v)
	if err != nil {
		t.Fatal(err)
	}
	a := actor.Actor{Identity: old.Origin.Actor, AuthMethod: "cert", Admin: true}
	ci := model.CIRequest{ReceiveID: v.RunID, Repo: old.Repo, Ref: v.Ref, ObjectSHA: commit, CommitSHA: &commit, Trigger: model.TriggerTag, Actor: a}
	accepted, err := f.o.c.store.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID, Repository: ci.Repo, Actor: a, Runs: []stateport.Acceptance{{Request: ci, Prepared: prepared}}})
	if err != nil {
		t.Fatal(err)
	}
	r := accepted.Runs[0]
	if err := f.o.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	return r
}
