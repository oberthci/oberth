package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

type stopFinishCase struct {
	phase                 wf.NodePhase
	nativeStop, tolerated bool
}

func TestAcceptedStopThenSucceededCannotHideCancelledStep(t *testing.T) {
	t.Parallel()
	for _, native := range []bool{false, true} {
		for _, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeSucceeded} {
			t.Run(fmt.Sprintf("native_stop_%t/%s", native, phase), func(t *testing.T) {
				t.Parallel()
				checkAcceptedStopFinish(t, stopFinishCase{phase: phase, nativeStop: native})
			})
		}
	}
}

func TestDeclaredAllowedFailureStillPassesAfterStop(t *testing.T) {
	t.Parallel()
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprintf("native_stop_%t", native), func(t *testing.T) {
			t.Parallel()
			checkAcceptedStopFinish(t, stopFinishCase{phase: wf.NodeFailed, nativeStop: native, tolerated: true})
		})
	}
}

func checkAcceptedStopFinish(t *testing.T, tc stopFinishCase) {
	t.Helper()
	change := "mandatory"
	if tc.tolerated {
		change = ""
	}
	p := conditionalAdmission(t, conditionalEvidenceCase{unarmed: true, change: change})
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	r := requestForProgress()
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	native := &fake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	e := newTestExecutor(t, c)
	binding, err := e.Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode("probe", ".build", wf.NodeRunning, 1)
	n.Name = w.Name + ".build"
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	run, err := s.Run(t.Context(), binding.RunID)
	compositionOK(t, err)
	_, err = s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision})
	compositionOK(t, err)
	if tc.nativeStop {
		compositionOK(t, e.Stop(t.Context(), binding))
		if native.Patches != 1 || native.Object.Spec.Shutdown != wf.ShutdownStrategyStop {
			t.Fatal("Stop was not accepted before native completion")
		}
	}
	w = native.Object
	n.Phase, n.Outputs = tc.phase, &wf.Outputs{ExitCode: new("0")}
	exit := int32(0)
	if tc.phase == wf.NodeFailed {
		n.Outputs.ExitCode, exit = new("143"), 143
		n.Message = "Stopped with strategy 'Stop'"
	}
	w.Status.Phase = wf.WorkflowSucceeded
	n.BoundaryID = w.Name
	w.Status.Nodes[n.ID] = n
	w.Status.Nodes[w.Name] = wf.NodeStatus{ID: w.Name, Name: w.Name, Type: wf.NodeTypeDAG, TemplateName: "pipeline", Phase: wf.NodeSucceeded}
	svc := conditionalService(t, s, s, func(c *service.Config) {
		c.Authority, c.Source = stopFinishAuthority{}, stopFinishSource{}
	})
	calls := 0
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c.Progress = cancelAfterStopEvidence{Store: s, cancel: cancel}
		c.Cache = &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{nativePod(w, n, exit)}}
		c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			calls++
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}}
		if err := newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal("observer failed to finish", err)
		}
	})
	if calls != 1 {
		t.Fatal("terminal acknowledgement count", calls)
	}
	assertStopFinish(t, s, run.ID, tc)
	assertStopPromotion(t, svc, r, tc)
}

type stopFinishAuthority struct{}

func (stopFinishAuthority) Current(ctx context.Context, a actor.Actor) (actor.Actor, error) {
	a.Admin = true
	return a, ctx.Err()
}

func (stopFinishAuthority) KeyPolicy(ctx context.Context, _ actor.Actor) (service.KeyPolicy, error) {
	return service.KeyPolicy{Agent: true}, ctx.Err()
}

type stopFinishSource struct{ conditionalSource }

func (stopFinishSource) DefaultFile(ctx context.Context, _, path string) (gitport.Ref, gitport.File, error) {
	sha := strings.Repeat("b", 40)
	return gitport.Ref{Name: "refs/heads/main", ObjectSHA: sha, CommitSHA: sha}, gitport.File{Path: path, Bytes: []byte("{}")}, ctx.Err()
}

type cancelAfterStopEvidence struct {
	*store.Store
	cancel context.CancelFunc
}

func (s cancelAfterStopEvidence) CompleteEvidence(ctx context.Context, a stateport.Action, c stateport.EvidenceCompletion) error {
	return stopObserverAfterCommit(s.Store.CompleteEvidence(ctx, a, c), s.cancel)
}

func assertStopFinish(t *testing.T, s *store.Store, id string, tc stopFinishCase) {
	t.Helper()
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	steps, err := s.Steps(t.Context(), id)
	compositionOK(t, err)
	counts, err := stepmodel.CountSteps(steps, true)
	compositionOK(t, err)
	_, publication := s.Publication(t.Context(), "publication:"+id)
	assertSucceededNativeEvidence(t, r)
	want, passed, failed := stepmodel.RunPassed, 1, 0
	if tc.phase == wf.NodeFailed {
		passed, failed = 0, 1
		if !tc.tolerated {
			want = stepmodel.RunCancelled
		}
	}
	if r.Status != want || counts.Passed != passed || counts.Failed != failed {
		t.Fatal("finished verdict disagrees with authored failure handling", r.Status, counts, steps)
	}
	if (publication == nil) != (want == stepmodel.RunPassed) {
		t.Fatal("publication eligibility differs", r.Status, publication)
	}
	if tc.nativeStop && tc.phase == wf.NodeFailed && steps[0].FailureClass != stepmodel.FailureCancelled {
		t.Fatal("native Stop lost the step diagnosis", steps)
	}
}

func assertSucceededNativeEvidence(t *testing.T, r stateport.Run) {
	t.Helper()
	if !r.EvidenceComplete || r.NativePhase == nil || *r.NativePhase != stepmodel.NativeSucceeded {
		t.Fatal("observer did not persist complete final evidence", r)
	}
}

func assertStopPromotion(t *testing.T, svc *service.Service, r model.CIRequest, tc stopFinishCase) {
	t.Helper()
	promote, err := svc.PreparePromote(t.Context(), apicontract.Caller{Actor: r.Actor}, apicontract.PromoteArgs{Repo: r.Repo, SHA: *r.CommitSHA})
	if tc.phase == wf.NodeFailed && !tc.tolerated {
		pe := publicerr.Classify(err)
		if promote != nil || pe.Reason() != "Cancelled build has failed steps." || !strings.Contains(pe.Detail, "Next: Run fresh unassisted build.yaml") {
			t.Fatal("cancelled run accepted as promotion evidence", err)
		}
	} else if err != nil || promote == nil {
		t.Fatal("native success racing Stop lost promotion eligibility", err)
	}
}

type unreadableStopObligations struct {
	*store.Store
	cancel context.CancelFunc
	reads  int
}

func (s *unreadableStopObligations) Obligations(context.Context, string) ([]stateport.Obligation, error) {
	s.reads++
	s.cancel()
	return nil, errors.New("cancellation record unavailable")
}

func TestUnreadableCancellationDoesNotPublishNativeSuccess(t *testing.T) {
	t.Parallel()
	p, _, native := fixture(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	r := requestForProgress()
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	binding, err := newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeSucceeded, 1)
	n.Name, n.Outputs = w.Name, &wf.Outputs{ExitCode: new("0")}
	w.Status.Phase, w.Status.Nodes = wf.WorkflowSucceeded, wf.Nodes{n.ID: n}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	unreadable := &unreadableStopObligations{Store: s, cancel: cancel}
	c.Runs = unreadable
	c.Cache = &fake.Cache{WorkflowObject: w}
	reports := 0
	c.Reporter = &reportSpy{FinishedFunc: func(context.Context, string, argojob.Observation) error {
		reports++
		cancel()
		return nil
	}}
	if err = newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	run, err := s.Run(t.Context(), binding.RunID)
	compositionOK(t, err)
	if unreadable.reads != 1 || reports != 0 || run.FinishedAt != nil {
		t.Fatal("unreadable Stop obligation published success", unreadable.reads, reports, run.Status, run.FinishedAt)
	}
}

func TestStopEvidenceProbeKeepsObservationAfterRefusal(t *testing.T) {
	t.Parallel()
	parent, stop := context.WithCancel(t.Context())
	defer stop()
	attempt, cancel := context.WithCancel(parent)
	cancel()
	probe := cancelAfterStopEvidence{Store: compositionStore(t), cancel: stop}
	err := probe.CompleteEvidence(attempt, stateport.Action{}, stateport.EvidenceCompletion{RunID: "stop-probe"})
	if !errors.Is(err, context.Canceled) || parent.Err() != nil {
		t.Fatal("failed stop evidence commit stopped observation", err, parent.Err())
	}
}
