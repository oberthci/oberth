package argojob_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

func TestReviewMissingCurrentNodeMustExclude(t *testing.T) {
	for _, offloaded := range []bool{false, true} {
		w := nativeWorkflow()
		w.Status.Phase = wf.WorkflowSucceeded
		w.Status.Nodes = wf.Nodes{}
		if offloaded {
			w.Status.OffloadNodeStatusVersion = "unknown"
		}
		plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}}}
		old := stateport.Node{NodeID: "build", Path: "build", Attempt: 1, Status: stepmodel.StepPassed, PodName: "old", PodUID: "old", PodContinuity: true, Exit: new(0)}
		out := project(t, argojob.Projection{RunID: "run", Workflow: w, Plan: plan, PreviousNodes: []stateport.Node{old}})
		if stateport.ArmedStepExclusion(plan, out.Nodes).Reason == "" {
			t.Fatalf("missing current proof retained as ordinary evidence; offloaded=%v", offloaded)
		}
	}
}

func TestReviewRetainedProofThroughRealFinish(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"complete", "missing", "offloaded", "offloaded-unreadable", "offloaded-replaced"} {
		for _, unarmed := range []bool{false, true} {
			name := mode + map[bool]string{false: "/armed", true: "/unarmed"}[unarmed]
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newRetainedProofFixture(t, unarmed)
				f.seed(t, unarmed)
				f.finalInputs(t, mode)
				f.finish(t, unarmed, mode)
			})
		}
	}
}

type retainedProofFixture struct {
	config   argojob.Config
	workflow *wf.Workflow
	pods     []*core.Pod
	store    *store.Store
	id       string
}

func newRetainedProofFixture(t *testing.T, unarmed bool) *retainedProofFixture {
	t.Helper()
	tc := conditionalEvidenceCase{capture: "restart-container", continuity: "proven", unarmed: unarmed}
	p := conditionalAdmission(t, tc)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(!unarmed)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = argojob.New(c).Create(t.Context(), p)
	compositionOK(t, err)
	pods := tc.nativeFixture(t, s, &c, native.Object)
	return &retainedProofFixture{config: c, workflow: native.Object, pods: pods, store: s, id: p.View().RunID}
}

func (f *retainedProofFixture) seed(t *testing.T, unarmed bool) {
	t.Helper()
	f.workflow.Status.Phase = wf.WorkflowRunning
	r, err := f.store.Run(t.Context(), f.id)
	compositionOK(t, err)
	receipts, err := f.config.Infrastructure.Deliveries(t.Context(), f.id)
	compositionOK(t, err)
	observed := project(t, argojob.Projection{RunID: f.id, Plan: r.Admission.Plan, Workflow: f.workflow, Pods: f.pods, Infrastructure: receipts})
	if len(observed.Nodes) != 1 || (!unarmed && !observed.Nodes[0].PodContinuity) {
		t.Fatal("initial real source proof not present", observed.Nodes)
	}
	seq, err := f.store.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: f.id, Nodes: len(observed.Nodes)})
	compositionOK(t, err)
	compositionOK(t, f.store.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: f.id, Sequence: seq, Nodes: observed.Nodes}))
}

func (f *retainedProofFixture) recordReplacement(ctx context.Context, t *testing.T) {
	t.Helper()
	receipts, err := f.config.Infrastructure.Deliveries(ctx, f.id)
	compositionOK(t, err)
	if len(receipts) != 1 {
		t.Fatal("fixture lost its sole original source receipt", receipts)
	}
	replacement := receipts[0]
	replacement.PodUID = "unobserved-replacement-pod"
	compositionOK(t, f.config.Infrastructure.(*runlog.Store).RecordInfrastructure(ctx, replacement))
}

func (f *retainedProofFixture) finalInputs(t *testing.T, mode string) {
	t.Helper()
	f.workflow.Status.Phase = wf.WorkflowSucceeded
	if mode != "complete" {
		f.workflow.Status.Nodes = wf.Nodes{}
		f.pods = nil
	}
	if mode != "complete" && mode != "missing" {
		f.workflow.Status.OffloadNodeStatusVersion = "unknown"
	}
	if mode == "offloaded-replaced" {
		f.recordReplacement(t.Context(), t)
	}
	if mode == "offloaded-unreadable" {
		f.config.Infrastructure = unreadableDeliveries{f.config.Infrastructure.(*runlog.Store)}
	}
	f.config.Cache = &nativefake.Cache{WorkflowObject: f.workflow, PodObjects: f.pods}
}

func (f *retainedProofFixture) finish(t *testing.T, unarmed bool, mode string) {
	t.Helper()
	svc := conditionalService(t, f.store, f.store)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	calls := 0
	f.config.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		defer cancel()
		calls++
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	err := argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("finish calls", calls)
	}
	assertRetainedProofFinish(t, f.store, f.id, !unarmed && mode != "complete")
}

func assertRetainedProofFinish(t *testing.T, s *store.Store, id string, excluded bool) {
	t.Helper()
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	ci := s.ProjectCI(t.Context(), stateport.Action{}, id)
	_, publication := s.Publication(t.Context(), "publication:"+id)
	if excluded && (ci == nil || publication == nil) {
		t.Fatal("missing current proof became real CI/publication evidence", ci, publication)
	}
	if !excluded && (ci != nil || publication != nil) {
		t.Fatal("complete current proof lost ordinary evidence", ci, publication)
	}
	if r.Status != stepmodel.RunPassed || r.Origin.HasAssistance() != excluded || r.Origin.Assisted || r.Assistance.Count != 0 {
		t.Fatal("current proof lost its evidence exclusion without intervention", r.Status, r.Origin, r.Assistance.Count)
	}
}

func TestReviewFrozenFinishDoesNotReuseProof(t *testing.T) {
	f := newRetainedProofFixture(t, false)
	f.seed(t, false)
	f.finalInputs(t, "complete")
	svc := conditionalService(t, f.store, f.store)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	calls := 0
	f.config.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		calls++
		if calls == 1 {
			if len(o.Nodes) != 1 || !o.Nodes[0].PodContinuity {
				t.Fatal("first finish did not have real current proof", o.Nodes)
			}
			f.recordReplacement(ctx, t)
			f.workflow.Status.Nodes = wf.Nodes{}
			f.config.Cache.(*nativefake.Cache).PodObjects = nil
			return errors.New("terminal write refused")
		}
		defer cancel()
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	err := argojob.New(f.config).Run(ctx)
	if !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatal("frozen finish retry differs", err, calls)
	}
	assertRetainedProofFinish(t, f.store, f.id, true)
}

func TestReviewCurrentReceiptsAtFinish(t *testing.T) {
	for _, mode := range []string{"replacement", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			f := newRetainedProofFixture(t, false)
			f.seed(t, false)
			f.finalInputs(t, "complete")
			reader := &finishReceiptReader{Store: f.config.Infrastructure.(*runlog.Store)}
			change := func() { f.recordReplacement(t.Context(), t) }
			if mode == "unreadable" {
				f.config.Infrastructure = reader
				change = func() { reader.unavailable.Store(true) }
			}
			f.config.Progress = &afterProofProgress{Store: f.store, change: change}
			f.finish(t, false, "changed-after-projection")
		})
	}
}

type finishReceiptReader struct {
	*runlog.Store
	unavailable atomic.Bool
}

func (r *finishReceiptReader) Deliveries(ctx context.Context, id string) ([]runlog.InfrastructureReceipt, error) {
	if r.unavailable.Load() {
		return nil, errors.New("delivery index unavailable")
	}
	return r.Store.Deliveries(ctx, id)
}

type afterProofProgress struct {
	*store.Store
	change func()
	once   sync.Once
}

func (p *afterProofProgress) SaveProgress(ctx context.Context, id string, in stateport.Progress) error {
	err := p.Store.SaveProgress(ctx, id, in)
	if err == nil {
		p.once.Do(p.change)
	}
	return err
}
