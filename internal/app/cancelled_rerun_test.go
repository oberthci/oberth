package app_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	appfake "github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	servicecontract "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCancelledRunRerunAndStatsNeedNoPredecessorNative(t *testing.T) {
	f := newFixture(t)
	f.d.Resolver = appfake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, err := resolveStart(ctx, q)
		r.RunID = "aaaaaaaa000000000000000000000001"
		if q.RerunOf != "" {
			old, loadErr := f.runs.Run(ctx, q.RerunOf)
			r.Original = &old
			r.RunID = "aaaaaaaa000000000000000000000002"
			err = loadErr
		}
		return r, err
	}}
	old, err := f.new(t).StartRun(t.Context(), startRequest("original", request()))
	landedOK(t, err)
	previous := finishAssistRun(t, f, old.ID, stepmodel.RunCancelled)
	f.native.FindFunc = func(ctx context.Context, r stateport.Run) (nativebinding.RunBinding, bool, error) {
		if r.ID == old.ID {
			t.Fatal("reader or rerun inspected the collected predecessor Workflow")
		}
		return binding(r.Admission), true, ctx.Err()
	}

	wiring := f.new(t)
	ports := newServicePorts(t, f.runs, wiring)
	ports.HoldStore = f.runs.Store
	ports.Git = servicecontract.GitFuncs{ResolveRefFunc: func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{Name: previous.Ref, ObjectSHA: previous.ObjectSHA, CommitSHA: *previous.CommitSHA}, nil
	}}
	svc, err := service.New(t.Context(), ports)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, svc.Shutdown(context.Background())) })
	assertCancelledStatsNeedNoNative(t, svc, old.ID)
	call, err := svc.PrepareRunRerun(t.Context(), movingCaller(), apicontract.RunRerunArgs{ID: old.ID})
	landedOK(t, err)
	out, err := call(t.Context())
	landedOK(t, err)
	current, err := f.runs.Run(t.Context(), out.ID)
	landedOK(t, err)
	if current.ID == previous.ID || current.Origin.RerunOf != previous.ID || current.Origin.WorkflowName == previous.Origin.WorkflowName || current.Origin.NativeUID() == previous.Origin.NativeUID() {
		t.Fatal("rerun reused the cancelled workspace", current.Origin, previous.Origin)
	}
	after, err := f.runs.Run(t.Context(), old.ID)
	landedOK(t, err)
	if after.Status != stepmodel.RunCancelled {
		t.Fatal("missing native source changed the saved verdict", after.Status)
	}
}

func assertCancelledStatsNeedNoNative(t *testing.T, svc *service.Service, id string) {
	t.Helper()
	stats, err := svc.PrepareRunHoldStats(t.Context(), movingCaller(), apicontract.RunHoldStatsArgs{})
	landedOK(t, err)
	_, err = stats(t.Context())
	landedOK(t, err)
}
