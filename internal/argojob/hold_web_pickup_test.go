package argojob

import (
	"context"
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

func TestWebHoldReadExpiresAfterNoticeWindow(t *testing.T) {
	for _, passive := range []bool{true, false} {
		t.Run(map[bool]string{true: "web", false: "agent"}[passive], func(t *testing.T) {
			checkWebHoldReadExpiry(t, passive)
		})
	}
}

func checkWebHoldReadExpiry(t *testing.T, passive bool) {
	t.Helper()
	o, clock := noticeOwner(t, 1800, 300)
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
	r, err := runs.Run(t.Context(), "abcdef01")
	if err != nil || r.Origin.Assisted != !passive {
		t.Error("read changed assistance", r.Assistance, err)
	}
	clock.advance(149 * time.Second)
	if o.expire() {
		t.Fatal("hold ended before notice window")
	}
	clock.advance(time.Second)
	if o.expire() != passive {
		t.Fatal("web read extended notice or agent failed to pick up", o.timeLeft())
	}
	if passive && (o.outcome != "expired" || o.authoredExit() != 7 || len(r.Assistance.Cycles) != 0) {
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

func (h noticeReadHolds) List(context.Context, stateport.Run) ([]model.LiveHold, error) {
	return []model.LiveHold{h.hold}, nil
}
func (h noticeReadHolds) Pickup(ctx context.Context, _ stateport.Run, _ model.LiveHold) error {
	_, f, _, _ := h.owner.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "agent-list", Op: "pickup"})
	if f.Type != "held" {
		return notHeld(nil)
	}
	return nil
}

type noticeReadTimer struct{}

func (noticeReadTimer) Stop() bool { return true }

func noticeReadService(t *testing.T, o *holdOwner, clock *holdTestClock) (*service.Service, *statefake.Runs, apicontract.Caller) {
	t.Helper()
	runs := statefake.NewRuns(clock.Now)
	const repo = "origin/team/widget"
	runs.SeedRepository(stateport.Repository{ID: 1, Upstream: "origin", Canonical: repo, Name: "widget"})
	r := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "abcdef01", Repo: repo, Status: stepmodel.RunRunning, CreatedAt: clock.Now()}, HasAdmission: true, Admission: admissioncontract.PreparedView{Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldEligible: true, HoldArmed: true}}}}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, WorkflowUID: "workflow", WorkflowName: "workflow"}}
	runs.SeedRun(r)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, Step: "build", NodeID: "node", PodUID: "uid", Generation: 1, HeldSince: clock.Now(), TTLSeconds: 1800}, PodName: "pod", State: "held"}
	runs.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: h.NodeID, WorkflowUID: r.Origin.NativeUID()}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}})
	c := service.Config{Runs: runs, Catalog: runs, Events: runs, HoldStore: runs,
		Publications: struct{ service.PublicationStore }{}, Promotions: struct{ service.PromotionStore }{},
		Authority: noticeReadAuthority{}, MovingGit: struct{ service.MovingGit }{}, Holds: noticeReadHolds{owner: o, hold: h},
		Git: struct{ service.Git }{}, Source: struct{ service.Source }{}, Exec: struct{ service.Exec }{}, Starter: struct{ service.Starter }{}, Logs: struct{ service.Logs }{},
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
