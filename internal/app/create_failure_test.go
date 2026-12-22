package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestPushFailedCreateEndsWithoutRestartOrRetry(t *testing.T) {
	t.Parallel()
	f, s, native := failedCreateFixture(t)
	r := f.gate(t, s)
	out, err := s.Deliver(t.Context(), r)
	landedOK(t, err)
	checkFailedCreateRun(t, f)
	if len(out.Outcomes) != 1 || out.Outcomes[0].State != "failed" || native.Posts != 1 || native.Gets != 0 {
		t.Fatal("create retried or push still accepted", out, native.Posts, native.Gets)
	}
	checkFailedCreateAnswer(t, out)
	// The dependency recovers immediately; replay and startup must not start work.
	native.CreateError = nil
	s.Forget(r.ID)
	out, err = s.Deliver(t.Context(), r)
	landedOK(t, err)
	if out.Outcomes[0].State != "failed" {
		t.Fatal("push replay revived a failed create", out)
	}
	landedOK(t, s.Close(t.Context()))
	restarted, err := app.New(f.d)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, restarted.Close(context.Background())) })
	landedOK(t, restarted.Recover(t.Context()))
	pending, err := f.runs.UnboundRuns(t.Context(), 0, 200)
	landedOK(t, err)
	if len(pending) != 0 || native.Posts != 1 || native.Gets != 0 {
		t.Fatal("failed create remained pending or recovery repeated it", pending, native.Posts, native.Gets)
	}
	next := receive()
	next.ID, next.Source = "next-push", f.source
	next.Updates[0].Request.RunID = "r2"
	next.Updates[0].Request.Ref.ObjectSHA = strings.Repeat("e", 40)
	next.Updates[0].Request.Ref.CommitSHA = strings.Repeat("e", 40)
	_, err = restarted.Gate(t.Context(), next)
	landedOK(t, err)
	out, err = restarted.Deliver(t.Context(), next)
	landedOK(t, err)
	if out.Outcomes[0].State != "started" || native.Posts != 2 || native.Object == nil {
		t.Fatal("the printed next push cannot start work", out, native.Posts)
	}
}

func checkFailedCreateRun(t *testing.T, f *fixture) {
	t.Helper()
	run, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	if run.Status != stepmodel.RunFailed || run.FinishedAt == nil || run.Origin.WorkflowUID != "" || run.DisplayReason != stateport.ReasonCreateRefused || !strings.Contains(run.Detail, "failed calling webhook") {
		t.Fatal("create refusal was not settled at admission", run.RunSummary, run.Detail)
	}
}

func checkFailedCreateAnswer(t *testing.T, out app.PushResult) {
	t.Helper()
	first, _, _ := strings.Cut(out.Lines()[0], "\n")
	if !strings.Contains(first, "Workflow webhook unavailable.") || !strings.Contains(first, "Push a new commit with -o oberth.run=1.") || strings.Contains(strings.Join(out.Lines(), "\n"), "restore the required native object") {
		t.Fatal("push lacks a one-line cause and user action", out.Lines())
	}
	if strings.Contains(strings.Join(out.Lines(), "\n"), "fixture-webhook") {
		t.Fatal("cluster diagnostic escaped the run detail", out.Lines())
	}
}

func TestStartFailedCreateReturnsFailedReceipt(t *testing.T) {
	t.Parallel()
	f, s, native := failedCreateFixture(t)
	out, err := s.StartRun(t.Context(), startRequest("failed-create", request()))
	landedOK(t, err)
	if out.State != "failed" || !strings.Contains(out.Warning, "Push a new commit") || native.Posts != 1 {
		t.Fatal("start caller kept a refused create accepted", out, native.Posts)
	}
	run, err := f.runs.Run(t.Context(), out.ID)
	landedOK(t, err)
	if run.Status != stepmodel.RunFailed {
		t.Fatal("failed receipt differs from durable status", run.Status)
	}
}

func failedCreateFixture(t *testing.T) (*fixture, *app.Submitter, *nativefake.Workflows) {
	t.Helper()
	f := newFixture(t)
	pipeline, err := identityname.Name(identityname.Key{Repository: request().Repository}, identityname.PipelineCI)
	landedOK(t, err)
	f.authority.LoadFunc = func(context.Context, app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
		return admissioncontract.PrepareRequest{IdentityRequest: admissioncontract.IdentityRequest{Namespace: "runs", PipelineAccount: pipeline}}, argoworkflow.Policy{}, nil
	}
	native := &nativefake.Workflows{CreateError: apierrors.NewInternalError(errors.New("failed calling webhook fixture-webhook: no endpoints available"))}
	executor := newTestExecutor(t, argojob.Config{Workflows: native, Runs: f.runs.Store, Progress: f.runs.Store, Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}, Now: landedClock})
	f.d.Native, f.d.Authority = executor, f.authority
	s, err := app.New(f.d)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, s.Close(context.Background())) })
	return f, s, native
}
