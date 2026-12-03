package app_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	servicecontract "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"k8s.io/apimachinery/pkg/types"
)

func TestRerunPreservesAssistMode(t *testing.T) {
	for _, resumed := range []bool{false, true} {
		for _, explicit := range []bool{false, true} {
			for _, enabled := range []bool{false, true} {
				for _, option := range []*bool{nil, new(true)} {
					t.Run(fmt.Sprintf("resumed=%t/explicit=%t/default=%t/option=%v", resumed, explicit, enabled, option != nil), func(t *testing.T) {
						checkRerunAssistMode(t, rerunAssistCase{resumed, explicit, enabled, option})
					})
				}
			}
		}
	}
}

type rerunAssistCase struct {
	resumed, explicit, enabled bool
	option                     *bool
}

func checkRerunAssistMode(t *testing.T, c rerunAssistCase) {
	t.Helper()
	f, old := rerunAssistFixture(t, c.explicit)
	if c.resumed {
		n := &rerunResumeNative{resumeNativeStub{Native: f.native, runs: f.runs}}
		f.d.Native = n
		s, err := app.New(f.d)
		landedOK(t, err)
		t.Cleanup(func() { landedOK(t, s.Close(context.Background())) })
		out, err := s.ResumeRun(t.Context(), service.ResumeRequest{Run: old, Actor: request().Actor, ID: "resume", Commit: *old.CommitSHA})
		landedOK(t, err)
		if !n.applied {
			t.Fatal("resume did not dispatch")
		}
		old = finishAssistRun(t, f, out.Run, stepmodel.RunPassed)
	}
	f.d.AssistDefault = c.enabled
	wiring := f.new(t)
	ports := newServicePorts(t, f.runs, wiring)
	ports.Git = servicecontract.GitFuncs{ResolveRefFunc: func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{Name: old.Ref, ObjectSHA: old.ObjectSHA, CommitSHA: *old.CommitSHA}, nil
	}}
	svc, err := service.New(t.Context(), ports)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, svc.Shutdown(context.Background())) })
	call, err := svc.PrepareRunRerun(t.Context(), movingCaller(), apicontract.RunRerunArgs{ID: old.ID, Assist: c.option})
	landedOK(t, err)
	out, err := call(t.Context())
	landedOK(t, err)
	run, err := f.runs.Run(t.Context(), out.ID)
	landedOK(t, err)
	if !run.Origin.AssistRequested || run.Origin.AssistDefault != !c.explicit || run.Origin.HasAssistance() || run.Origin.RerunOf != old.ID {
		t.Error("rerun changed assist mode or retained intervention", run.Origin)
	}
	ttl := "180"
	if c.explicit {
		ttl = "1200"
	}
	assertRerunAssistActors(t, svc, run, c.explicit)
	assertHoldTTL(t, run, ttl)
}

func rerunAssistFixture(t *testing.T, explicit bool) (*fixture, stateport.Run) {
	t.Helper()
	f := newFixture(t)
	useNativeAssist(t, f, true)
	f.d.AssistDefault = true
	f.d.Preparation.HoldTTL = 1200 * time.Second
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, err := resolveStart(ctx, q)
		r.RunID = "aaaaaaaa000000000000000000000001"
		if q.Request.ReceiveID == "resume" {
			r.RunID = "aaaaaaaa000000000000000000000002"
		} else if q.RerunOf != "" {
			r.RunID = "aaaaaaaa000000000000000000000003"
		}
		if err == nil && q.RerunOf != "" {
			old, readErr := f.runs.Run(ctx, q.RerunOf)
			r.Original, err = &old, readErr
		}
		return r, err
	}}
	q := startRequest("original", request())
	if explicit {
		q.Request.Assist = new(true)
	}
	_, err := f.new(t).StartRun(t.Context(), q)
	landedOK(t, err)
	return f, finishAssistRun(t, f, "aaaaaaaa000000000000000000000001", stepmodel.RunFailed)
}

func assertRerunAssistActors(t *testing.T, svc *service.Service, run stateport.Run, explicit bool) {
	t.Helper()
	for _, who := range []actor.Actor{request().Actor, {Identity: "other", AuthMethod: "key", Fingerprint: "other"}, {Identity: "owner", AuthMethod: "key", Fingerprint: "owner", Admin: true}} {
		call, err := svc.PrepareRunHoldExec(t.Context(), apicontract.Caller{Actor: who}, apicontract.RunHoldExecArgs{ID: run.ID, Argv: []string{"true"}})
		if who.Identity == "other" && !explicit {
			if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden || call != nil {
				t.Error("default rerun allowed another hold actor", err)
			}
		} else if err != nil || call == nil {
			t.Error("rerun refused an authorized hold actor", who.Identity, err)
		}
	}
}

func finishAssistRun(t *testing.T, f *fixture, id string, status stepmodel.RunStatus) stateport.Run {
	t.Helper()
	r, err := f.runs.Run(t.Context(), id)
	landedOK(t, err)
	landedOK(t, f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: id, Revision: r.Revision, Status: status}))
	r, err = f.runs.Run(t.Context(), id)
	landedOK(t, err)
	return r
}

// Keep the real acceptance path while the native dispatch is local to this test.
type rerunResumeNative struct{ resumeNativeStub }

func (n *rerunResumeNative) PrepareResume(ctx context.Context, old stateport.Run, id, commit string) (nativebinding.ResumePlan, error) {
	plan, err := n.resumeNativeStub.PrepareResume(ctx, old, id, commit)
	plan.UID = types.UID(old.Origin.NativeUID())
	return plan, err
}

func (n *rerunResumeNative) ApplyResume(ctx context.Context, id string) error {
	r, err := n.runs.Run(ctx, id)
	if err != nil {
		return err
	}
	if !r.Origin.Assisted || !r.Origin.Resumed() {
		panic("retry reached before Assisted insert")
	}
	n.applied = true
	return nil
}
