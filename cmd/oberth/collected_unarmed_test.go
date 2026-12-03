package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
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

func (collectedHoldPorts) Usage(context.Context, stateport.Run) (logcontract.Usage, error) {
	return logcontract.Usage{}, nil
}

func TestUnarmedHoldListSurvivesCollectedWorkflow(t *testing.T) {
	checkUnavailableUnarmedList(t, "collected", true)
}

func TestUnarmedHoldListSurvivesNativeLookupFailure(t *testing.T) {
	for _, kind := range []string{"lookup", "holds"} {
		for _, diagnostic := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/diagnostic=%v", kind, diagnostic), func(t *testing.T) {
				checkUnavailableUnarmedList(t, kind, diagnostic)
			})
		}
	}
}

func checkUnavailableUnarmedList(t *testing.T, kind string, diagnostic bool) {
	t.Helper()
	p, fault := unavailableHoldProbe(t, kind, diagnostic)
	var reported []error
	svc, db := unavailableHoldService(t, p, func(err error) { reported = append(reported, err) })
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	list, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: p.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := list(t.Context())
	if kind != "collected" {
		if !errors.Is(err, fault) || len(page.Holds) != 0 || len(reported) != 1 || !errors.Is(reported[0], fault) {
			t.Fatal("live lookup failure must remain an error even with frozen reasons", page, err, reported)
		}
	} else {
		checkUnavailableReason(t, p.run.ID, page, err)
	}
	checkUnavailableReadEffects(t, p, db)
	if diagnostic {
		checkUnavailableRunGet(t, svc, caller, p.run.ID)
	}
}

func checkUnavailableRunGet(t *testing.T, svc *service.Service, caller apicontract.Caller, id string) {
	t.Helper()
	get, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	record, err := get(t.Context())
	want := []model.UnarmedStep{{Step: "verify-immutability", Reason: "not armed: retries on failure"}}
	if err != nil || !reflect.DeepEqual(record.UnarmedSteps, want) {
		t.Fatal("run get hid durable non-actionable reason", record.UnarmedSteps, err)
	}
}

func checkUnavailableReadEffects(t *testing.T, p *holdNativeProbe, db *statefake.Runs) {
	t.Helper()
	current, err := db.LookupRun(t.Context(), nil, p.run.ID)
	wantReads := 0
	if p.nativeErr != nil {
		wantReads = 1
	}
	if err != nil || !reflect.DeepEqual(current, p.run) || p.effects != wantReads {
		t.Fatal("unavailable diagnostic read changed run or dispatched native work", current, err, p.effects)
	}
}

func checkUnavailableReason(t *testing.T, id string, page apicontract.HoldPage, err error) {
	t.Helper()
	want := model.LiveHold{HeldNotice: model.HeldNotice{RunID: id, Step: "verify-immutability"}, Reason: "not armed: retries on failure"}
	if err != nil || len(page.Holds) != 1 || !reflect.DeepEqual(page.Holds[0], want) {
		t.Fatal("collected workflow hid durable non-actionable reason", page, err)
	}
}

func unavailableHoldService(t *testing.T, p *holdNativeProbe, report func(error)) (*service.Service, *statefake.Runs) {
	t.Helper()
	db := statefake.NewRuns(apifake.NewClock().Now)
	db.SeedRepository(stateport.Repository{Canonical: p.run.Repo, Upstream: "origin", Name: "team/repo"})
	db.SeedRun(p.run)
	var err error
	p.run, err = db.LookupRun(t.Context(), nil, p.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	absent := collectedHoldPorts{}
	cfg := service.Config{Publications: db, Promotions: db, MovingGit: absent, HoldStore: db, Holds: heldRuns{p}, Runs: db, Catalog: db, Events: db, Git: absent, Source: absent, Exec: absent, Starter: absent, Logs: absent, Authority: retainedReadAuthority{}, Now: apifake.NewClock().Now, NewID: func() string { return "unused" }, OnError: report, AfterFunc: func(d time.Duration, f func()) service.Timer { return time.AfterFunc(d, f) }}
	svc, err := service.New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return svc, db
}

func unavailableHoldProbe(t *testing.T, kind string, diagnostic bool) (*holdNativeProbe, error) {
	t.Helper()
	p := newHoldProbe(t)
	p.run.ID = "19541954195419541954195419541954"
	fault := errors.New("native state unavailable")
	switch kind {
	case "collected":
		p.found = false
	case "lookup":
		p.findErr = fault
	case "holds":
		p.nativeErr = fault
	}
	p.run.Status, p.run.Repo = stepmodel.RunRunning, "origin/team/repo"
	if kind == "collected" {
		p.run.Status = stepmodel.RunFailed
	}
	p.run.Origin.AssistRequested, p.run.Origin.WorkflowUID = true, "workflow-uid"
	p.run.HasAdmission = true
	if diagnostic {
		p.run.Admission.Plan = admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "verify-immutability", HoldRefusal: "retries on failure"}}}
	}
	p.run.Steps = stateport.ProjectSteps(p.run, nil)
	return p, fault
}
