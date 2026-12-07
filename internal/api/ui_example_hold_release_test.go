package api_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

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
	store := statefake.WithMoving(statefake.NewRuns(testNow))
	store.SeedRepository(stateport.Repository{ID: 1, Upstream: "origin", Name: "web", Canonical: "origin/team/web"})
	store.SeedRun(stateport.Run{RepositoryID: 1, HasAdmission: true,
		RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/web", Ref: "refs/heads/release", Status: stepmodel.RunRunning, CreatedAt: testNow()},
		Origin:     model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, WorkflowName: "workflow", WorkflowUID: "workflow-uid"},
		Admission:  admissioncontract.PreparedView{Plan: admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: path, Name: "release-cli", HoldEligible: true, HoldArmed: true}}}}})
	step := stepmodel.RunStep{Path: path, Name: "release-cli", Status: stepmodel.StepRunning,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"},
		Attempts:   []stepmodel.StepAttempt{{NodeID: "node", PodName: "pod", Status: stepmodel.StepRunning}}}
	store.SeedSteps(id, []stepmodel.RunStep{step})
	hold := model.LiveHold{HeldNotice: model.HeldNotice{RunID: id, Step: path, NodeID: "node", PodUID: "pod-uid", Generation: 1, HeldSince: testNow(), TTLSeconds: 1200}, PodName: "pod", State: "held", Actionable: true, RemainingMS: 600000}
	bindings := exampleRunService(t, store, func(c *service.Config) {
		// Native completion can precede the cached helper observation after release.
		c.Holds = contracttest.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			return []model.LiveHold{hold}, nil
		}}
	}).Bindings()
	f := setup(t, func(c *api.Config, b *apicontract.Bindings) {
		c.Runtime.Now = testNow
		c.Auth = exampleAuth{Authenticator: c.Auth, token: os.Getenv("OBERTH_UI_TOKEN")}
		b.RunGet = bindings.RunGet
		b.RepoList.Handler = &fake.Handler[apicontract.RepoListArgs, apicontract.RepoPage]{Value: apicontract.RepoPage{Repositories: []apicontract.Repository{{Repo: "origin/team/web"}}}}
		b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Run: func(ctx context.Context) (apicontract.HoldPage, error) {
			steps, err := store.Steps(ctx, id)
			rows := []model.LiveHold{}
			if steps[0].Status == stepmodel.StepRunning {
				rows = append(rows, hold)
			}
			return apicontract.HoldPage{Holds: rows}, err
		}}
		b.RunHoldAbandon.Handler = &fake.Handler[apicontract.RunHoldAbandonArgs, apicontract.Receipt]{Run: func(context.Context) (apicontract.Receipt, error) {
			released := step.Clone()
			released.Status, released.Attempts[0].Status = stepmodel.StepFailed, stepmodel.StepFailed
			store.SeedSteps(id, []stepmodel.RunStep{released})
			return apicontract.Receipt{ID: id}, nil
		}}
		b.EventsWait.Handler = apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult](func(_ context.Context, _ apicontract.Caller, _ apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
			return func(ctx context.Context) (apicontract.EventResult, error) {
				<-ctx.Done()
				return apicontract.EventResult{}, ctx.Err()
			}, nil
		})
	})
	return f.server.Handler()
}
