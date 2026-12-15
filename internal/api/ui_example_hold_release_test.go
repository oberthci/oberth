package api_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func holdReleaseExample(t *testing.T) http.Handler {
	id, path := strings.Repeat("e", 32), "[0].release-cli"
	sibling := os.Getenv("OBERTH_UI_HOLD_PHASE") == "sibling"
	var released atomic.Bool
	store := statefake.WithMoving(statefake.NewRuns(testNow))
	store.SeedRepository(stateport.Repository{ID: 1, Upstream: "origin", Name: "web", Canonical: "origin/team/web"})
	store.SeedRun(stateport.Run{RepositoryID: 1, HasAdmission: true,
		RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/web", Ref: "refs/heads/release", Status: stepmodel.RunRunning, CommitSHA: new(strings.Repeat("a", 40)), CreatedAt: testNow()},
		Origin:     model.RunOrigin{RunCause: model.RunCause{AssistRequested: true, Trigger: model.TriggerBranch}, WorkflowName: "workflow", WorkflowUID: "workflow-uid"},
		Admission:  admissioncontract.PreparedView{Plan: admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: path, Name: "release-cli", HoldEligible: true, HoldArmed: true}}}}})
	step := stepmodel.RunStep{Path: path, Name: "release-cli", Status: stepmodel.StepRunning,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"},
		Attempts:   []stepmodel.StepAttempt{{NodeID: "node", PodName: "pod", Status: stepmodel.StepRunning}}}
	steps := []stepmodel.RunStep{step}
	if sibling {
		other := step.Clone()
		other.Path, other.Name = "[1].still-held", "still-held"
		other.Attempts[0].NodeID, other.Attempts[0].PodName = "other", "other-pod"
		steps = append(steps, other)
	}
	store.SeedSteps(id, steps)
	hold := model.LiveHold{HeldNotice: model.HeldNotice{RunID: id, Step: path, NodeID: "node", PodUID: "pod-uid", Generation: 1, HeldSince: testNow(), SecondsAfterOpen: 1200}, PodName: "pod", State: "held", Actionable: true, RemainingMS: 600000}
	if os.Getenv("OBERTH_UI_HOLD_PHASE") == "notice" {
		hold.SecondsAfterOpen, hold.RemainingMS = 0, 300000
	}
	r, err := store.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	intent := stateport.HoldAction{RunID: id, Step: path, NodeID: hold.NodeID, PodUID: hold.PodUID, Revision: r.Revision, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: r.Origin.NativeUID(), Generation: hold.Generation}}
	if os.Getenv("OBERTH_UI_HOLD_PHASE") != "notice" {
		if err := store.Assist(t.Context(), stateport.Action{Actor: "reader"}, intent); err != nil {
			t.Fatal(err)
		}
	}
	svc := exampleRunService(t, store, func(c *service.Config) {
		c.Source = holdReleaseSource{}
		c.Authority = contracttest.AuthorityFuncs{CurrentFunc: func(_ context.Context, a actor.Actor) (actor.Actor, error) { return a, nil }, KeyPolicyFunc: func(context.Context, actor.Actor) (service.KeyPolicy, error) { return service.KeyPolicy{}, nil }}
		// Native completion can precede the cached helper observation after release.
		c.Holds = contracttest.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			rows := []model.LiveHold{hold}
			if sibling {
				other := hold
				other.Step, other.NodeID, other.PodUID, other.PodName = "[1].still-held", "other", "other-pod-uid", "other-pod"
				if released.Load() {
					rows[0].AvailabilityUnknown, rows[0].Generation = true, 0
				}
				rows = append(rows, other)
			}
			return rows, nil
		}, AbandonFunc: func(ctx context.Context, r stateport.Run, _ model.LiveHold) error {
			switch os.Getenv("OBERTH_UI_HOLD_PHASE") {
			case "sibling":
				released.Store(true)
			case "linger": // Cycle closes before the helper exits.
			case "terminal": // Run completes before the cached step and helper update.
				current, err := store.Run(ctx, r.ID)
				if err != nil {
					return err
				}
				current.Status = stepmodel.RunFailed
				store.SeedRun(current)
			default:
				released := step.Clone()
				released.Status, released.Attempts[0].Status = stepmodel.StepFailed, stepmodel.StepFailed
				store.SeedSteps(id, []stepmodel.RunStep{released})
			}
			return nil
		}}
	})
	bindings := svc.Bindings()
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = testNow
		c.Auth = exampleAuth{Authenticator: c.Auth, token: os.Getenv("OBERTH_UI_TOKEN")}
		b.RunGet = bindings.RunGet
		b.RunList = bindings.RunList
		c.Views.Counts = svc.Views().Counts
		b.RepoList.Handler = &fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]{Value: apicontract.RepoPage{Repositories: []apicontract.Repository{{Repo: "origin/team/web"}}}}
		b.RunHoldList = bindings.RunHoldList
		b.RunHoldAbandon = bindings.RunHoldAbandon
		b.RunHoldExec = bindings.RunHoldExec
		b.RunResume = bindings.RunResume
		b.EventsWait.Handler = apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult](func(_ context.Context, _ apicontract.Caller, _ apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
			return func(ctx context.Context) (apicontract.EventResult, error) {
				<-ctx.Done()
				return apicontract.EventResult{}, ctx.Err()
			}, nil
		})
	})
	return f.server.Handler()
}

type holdReleaseSource struct{ service.Source }

func (holdReleaseSource) DefaultBranch(context.Context, string) (string, error) {
	return "refs/heads/main", nil
}
