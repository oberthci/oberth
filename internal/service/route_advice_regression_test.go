package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAuthorCommitPushResumeAdviceAcrossReads(t *testing.T) {
	for _, route := range []string{"open", "closed", "finishing"} {
		t.Run(route, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			r.Admission.Plan.Entries[1].HoldRefusal = admissioncontract.HoldAuthorCommit
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test"}
			want, advisory := "git push oberth HEAD -o oberth.resume=1", pushResumeAdvice
			switch route {
			case "closed":
				r.Origin.ResumeAvailability.Available = false
				want, advisory = "git push oberth HEAD -o oberth.run=1 # fix and commit first", "No hold recorded. Commit the fix and push with -o oberth.run=1."
			case "finishing":
				r.Origin.ResumeAvailability = model.ResumeAvailability{}
				f.c.ResumeCollectionDelay = func(context.Context, stateport.Run) (time.Duration, bool) { return 20 * time.Second, true }
				f.restart(t)
				want, advisory = "run is still finishing; resume possible in about 20 s", ""
			}
			f.store.native.SeedRun(r)
			seedLateFailureSteps(f, r)
			for _, v := range readNextViews(t, f, r) {
				requireNextAdvice(t, v, want)
			}
			f.requireResumeAdvice(t, caller(), r, advisory)
			requireFinishedRouteAdvice(t, f, r, want)
		})
	}
}

func requireFinishedRouteAdvice(t *testing.T, f *fixture, r stateport.Run, want string) {
	t.Helper()
	f.store.native.SeedEvent(model.AgentEvent{Kind: "run.finished", Repo: r.Repo, RunID: r.ID})
	page, err := f.s.EventsSince(t.Context(), caller(), eventsInput{Own: true, Kinds: []model.EventKind{model.EventRunFinished}})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	requireNextAdvice(t, stepmodel.RunSummary{Next: page.Events[0].NextCommand}, want)
}

func TestAuthorCommitRootInfrastructureAdvice(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	nextSnapshot(&r)
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "", Name: "build", HoldRefusal: admissioncontract.HoldAuthorCommit}}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, nil)
	for _, v := range readNextViews(t, f, r) {
		requireNextAdvice(t, v, "oberth run rerun "+r.ID)
	}
	f.requireResumeAdvice(t, caller(), r, plainRerunAdvice)
	requireFinishedRouteAdvice(t, f, r, "oberth run rerun "+r.ID)
}

func TestAuthorCommitRootFailureAcrossReads(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	nextSnapshot(&r)
	r.Total, r.Failed = 1, 1
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Name: "build", NodeID: "node"}
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "", Name: "build", HoldRefusal: admissioncontract.HoldAuthorCommit}}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "", Name: "build", Status: stepmodel.StepFailed}})
	want := "git push oberth HEAD -o oberth.run=1 # fix and commit first"
	for _, v := range readNextViews(t, f, r) {
		requireNextAdvice(t, v, want)
	}
	f.requireResumeAdvice(t, caller(), r, "No hold recorded. Commit the fix and push with -o oberth.run=1.")
	requireFinishedRouteAdvice(t, f, r, want)
}

func TestUnreadableHelperHasNoRepairRoute(t *testing.T) {
	for _, data := range []string{`{}`, `{"step":"build","node_id":"node","pod_uid":"pod"}`} {
		t.Run(data, func(t *testing.T) {
			f := heldFixture(t)
			// This is the native helper failure shape: identity without a verified generation or capability.
			h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: runID, Step: "build", NodeID: "node", PodUID: "pod", Reason: model.HoldAvailabilityUnknownReason}, AvailabilityUnknown: true}
			f.holds.setLive(runID, []model.LiveHold{h})
			call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
			page, err := execute(t.Context(), call, err)
			if err != nil || len(page.Holds) != 1 {
				t.Fatal(page, err)
			}
			requireNoRepairRoute(t, page.Holds[0])
			f.store.native.SeedEvent(model.AgentEvent{Kind: "run.held", Repo: repository, RunID: runID, Data: json.RawMessage(data)})
			events, err := f.s.EventsSince(t.Context(), caller(), eventsInput{Own: true, Kinds: []model.EventKind{model.EventRunHeld}})
			if err != nil || len(events.Events) == 0 {
				t.Fatal(events, err)
			}
			requireNoRepairRoute(t, events.Events[len(events.Events)-1].Data)
		})
	}
}

func requireNoRepairRoute(t *testing.T, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"repair_route"`) || strings.Contains(string(raw), "exec, then resume") {
		t.Fatalf("unreadable helper advertised a repair route: %s", raw)
	}
}
