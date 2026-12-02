package main

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type collectedHoldPorts struct {
	collectedNativePorts
	service.Exec
	service.Logs
}

func TestUnarmedHoldListSurvivesCollectedWorkflow(t *testing.T) {
	p := newHoldProbe(t)
	p.run.ID = "19541954195419541954195419541954"
	p.found = false // The production adapter's native lookup no longer finds the Workflow.
	p.run.Status, p.run.Repo = stepmodel.RunFailed, "origin/team/repo"
	p.run.Origin.AssistRequested, p.run.Origin.WorkflowUID = true, "workflow-uid"
	p.run.HasAdmission = true
	p.run.Admission.Plan = admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "verify-immutability", HoldRefusal: "retries on failure"}}}
	db := statefake.NewRuns(apifake.NewClock().Now)
	db.SeedRepository(stateport.Repository{Canonical: p.run.Repo, Upstream: "origin", Name: "team/repo"})
	db.SeedRun(p.run)
	var err error
	p.run, err = db.LookupRun(t.Context(), nil, p.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	absent := collectedHoldPorts{}
	cfg := service.Config{Publications: db, Promotions: db, MovingGit: absent, HoldStore: db, Holds: heldRuns{p}, Runs: db, Catalog: db, Events: db, Git: absent, Source: absent, Exec: absent, Starter: absent, Logs: absent, Authority: retainedReadAuthority{}, Now: apifake.NewClock().Now, NewID: func() string { return "unused" }, OnError: func(err error) { t.Error(err) }, AfterFunc: func(d time.Duration, f func()) service.Timer { return time.AfterFunc(d, f) }}
	svc, err := service.New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	list, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: p.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := list(t.Context())
	want := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.run.ID, Step: "verify-immutability"}, Reason: "not armed: retries on failure"}
	if err != nil || len(page.Holds) != 1 || page.Holds[0].HeldNotice != want.HeldNotice || page.Holds[0].Reason != want.Reason || page.Holds[0].Actionable || p.effects != 0 {
		t.Fatal("collected workflow hid durable non-actionable reason", page, err, p.effects)
	}
}
