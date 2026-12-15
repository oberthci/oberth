package service_test

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Match the observed order: the helper holds while its native node is Pending,
// an observation is unverified, then the native node and hold are ready.
func TestHeldFirstProjectionAcrossViews(t *testing.T) {
	f := queuedHeldFixture(t, true)
	repoDefaultTopic(f)
	for _, phase := range []string{"pending", "unverified", "verified"} {
		t.Run(phase, func(t *testing.T) {
			setHeldFirstPhase(t, f, phase)
			get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil {
				t.Fatal(err)
			}
			checkHeldFirstRecord(t, get, phase)
			checkHeldFirstLists(t, f, phase)
			checkHeldFirstTransports(t, f, phase)
			checkHeldFirstRepository(t, f, phase)
		})
	}
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil || r.Status != stepmodel.RunQueued || r.Steps[0].Status != stepmodel.StepQueued {
		t.Fatal("hold presentation mutated native facts", r, err)
	}
}

func setHeldFirstPhase(t *testing.T, f *fixture, phase string) {
	t.Helper()
	h := fixtureHold(runID)
	if phase == "pending" {
		h.Actionable, h.Reason, h.Detail, h.Remedy = false, "starting", "native node is Pending", model.HoldRetryRemedy
	}
	if phase == "unverified" {
		h.State, h.Generation, h.AvailabilityUnknown, h.Actionable = "", 0, true, false
	}
	f.holds.setLive(runID, []model.LiveHold{h})
}

func checkHeldFirstSummary(t *testing.T, got stepmodel.RunSummary, phase string) {
	t.Helper()
	reason := stepmodel.ReasonHeld
	if phase == "unverified" {
		reason = "hold state unknown"
	}
	if got.Status != stepmodel.RunRunning || got.DisplayReason != reason {
		t.Fatalf("%s: run status=%s reason=%q", phase, got.Status, got.DisplayReason)
	}
	for _, step := range got.Steps {
		if step.Path == "build" {
			checkHeldFirstStep(t, step, phase, reason)
		}
	}
	if phase == "pending" && (!strings.Contains(got.Detail, "starting") || !strings.Contains(got.Detail, "native node is Pending")) {
		t.Fatal("starting refusal disappeared from run detail", got.Detail)
	}
}

func checkHeldFirstStep(t *testing.T, step stepmodel.RunStep, phase, reason string) {
	t.Helper()
	want := stepmodel.StepHeld
	if phase == "verified" {
		reason = "held; not picked up yet, 20 min left"
	}
	if phase == "unverified" {
		if step.Status != stepmodel.StepQueued || step.DisplayReason != "starting containers" || step.Attempts[len(step.Attempts)-1].Status != stepmodel.StepQueued {
			t.Fatal("unverified hold changed released queued step", step)
		}
		return
	}
	if step.Status != want || step.DisplayReason != reason || step.Attempts[len(step.Attempts)-1].Status != want {
		t.Fatalf("%s: step=%+v", phase, step)
	}
	if phase == "pending" && !strings.Contains(step.Detail, "starting") {
		t.Fatal("starting refusal disappeared from step detail", step.Detail)
	}
}

func checkHeldFirstRecord(t *testing.T, got apicontract.RunRecord, phase string) {
	t.Helper()
	if !got.Held {
		t.Fatal("hold disappeared", phase)
	}
	checkHeldFirstSummary(t, got.RunSummary, phase)
}

func checkHeldFirstLists(t *testing.T, f *fixture, phase string) {
	t.Helper()
	for _, q := range []viewQuery{{}, {Held: true}} {
		page, err := f.s.RunList(t.Context(), caller(), q)
		if err != nil || len(page.Runs) != 1 {
			t.Fatal(page, err)
		}
		checkHeldFirstRecord(t, page.Runs[0], phase)
	}
	status, err := f.s.Status(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	checkHeldFirstSummary(t, status, phase)
}

func checkHeldFirstTransports(t *testing.T, f *fixture, phase string) {
	t.Helper()
	var web apicontract.RunRecord
	readCurrentFailureView(t, f, "/api/runs/"+runID, &web)
	checkHeldFirstRecord(t, web, phase)
	var webList apicontract.RunPage
	readCurrentFailureView(t, f, "/api/runs?held=true", &webList)
	if len(webList.Runs) != 1 {
		t.Fatal(webList)
	}
	checkHeldFirstRecord(t, webList.Runs[0], phase)
	remote := quotaHTTPClient(t, f, workerCaller())
	get := quotaCall[apicontract.RunRecord](t, remote, "run_get", apicontract.RunGetArgs{ID: runID})
	checkHeldFirstRecord(t, get, phase)
	page := quotaCall[apicontract.RunPage](t, remote, "run_list", apicontract.RunListArgs{Held: true})
	if len(page.Runs) != 1 {
		t.Fatal(page)
	}
	checkHeldFirstRecord(t, page.Runs[0], phase)
}

func checkHeldFirstRepository(t *testing.T, f *fixture, phase string) {
	t.Helper()
	call, err := f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{})
	page, err := execute(t.Context(), call, err)
	if err != nil || len(page.Repositories) != 1 || page.Repositories[0].LatestRun == nil {
		t.Fatal(page, err)
	}
	checkHeldFirstSummary(t, *page.Repositories[0].LatestRun, phase)
}

func TestHeldFirstWaitKeepsProjectionAndEligibility(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := queuedHeldFixture(t, true)
		for _, phase := range []string{"pending", "unverified", "verified"} {
			setHeldFirstPhase(t, f, phase)
			out, err := f.s.Wait(t.Context(), caller(), viewQuery{ID: runID, Until: "held"}, time.Second)
			if err != nil || out.Run == nil || out.TimedOut != (phase != "verified") {
				t.Fatal("presentation changed hold readiness", phase, out, err)
			}
			checkHeldFirstSummary(t, *out.Run, phase)
		}
	})
}

func TestHeldFirstOtherRefusalsAndSourceStop(t *testing.T) {
	f := queuedHeldFixture(t, true)
	for _, reason := range []string{"starting", "pipeline changed", model.HoldClosedReason, model.HoldReleasedReason} {
		h := fixtureHold(runID)
		h.Actionable, h.Reason, h.Detail, h.Remedy = false, reason, "native eligibility detail", model.HoldRetryRemedy
		f.holds.setLive(runID, []model.LiveHold{h})
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		want := reason
		if reason == "starting" {
			want = stepmodel.ReasonHeld
		}
		if got.DisplayReason != want || got.Steps[0].DisplayReason != want {
			t.Fatal("hold projection changed another refusal", got)
		}
		if reason == "starting" {
			stopped, detail := service.SourceStepStop(got.Steps[0], h.NodeID)
			if !stopped || detail != stepmodel.ReasonHeld {
				t.Fatal("held source stop lost its reason", stopped, detail)
			}
		}
	}
}
