package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func holdWorker() apicontract.Caller {
	c := workerCaller()
	c.Agent, c.Host, c.LeaseSession = "lane", "box", "session-one"
	return c
}

func TestHoldClaimReturnsTheHelperEndAfterPickup(t *testing.T) {
	f := heldFixture(t)
	holds := f.c.Holds.(ports.HoldExecFuncs)
	end := at().Add(90 * time.Second)
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
		h := fixtureHold(runID)
		h.OpenBy = end
		h.ClockReason = "assist window"
		h.RemainingMS = 90000
		f.holds.setLive(runID, []model.LiveHold{h})
		return end, nil
	}
	f.c.Holds = holds
	f.restart(t)
	out, err := claimHold(t, f, holdWorker(), nil)
	if err != nil || !out.End.Equal(end) {
		t.Fatal(out, err)
	}
}

// The helper's reported deadline is one instant; a countdown read some time
// after the probe would move it (#2578).
func TestHoldEndIsTheDeadlineTheHelperReported(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.OpenBy = at().Add(20 * time.Minute)
	f.holds.setLive(runID, []model.LiveHold{h})
	f.offset.Store(int64(30 * time.Second))
	page := participationPage(t, t.Context(), f)
	out, err := claimHold(t, f, holdWorker(), nil)
	if err != nil || len(page.Holds) != 1 || !page.Holds[0].End.Equal(h.OpenBy) || !out.End.Equal(h.OpenBy) {
		t.Fatal("hold end drifted from the reported deadline", page, out, err)
	}
}

func claimHold(t *testing.T, f *fixture, c apicontract.Caller, seconds *int64) (apicontract.RunHoldClaimResult, error) {
	t.Helper()
	call, err := f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: runID, Step: "build", HoldGeneration: 1, ExpectS: seconds, Note: "checking inputs"})
	return execute(t.Context(), call, err)
}

func participationPage(t *testing.T, ctx context.Context, f *fixture) apicontract.HoldPage {
	t.Helper()
	call, err := f.s.PrepareRunHoldList(ctx, workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(ctx, call, err)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func assertParticipation(t *testing.T, ctx context.Context, f *fixture, want string) {
	t.Helper()
	page := participationPage(t, ctx, f)
	if len(page.Holds) != 1 || page.Holds[0].HoldReason != want {
		t.Fatalf("hold list: %+v; want %q", page, want)
	}
	call, err := f.s.PrepareRunGet(ctx, workerCaller(), apicontract.RunGetArgs{ID: runID})
	run, err := execute(ctx, call, err)
	if err != nil || len(run.Steps) == 0 || run.Steps[0].HoldReason != want || len(run.Holds) != 1 || run.Holds[0].HoldReason != want {
		t.Fatalf("run_get disagrees: %+v %v", run, err)
	}
}

type holdSessionEnd time.Time

func (e holdSessionEnd) Ended(string) *time.Time { return new(time.Time(e)) }

func TestHoldParticipationStatesAndReadOnlyBrowser(t *testing.T) {
	f := heldFixture(t)
	assertParticipation(t, t.Context(), f, "held; no agent waiting")
	c := holdWorker()
	before := len(f.store.native.Audits())
	c.PassiveRead = true
	if err := f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{fixtureHold(runID).HeldNotice}, f.c.Now()); err != nil {
		t.Fatal(err)
	}
	f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Content: "failure", Selection: logcontract.Selector{Step: "build", StepSet: true}}, nil
	}
	call, err := f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: "build"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	if len(f.store.native.Audits()) != before {
		t.Fatal("browser read became a watcher or pickup")
	}
	c.PassiveRead = false
	if err = f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{fixtureHold(runID).HeldNotice}, f.c.Now()); err != nil {
		t.Fatal(err)
	}
	assertParticipation(t, t.Context(), f, "told lane 0s ago")
	r, _ := f.store.Run(t.Context(), runID)
	if r.Origin.Assisted {
		t.Fatal("telling an agent picked up the hold")
	}
	call, err = f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: "build"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	assertParticipation(t, t.Context(), f, "lane looked 0s ago")
	end := at().Add(time.Minute)
	ctx := stateport.WithSessionEnds(t.Context(), holdSessionEnd(end))
	assertParticipation(t, ctx, f, "lane looked; session ended")
	active := participationPage(t, ctx, f).Holds[0]
	if len(active.Participants) != 1 || active.Participants[0].EndedAt == nil || !active.Participants[0].EndedAt.Equal(end) {
		t.Fatal("session end was missing from its time field", active)
	}
	h := fixtureHold(runID)
	h.State = "expired"
	h.Actionable = false
	f.holds.setLive(runID, []model.LiveHold{h})
	page := participationPage(t, ctx, f)
	if len(page.Holds) != 1 || page.Holds[0].HoldReason != "" {
		t.Fatal("ended hold retained live participation", page)
	}
}

func TestHoldClaimsRetainBothParticipants(t *testing.T) {
	f := heldFixture(t)
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		t.Fatal("claim released the hold")
		return nil
	}
	f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
		t.Fatal("claim resumed the hold")
		return nil
	}
	f.starter.Start = func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
		t.Fatal("claim started another run")
		return apicontract.Receipt{}, nil
	}
	seconds := int64(120)
	first, err := claimHold(t, f, holdWorker(), &seconds)
	if err != nil || !first.End.Equal(at().Add(2*time.Minute)) {
		t.Fatal(first, err)
	}
	assertParticipation(t, t.Context(), f, "lane is on it, expects 2 min")
	f.offset.Store(int64(time.Minute))
	assertParticipation(t, t.Context(), f, "lane is on it, expects 2 min")
	second := holdWorker()
	second.LeaseSession, second.Agent = "session-two", "helper"
	if _, err = claimHold(t, f, second, nil); err != nil {
		t.Fatal("another claimant refused", err)
	}
	assertParticipation(t, t.Context(), f, "lane is on it, expects 2 min; helper is on it, last action 0s ago")
	r, _ := f.store.Run(t.Context(), runID)
	if !r.Origin.Assisted || r.Assistance.Count != 1 {
		t.Fatal("claim was not a pickup", r)
	}
	if len(f.timers.Delays()) != 0 {
		t.Fatal("claim scheduled work", f.timers.Delays())
	}
	page := participationPage(t, t.Context(), f)
	if len(page.Holds[0].Participants) != 2 {
		t.Fatal(page)
	}
	for _, p := range page.Holds[0].Participants {
		if p.Session != "" {
			t.Fatal("private session escaped", p)
		}
	}
	assertHoldClaimAudit(t, f)
}

func TestHoldClaimRefusalsAndCurrentAuthority(t *testing.T) {
	for _, mode := range []string{"stale-generation", "multiline", "long-note", "revoked", "default-owner", "no-assist"} {
		t.Run(mode, func(t *testing.T) {
			checkHoldClaimRefusal(t, mode)
		})
	}
}

func TestHoldClaimReadRequiresRunAuthority(t *testing.T) {
	f := heldFixture(t)
	if _, err := claimHold(t, f, holdWorker(), nil); err != nil {
		t.Fatal(err)
	}
	a := caller()
	a.Scope = []string{"elsewhere"}
	f.store.Actors[a.Fingerprint] = a
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if _, err = execute(t.Context(), call, err); err == nil {
		t.Fatal("out-of-scope reader saw participant labels")
	}
}

func TestHoldExpiryEntryIsDurableAndUnique(t *testing.T) {
	f := heldFixture(t)
	if _, err := claimHold(t, f, holdWorker(), new(int64(60))); err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(runID)
	h.State = "expired"
	h.Actionable = false
	f.offset.Store(int64(2 * time.Minute))
	for range 2 {
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 20, InitialHistory: true})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	assertExpiredEntry(t, page.Events[0])
	call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held"})
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != "expired" {
		t.Fatal(out, err)
	}
}

// Compile-time assertion: the public service remains the owner of delivery facts.
var _ interface {
	RecordHoldDelivery(context.Context, apicontract.Caller, []model.HeldNotice, time.Time) error
} = (*service.Service)(nil)

func assertHoldClaimAudit(t *testing.T, f *fixture) {
	t.Helper()
	var audit stateport.HoldAudit
	found := false
	for _, a := range f.store.native.Audits() {
		if json.Unmarshal([]byte(a.Details), &audit) == nil && audit.Cycle != nil && audit.Cycle.Operation == "claim" && audit.Participant != nil && audit.Participant.Label == "lane" {
			found = a.Actor == holdWorker().Actor.Identity && audit.Participant.Host == "box" && audit.Participant.Note == "checking inputs" && audit.Participant.At.Equal(at())
		}
	}
	if !found {
		t.Fatal("claim did not retain attributed audit")
	}
}

func checkHoldClaimRefusal(t *testing.T, mode string) {
	t.Helper()
	f := heldFixture(t)
	c := holdWorker()
	q := apicontract.RunHoldClaimArgs{ID: runID, Step: "build", HoldGeneration: 1}
	q = holdRefusalInput(t, f, mode, q)
	before := len(f.store.native.Audits())
	call, err := f.s.PrepareRunHoldClaim(t.Context(), c, q)
	if mode == "revoked" {
		delete(f.store.Actors, c.Actor.Fingerprint)
	}
	_, err = execute(t.Context(), call, err)
	if err == nil {
		t.Fatal("claim accepted", mode)
	}
	rows := f.store.native.Audits()[before:]
	if mode == "stale-generation" {
		assertHoldRefusalAudit(t, rows, publicerr.Classify(err).Reason())
	} else if len(rows) != 0 {
		t.Fatal("unauthorized or invalid claim wrote audit", rows)
	}
	run, readErr := f.store.Run(t.Context(), runID)
	if readErr != nil || run.Assistance.Count != 0 {
		t.Fatal("refusal accepted a claim", run, readErr)
	}
}

func holdRefusalInput(t *testing.T, f *fixture, mode string, q apicontract.RunHoldClaimArgs) apicontract.RunHoldClaimArgs {
	t.Helper()
	switch mode {
	case "stale-generation":
		q.HoldGeneration = 2
	case "multiline":
		q.Note = "one\ntwo"
	case "long-note":
		q.Note = strings.Repeat("x", 81)
	case "default-owner", "no-assist":
		r, _ := f.store.Run(t.Context(), runID)
		if mode == "no-assist" {
			r.Origin.AssistRequested = false
		} else {
			r.Origin.AssistDefault = true
			r.Origin.Actor = "other"
		}
		f.store.native.SeedRun(r)
	}
	return q
}

func assertExpiredEntry(t *testing.T, event model.AgentEvent) {
	t.Helper()
	var end model.HoldEnd
	if json.Unmarshal(event.Data, &end) != nil || end.Outcome != "expired" || end.Step != "build" || len(end.Participants) != 1 || end.Participants[0].Label != "lane" {
		t.Fatal(string(event.Data))
	}
}

func TestHoldDeliveryTimeIsTheAnswerTime(t *testing.T) {
	f := heldFixture(t)
	answerAt := f.c.Now()
	f.offset.Store(int64(10 * time.Second))
	if err := f.s.RecordHoldDelivery(t.Context(), holdWorker(), []model.HeldNotice{fixtureHold(runID).HeldNotice}, answerAt); err != nil {
		t.Fatal(err)
	}
	assertParticipation(t, t.Context(), f, "told lane 10s ago")
}

func TestClaimRejectsReplacementPodAtSameGeneration(t *testing.T) {
	f := heldFixture(t)
	q := apicontract.RunHoldClaimArgs{ID: runID, Step: "build", HoldGeneration: 1, PodUID: new("old-pod"), Note: "checking generator"}
	call, err := f.s.PrepareRunHoldClaim(t.Context(), holdWorker(), q)
	_, err = execute(t.Context(), call, err)
	if err == nil || publicerr.Classify(err).Reason() != "hold pod changed" {
		t.Fatal("stale claim", err)
	}
	page := participationPage(t, t.Context(), f)
	if len(page.Holds) != 1 || len(page.Holds[0].Participants) != 0 {
		t.Fatal("participant added to replacement", page)
	}
	q.PodUID = new(page.Holds[0].PodUID)
	call, err = f.s.PrepareRunHoldClaim(t.Context(), holdWorker(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	page = participationPage(t, t.Context(), f)
	if len(page.Holds) != 1 || len(page.Holds[0].Participants) != 1 || page.Holds[0].Participants[0].Note != q.Note {
		t.Fatal(page)
	}
}
