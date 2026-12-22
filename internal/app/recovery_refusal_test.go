package app_test

import (
	"context"
	"errors"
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
	for _, cause := range []error{apierrors.NewInternalError(errors.New("webhook has no endpoints")), apierrors.NewServiceUnavailable("API cannot accept creation")} {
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
			if err != nil || row.Status != stepmodel.RunFailed || row.DisplayReason != stateport.ReasonCreateRefused || row.Detail == "" || native.Posts != 1 || native.Gets != 3 {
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
	finds, creates := 0, 0
	f.native.FindFunc = func(context.Context, stateport.Run) (nativebinding.RunBinding, bool, error) {
		finds++
		if finds == 2 && fault == "read_failure" {
			return nativebinding.RunBinding{}, false, errors.New("cannot inspect Workflow")
		}
		return binding(p.View()), finds == 2 && fault == "created", nil
	}
	f.native.CreateFunc = func(context.Context, *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
		creates++
		if fault == "cancelled" {
			cancel()
		}
		b := nativebinding.RunBinding{}
		if fault == "known_uid" {
			b = binding(p.View())
		}
		return b, errors.New("create reply unavailable")
	}
	if fault == "write_failure" {
		f.runs.BeforeFail = func(context.Context, string) error { return errors.New("cannot save refusal") }
	}
	err := f.new(t).Recover(ctx)
	if (err == nil) != (fault == "created") {
		t.Fatal("unresolved recovery failure disappeared", err)
	}
	r, err := f.runs.Run(t.Context(), "r1")
	if err != nil || r.Status == stepmodel.RunFailed || (r.Origin.WorkflowUID != "") != (fault == "created") || creates != 1 {
		t.Fatal("uncertain create was failed or retried", r.RunSummary, err, creates)
	}
	wantFinds := 2
	if fault == "cancelled" || fault == "known_uid" {
		wantFinds = 1
	}
	if finds != wantFinds {
		t.Fatal("unexpected recovery read count", finds, wantFinds)
	}
}
