package app_test

import (
	"context"
	"errors"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestRecoveryNativeCreateRefusalAllowsNewSubmissions(t *testing.T) {
	for _, cause := range []error{apierrors.NewInternalError(errors.New("failed calling webhook fixture-webhook: no endpoints available")), apierrors.NewServiceUnavailable("API cannot accept creation")} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := newFixture(t)
			p := mustAdmit(t, f.new(t), f)
			accepted(t, f, p)
			native := &nativefake.Workflows{CreateError: cause}
			e := argojob.New(argojob.Config{Runs: f.runs.Store, Workflows: native})
			t.Cleanup(e.Shutdown)
			f.native = fake.Native{Hook: f.native.Hook, CreateFunc: e.Create, FindFunc: e.Find, StopFunc: e.Stop, TerminateFunc: e.Terminate, BindFunc: func(context.Context, nativebinding.RunBinding) error { return nil }}
			f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
				r, err := resolveStart(ctx, q)
				r.RunID = "after-startup"
				return r, err
			}}
			s := f.new(t)
			if err := s.Recover(t.Context()); err != nil {
				t.Fatal("refused create blocked startup", err)
			}
			row, err := f.runs.Run(t.Context(), "r1")
			if err != nil || row.Status != stepmodel.RunFailed || row.DisplayReason != stateport.ReasonCreateRefused || row.Detail != cause.Error() || native.Posts != 1 || native.Gets != 1 {
				t.Fatal("recovery lost refusal or retried creation", row.RunSummary, err, native.Posts, native.Gets)
			}
			native.CreateError = nil
			r := request()
			r.RunID = "after-startup"
			if out, err := s.StartRun(t.Context(), startRequest("after-startup", r)); err != nil || out.State != "started" || native.Posts != 2 {
				t.Fatal("startup could not accept new work", out, err, native.Posts)
			}
		})
	}
}

func TestRecoveryCreateUncertaintyNeverInventsAbsence(t *testing.T) {
	for _, fault := range []string{"created", "read_failure", "write_failure", "cancelled", "known_uid"} {
		t.Run(fault, func(t *testing.T) { checkRecoveryUncertainty(t, fault) })
	}
}

func checkRecoveryUncertainty(t *testing.T, fault string) {
	t.Helper()
	f := newFixture(t)
	p := mustAdmit(t, f.new(t), f)
	accepted(t, f, p)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := configureRecoveryUncertainty(t, f, cancel, fault)
	err := f.new(t).Recover(ctx)
	if (err == nil) != (fault == "created") {
		t.Fatal("unresolved recovery failure disappeared", err)
	}
	r, err := f.runs.Run(t.Context(), "r1")
	if err != nil || r.Status == stepmodel.RunFailed || (r.Origin.WorkflowUID != "") != (fault == "created") || calls.creates != 1 {
		t.Fatal("uncertain create was failed or retried", r.RunSummary, err, calls.creates)
	}
	wantFinds := 1 // Only the native owner decides whether a create needs readback.
	if calls.finds != wantFinds {
		t.Fatal("unexpected recovery read count", calls.finds, wantFinds)
	}
}

type recoveryCalls struct{ finds, creates int }

func configureRecoveryUncertainty(t *testing.T, f *fixture, cancel context.CancelFunc, fault string) *recoveryCalls {
	calls := &recoveryCalls{}

	native := &nativefake.Workflows{CreateError: apierrors.NewTimeoutError("create reply unavailable", 0)}
	if fault == "created" {
		native.BeforeCreate = func(w *wf.Workflow) { native.Object = w.DeepCopy(); native.Object.UID = "workflow-uid" }
	}
	if fault == "read_failure" {
		native.GetError = errors.New("cannot inspect Workflow")
	}
	if fault == "cancelled" {
		native.BeforeCreate = func(*wf.Workflow) { cancel() }
	}
	if fault == "write_failure" {
		native.CreateError = apierrors.NewServiceUnavailable("cannot accept creation")
		f.runs.BeforeFail = func(context.Context, string) error { return errors.New("cannot save refusal") }
	}
	if fault == "known_uid" {
		native.CreateError = nil
		f.runs.BeforeBind = func(context.Context, stateport.Action, nativebinding.RunBinding) error {
			return permanentCreate("binding refused")
		}
	}
	executor := newTestExecutor(t, argojob.Config{Runs: f.runs, Workflows: native})
	f.native.FindFunc = func(context.Context, stateport.Run) (nativebinding.RunBinding, bool, error) {
		calls.finds++
		return nativebinding.RunBinding{}, false, nil
	}
	f.native.CreateFunc = func(ctx context.Context, p *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
		calls.creates++
		b, err := executor.Create(ctx, p)
		wantReads := 1
		if fault == "cancelled" || fault == "write_failure" || fault == "known_uid" {
			wantReads = 0
		}
		if native.Posts != 1 || native.Gets != wantReads {
			t.Error("wrong native disposition reads", native.Posts, native.Gets, wantReads)
		}
		return b, err
	}
	return calls
}
