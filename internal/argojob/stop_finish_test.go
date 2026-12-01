package argojob_test

import (
	"context"
	"errors"
	"strings"
	"testing"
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

func TestAcceptedStopThenSucceededCannotHideCancelledStep(t *testing.T) {
	t.Parallel()
	for _, phase := range []wf.NodePhase{wf.NodeFailed, wf.NodeSucceeded} {
		t.Run(string(phase), func(t *testing.T) {
			p := conditionalAdmission(t, conditionalEvidenceCase{unarmed: true})
			s := compositionStore(t)
			registerCompositionRepository(t, s, p.View().Repository)
			r := requestForProgress()
			_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
			compositionOK(t, err)
			native := &fake.Workflows{}
			c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
			e := argojob.New(c)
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
			compositionOK(t, e.Stop(t.Context(), binding))
			if native.Patches != 1 || native.Object.Spec.Shutdown != wf.ShutdownStrategyStop {
				t.Fatal("Stop was not accepted before native completion")
			}
			w = native.Object
			n.Phase, n.Outputs = phase, &wf.Outputs{ExitCode: new("0")}
			exit := int32(0)
			if phase == wf.NodeFailed {
				n.Outputs.ExitCode, exit = new("143"), 143
				n.Message = "Stopped with strategy 'Stop'"
			}
			w.Status.Phase = wf.WorkflowSucceeded
			w.Status.Nodes[n.ID] = n
			w.Status.Nodes[w.Name] = wf.NodeStatus{ID: w.Name, Name: w.Name, Type: wf.NodeTypeDAG, Phase: wf.NodeSucceeded}
			svc := conditionalService(t, s, s, func(c *service.Config) {
				c.Authority, c.Source = stopFinishAuthority{}, stopFinishSource{}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			c.Progress = cancelAfterStopEvidence{Store: s, cancel: cancel}
			c.Cache = &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{nativePod(w, n, exit)}}
			calls := 0
			c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
				calls++
				return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
			}}
			if err := argojob.New(c).Run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatal("observer failed to finish", err)
			}
			if calls != 1 {
				t.Fatal("terminal acknowledgement count", calls)
			}
			assertStopFinish(t, s, run.ID, phase)
			assertStopPromotion(t, svc, r, phase)
		})
	}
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
	err := s.Store.CompleteEvidence(ctx, a, c)
	s.cancel()
	return err
}

func assertStopFinish(t *testing.T, s *store.Store, id string, phase wf.NodePhase) {
	t.Helper()
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	steps, err := s.Steps(t.Context(), id)
	compositionOK(t, err)
	counts, err := stepmodel.CountSteps(steps, true)
	compositionOK(t, err)
	_, publication := s.Publication(t.Context(), "publication:"+id)
	assertSucceededNativeEvidence(t, r)
	if phase == wf.NodeFailed {
		if r.Status != stepmodel.RunCancelled || counts.Failed != 1 || counts.Passed != 0 || steps[0].FailureClass != stepmodel.FailureCancelled || publication == nil {
			t.Fatal("cancelled step became passing publication evidence", r.Status, counts, steps, publication)
		}
	} else if r.Status != stepmodel.RunPassed || counts.Passed != 1 || counts.Failed != 0 || publication != nil {
		t.Fatal("native success racing Stop lost passing evidence", r.Status, counts, publication)
	}
}

func assertSucceededNativeEvidence(t *testing.T, r stateport.Run) {
	t.Helper()
	if !r.EvidenceComplete || r.NativePhase == nil || *r.NativePhase != stepmodel.NativeSucceeded {
		t.Fatal("observer did not persist complete final evidence", r)
	}
}

func assertStopPromotion(t *testing.T, svc *service.Service, r model.CIRequest, phase wf.NodePhase) {
	t.Helper()
	promote, err := svc.PreparePromote(t.Context(), apicontract.Caller{Actor: r.Actor}, apicontract.PromoteArgs{Repo: r.Repo, SHA: *r.CommitSHA})
	if phase == wf.NodeFailed {
		if promote != nil || publicerr.Classify(err).Reason() != "The exact source lacks passing unassisted branch evidence." {
			t.Fatal("cancelled run accepted as promotion evidence", err)
		}
	} else if err != nil || promote == nil {
		t.Fatal("native success racing Stop lost promotion eligibility", err)
	}
}
