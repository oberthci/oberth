package argojob_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestEarlyResumeAdviceWhileEvidenceIsPending(t *testing.T) {
	f := newTerminalCollection(t, false)
	f.executor.ProcessForTest(t.Context(), f.workflow.Name)
	f.now = f.now.Add(3 * time.Second)
	r, err := f.db.Run(t.Context(), f.runID)
	compositionOK(t, err)
	_, err = f.executor.PrepareResume(t.Context(), r, "28552855285528552855285528552855", f.fix)
	if err == nil || !strings.Contains(err.Error(), "run record finalizer is still held") {
		t.Fatalf("resume attempt bypassed the live archive guard: %v", err)
	}
	const want = "run is still finishing; resume possible in about 57 s"
	for _, next := range f.advice.read(t) {
		if next == nil || next.Message != want || apicontract.CommandForm(next, apicontract.Definitions(apicontract.Bindings{})) != want {
			t.Fatalf("pending resume advice = %+v, want %q", next, want)
		}
	}
	q := service.RefUpdate{ID: "fixed", Repo: f.advice.run.Repo, Ref: f.advice.run.Ref, ObjectSHA: f.fix, CommitSHA: f.fix, Actor: f.advice.actor, Resume: true}
	d, err := f.advice.service.Decide(t.Context(), q)
	compositionOK(t, err)
	// The push answer says what this push does: it runs in full.
	const push = "run is still finishing; this push runs in full (a resume is possible in about 57 s)"
	if d.Resume != nil || d.ResumeReason != push {
		t.Fatalf("pending resume decision = %+v, want %q", d, push)
	}
	r, err = f.db.Run(t.Context(), f.runID)
	compositionOK(t, err)
	if r.Origin.ResumeAvailability.UID != "" {
		t.Fatal("pending advice created a durable availability fact")
	}
}

func TestFailedWorkflowResumesAfterEarlyCollection(t *testing.T) {
	for _, waiting := range []bool{false, true} {
		name := "missing status"
		if waiting {
			name = "waiting container"
		}
		t.Run(name, func(t *testing.T) {
			checkFailedWorkflowEarlyCollection(t, newTerminalCollection(t, waiting))
		})
	}
}

func checkFailedWorkflowEarlyCollection(t *testing.T, f *terminalCollection) {
	t.Helper()
	f.executor.ProcessForTest(t.Context(), f.workflow.Name)
	failed, err := f.db.Run(t.Context(), f.runID)
	compositionOK(t, err)
	if failed.Status != stepmodel.RunFailed || failed.Passed != 1 || failed.Failed != 1 {
		t.Fatal("terminal observation did not retain the late failure", failed.RunSummary)
	}
	f.executor.CaptureForTest(t.Context())
	f.now = f.now.Add(2 * time.Second)
	f.executor.ProcessForTest(t.Context(), f.workflow.Name)
	f.executor.ProcessCollectedForTest(t.Context(), f.workflow.Name)
	live, err := f.native.Get(t.Context(), f.workflow.Name, meta.GetOptions{})
	compositionOK(t, err)
	if slices.Contains(live.Finalizers, nativebinding.RecordFinalizer) {
		r, err := f.db.Run(t.Context(), f.runID)
		compositionOK(t, err)
		t.Fatalf("complete failed Workflow still holds its record finalizer two seconds after Finish (live tracking=%t, evidence=%t, failure=%+v)", f.executor.TrackingForTest(f.workflow.Name), r.EvidenceComplete, r.Failure)
	}
	r, err := f.db.Run(t.Context(), f.runID)
	compositionOK(t, err)
	if !r.EvidenceComplete || !r.Origin.ResumeAvailability.Allows(string(live.UID), f.now) {
		t.Fatal("collection released without complete evidence and resume availability")
	}
	_, err = f.executor.PrepareResume(t.Context(), r, "28552855285528552855285528552855", f.fix)
	compositionOK(t, err)
	f.advice.check(t, true)
	get, err := f.advice.service.PrepareRunGet(t.Context(), apicontract.Caller{Actor: f.advice.actor}, apicontract.RunGetArgs{ID: f.runID})
	detail := readAvailabilityAdvice(t, get, err)
	const want = "No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps."
	if detail.Advisory != want {
		t.Fatalf("collected late failure advice = %q, want %q", detail.Advisory, want)
	}
}

type terminalCollection struct {
	executor *argojob.Executor
	db       *store.Store
	native   *fake.Workflows
	workflow *wf.Workflow
	advice   collectedResumeAdvice
	runID    string
	fix      string
	now      time.Time
}

func newTerminalCollection(t *testing.T, waiting bool) *terminalCollection {
	t.Helper()
	f := &terminalCollection{db: compositionStore(t), native: &fake.Workflows{}, now: compositionClock(), fix: strings.Repeat("f", 40)}
	request := requestForProgress()
	registerCompositionRepository(t, f.db, request.Repo)
	f.runID = "18551855185518551855185518551855"
	p := compositionDocument(t, admissionInput{id: f.runID, request: request, document: []byte(resumeDAG)})
	_, err := f.db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	f.configureTerminalCollection(t, p, waiting)
	svc := conditionalService(t, f.db, f.db, func(c *service.Config) {
		c.Authority = stopFinishAuthority{}
		c.Logs = availabilityNoLogs{}
		c.Now = func() time.Time { return f.now }
		c.Git = availabilityFixedHead{commit: f.fix}
		c.ResumeCollectionDelay = f.executor.ResumeCollectionDelay
	})
	r, err := f.db.Run(t.Context(), f.runID)
	compositionOK(t, err)
	f.advice = collectedResumeAdvice{service: svc, run: r, actor: request.Actor, fix: f.fix}
	return f
}

func (f *terminalCollection) configureTerminalCollection(t *testing.T, p *admissioncontract.PreparedAdmission, waiting bool) {
	t.Helper()
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(f.db)
	t.Cleanup(func() { compositionOK(t, logs.Close()) })
	cache := &fake.Cache{}
	kube := kubefake.NewClientset()
	pods := collectedPodClient{Pods: &fake.Pods{}, native: kube.CoreV1().Pods(p.View().Identity.Namespace)}
	f.executor = newTestExecutor(t, argojob.Config{Runs: f.db, Progress: f.db, Workflows: f.native, Pods: pods, Cache: cache, Logs: logs, Now: func() time.Time { return f.now }, Reporter: &reportSpy{FinishedFunc: f.finish}})
	_, err = f.executor.Create(t.Context(), p)
	compositionOK(t, err)
	f.workflow = f.native.Object
	a, b := terminalCollectionGraph(f.workflow, f.now)
	successPod, failedPod := collectionStepPod(f.workflow, a, core.PodSucceeded, 0), collectionStepPod(f.workflow, b, core.PodFailed, 1)
	// A terminal failed Pod can have an unstarted container with no log source.
	failedPod.Spec.Containers = append(failedPod.Spec.Containers, core.Container{Name: "unstarted"})
	if waiting {
		failedPod.Status.ContainerStatuses = append(failedPod.Status.ContainerStatuses, core.ContainerStatus{
			Name: "unstarted", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}},
		})
	}
	for _, pod := range []*core.Pod{successPod, failedPod} {
		_, err := pods.native.Create(t.Context(), pod, meta.CreateOptions{})
		compositionOK(t, err)
	}
	cache.WorkflowObject, cache.PodObjects = f.workflow.DeepCopy(), []*core.Pod{successPod, failedPod}
}

func (f *terminalCollection) finish(ctx context.Context, id string, o argojob.Observation) error {
	r, err := f.db.Run(ctx, id)
	if err != nil {
		return err
	}
	return f.db.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: id, Revision: r.Revision, Status: o.Status, Failure: o.Failure})
}

func terminalCollectionGraph(w *wf.Workflow, now time.Time) (wf.NodeStatus, wf.NodeStatus) {
	start, middle, end := meta.NewTime(now.Add(-10*time.Minute)), meta.NewTime(now.Add(-2*time.Minute)), meta.NewTime(now)
	a, b := resumeNode(w, "1", "a", wf.NodeSucceeded), resumeNode(w, "2", "b", wf.NodeFailed)
	a.StartedAt, a.FinishedAt, a.Children = start, middle, []string{b.ID}
	a.Outputs = &wf.Outputs{ExitCode: new("0")}
	b.StartedAt, b.FinishedAt = middle, end
	c := resumeNode(w, "3", "c", wf.NodeOmitted)
	c.Type, c.StartedAt, c.FinishedAt = wf.NodeTypeSkipped, end, end
	b.Children = []string{c.ID}
	b.Outputs = &wf.Outputs{ExitCode: new("1")}
	root := wf.NodeStatus{ID: w.Name, Name: w.Name, TemplateName: "main", Type: wf.NodeTypeDAG, Phase: wf.NodeFailed, Children: []string{a.ID}, OutboundNodes: []string{b.ID}}
	w.Status = wf.WorkflowStatus{Phase: wf.WorkflowFailed, StartedAt: start, FinishedAt: end, Nodes: wf.Nodes{root.ID: root, a.ID: a, b.ID: b, c.ID: c}}
	return a, b
}

func collectionStepPod(w *wf.Workflow, node wf.NodeStatus, phase core.PodPhase, exit int32) *core.Pod {
	p := nativePod(w, node, exit)
	p.Status.Phase = phase
	p.Spec.Containers = []core.Container{{Name: "main"}}
	return p
}
