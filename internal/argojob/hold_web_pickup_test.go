package argojob

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldListsExpireAfterNoticeWindow(t *testing.T) {
	for _, passive := range []bool{true, false} {
		t.Run(map[bool]string{true: "web", false: "agent"}[passive], func(t *testing.T) {
			checkHoldListExpiry(t, passive)
		})
	}
}

func checkHoldListExpiry(t *testing.T, passive bool) {
	t.Helper()
	o, clock := noticeOwner(t, 1800, int(admissioncontract.DefaultHoldNoticeTTL/time.Second))
	svc, runs, caller := noticeReadService(t, o, clock)
	caller.PassiveRead = passive
	clock.advance(150 * time.Second)
	call, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: "abcdef01"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	assertNoticeCountdown(t, page.Holds[0])
	assertHoldWaitReason(t, svc, caller, holdWaitReason{"held; not opened yet, 3 min left", 150000, "notice window"})
	r, err := runs.Run(t.Context(), "abcdef01")
	if err != nil || r.Origin.Assisted || len(r.Assistance.Cycles) != 0 {
		t.Error("read changed assistance", r.Assistance, err)
	}
	clock.advance(149 * time.Second)
	if o.expire() {
		t.Fatal("hold ended before notice window")
	}
	clock.advance(time.Second)
	if !o.expire() {
		t.Fatal("hold list extended original notice deadline", o.timeLeft())
	}
	if o.outcome != "expired" || o.authoredExit() != 7 || len(r.Assistance.Cycles) != 0 {
		t.Fatal("unpicked hold did not end with original failure", o.outcome, o.authoredExit(), r.Assistance)
	}
}

type noticeReadAuthority struct{ service.AuthorityStore }

func (noticeReadAuthority) Current(_ context.Context, a actor.Actor) (actor.Actor, error) {
	return a, nil
}
func (noticeReadAuthority) KeyPolicy(context.Context, actor.Actor) (service.KeyPolicy, error) {
	return service.KeyPolicy{Agent: true}, nil
}

type noticeReadHolds struct {
	service.HoldExec
	owner *holdOwner
	hold  model.LiveHold
}

func (h noticeReadHolds) List(ctx context.Context, _ stateport.Run) ([]model.LiveHold, error) {
	_, f, _, _ := h.owner.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	applyHoldClock(&h.hold, f)
	return []model.LiveHold{h.hold}, nil
}
func (h noticeReadHolds) Pickup(ctx context.Context, _ stateport.Run, _ model.LiveHold, expectS *int64) (time.Time, error) {
	_, f, _, _ := h.owner.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "claim", Op: "pickup", ExpectS: expectS})
	if f.Type != "held" {
		return time.Time{}, notHeld(nil)
	}
	return f.OpenBy, nil
}

type noticeReadTimer struct{}

func (noticeReadTimer) Stop() bool { return true }

type noticeReadLogs struct{ service.Logs }

func (noticeReadLogs) Read(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
	result := apicontract.LogResult{Content: "original failure"}
	result.Selection.Step, result.Selection.StepSet = "build", true
	return result, nil
}

func TestHeldLogDoesNotOpenButClaimSetsEnd(t *testing.T) {
	o, clock := noticeOwner(t, 1800, int(admissioncontract.DefaultHoldNoticeTTL/time.Second))
	svc, runs, caller := noticeReadService(t, o, clock)
	assertHoldWaitReason(t, svc, caller, holdWaitReason{"held; not opened yet, 5 min left", 300000, "notice window"})
	clock.advance(150 * time.Second)
	log, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: "abcdef01", Step: "build"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := log(t.Context())
	if err != nil || out.Content != "original failure" || o.timeLeft() != 150*time.Second {
		t.Fatal("log read moved the notice window", out, o.timeLeft(), err)
	}
	r, err := runs.Run(t.Context(), "abcdef01")
	if err != nil || r.Origin.Assisted || len(r.Assistance.Cycles) != 0 {
		t.Fatal("log read attributed assistance", r.Assistance, err)
	}
	claim := func(seconds int64) time.Time {
		t.Helper()
		call, err := svc.PrepareRunHoldClaim(t.Context(), caller, apicontract.RunHoldClaimArgs{ID: r.ID, Step: "build", HoldGeneration: 1, ExpectS: &seconds})
		result, err := execute(t, call, err)
		if err != nil {
			t.Fatal(err)
		}
		return result.End
	}
	if end := claim(30); !end.Equal(clock.Now().Add(30 * time.Second)) {
		t.Fatal("claim answered with the wrong end", end)
	}
	assertHoldWaitReason(t, svc, caller, holdWaitReason{"held for a fix", 30000, "assist window"})
	clock.advance(20 * time.Second)
	if end := claim(60); !end.Equal(clock.Now().Add(time.Minute)) {
		t.Fatal("new claim did not move the end", end)
	}
	clock.advance(time.Minute)
	if !o.expire() {
		t.Fatal("claimed hold outlived its estimate")
	}
}

func noticeReadService(t *testing.T, o *holdOwner, clock *holdTestClock) (*service.Service, *statefake.Runs, apicontract.Caller) {
	t.Helper()
	runs := statefake.NewRuns(clock.Now)
	const repo = "origin/team/widget"
	runs.SeedRepository(stateport.Repository{ID: 1, Upstream: "origin", Canonical: repo, Name: "widget"})
	r := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "abcdef01", Repo: repo, Status: stepmodel.RunRunning, CreatedAt: clock.Now()}, HasAdmission: true, Admission: admissioncontract.PreparedView{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldEligible: true, HoldArmed: true}}}}, Origin: model.RunOrigin{RunCause: model.RunCause{Actor: "agent", AssistRequested: true}, WorkflowUID: "workflow", WorkflowName: "workflow"}}
	runs.SeedRun(r)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, Step: "build", NodeID: "node", PodUID: "uid", Generation: 1, HeldSince: clock.Now(), SecondsAfterOpen: 1800, Actionable: true}, PodName: "pod", State: "held"}
	runs.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: h.NodeID, WorkflowUID: r.Origin.NativeUID()}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}})
	c := service.Config{Runs: runs, Catalog: runs, Events: runs, HoldStore: runs,
		Publications: struct{ service.PublicationStore }{}, Promotions: struct{ service.PromotionStore }{},
		Authority: noticeReadAuthority{}, MovingGit: struct{ service.MovingGit }{}, Holds: noticeReadHolds{owner: o, hold: h},
		Git: struct{ service.Git }{}, Source: struct{ service.Source }{}, Exec: struct{ service.Exec }{}, Starter: struct{ service.Starter }{}, Logs: noticeReadLogs{},
		Now: clock.Now, NewID: func() string { return "unused" }, OnError: func(err error) { t.Error(err) }, AfterFunc: func(time.Duration, func()) service.Timer { return noticeReadTimer{} }}
	svc, err := service.New(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return svc, runs, apicontract.Caller{Actor: actor.Actor{Identity: "agent", AuthMethod: "bearer", Fingerprint: "agent"}}
}

type holdWaitReason struct {
	reason      string
	remaining   int64
	clockReason string
}

func assertHoldWaitReason(t *testing.T, svc *service.Service, caller apicontract.Caller, want holdWaitReason) {
	t.Helper()
	list, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: "abcdef01"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := list(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	h := page.Holds[0]
	if h.SecondsAfterOpen != 1800 || h.RemainingMS != want.remaining || h.ClockReason != want.clockReason {
		t.Fatal("configured TTL replaced the live end", h)
	}
	if want.reason == "held for a fix" {
		want.reason = ""
	}
	if h.Reason != want.reason {
		t.Fatal("hold list wait reason differs", h.Reason, want.reason)
	}
}

func assertNoticeCountdown(t *testing.T, h model.LiveHold) {
	t.Helper()
	if h.RemainingMS != 150000 || h.ClockReason != "notice window" {
		t.Fatal("hold list changed remaining notice time", h)
	}
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var wire model.LiveHold
	if err = json.Unmarshal(raw, &wire); err != nil || wire.SecondsAfterOpen != 1800 || wire.RemainingSeconds != 150 {
		t.Fatal("public configured TTL or remaining time disagrees with notice clock", string(raw), err)
	}
}
