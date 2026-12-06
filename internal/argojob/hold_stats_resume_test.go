package argojob_test

import (
	"context"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHoldStatsResumeSurvivesPodCacheGap(t *testing.T) {
	for _, gap := range []bool{false, true} {
		name := "normal"
		if gap {
			name = "Pod cache gap"
		}
		t.Run(name, func(t *testing.T) { checkHoldStatsResume(t, gap) })
	}
}

func checkHoldStatsResume(t *testing.T, gap bool) {
	t.Helper()
	p := defaultEvidenceAdmission(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	_, err = argojob.New(c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	start := compositionClock().Add(-10 * time.Minute)
	n := nativeNode(w.Name, "", wf.NodeRunning, start.Add(57*time.Second).Unix())
	n.Name, n.FinishedAt = w.Name, meta.Time{}
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 0)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1, HeldSince: compositionClock().Add(-time.Minute), TTLSeconds: 1200}, PodName: pod.Name}
	// The logical step can include earlier work; savings use this exact native attempt.
	compositionOK(t, s.SaveProgress(t.Context(), h.RunID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: "", Status: stepmodel.StepRunning, StartedAt: &start}}}))
	seq, err := s.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: h.RunID, Nodes: 1})
	compositionOK(t, err)
	compositionOK(t, s.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: h.RunID, Sequence: seq, Nodes: []stateport.Node{{NodeID: n.ID, PodUID: h.PodUID, PodName: pod.Name, Template: n.TemplateName, Attempt: 1, Status: stepmodel.StepRunning, StartedAt: new(n.StartedAt.Time), Credential: new(false)}}}))
	svc := conditionalService(t, s, s)
	compositionOK(t, svc.Held(t.Context(), h.HeldNotice))
	for _, op := range []string{"pickup", "exec", "checkpoint", "reserve", "resume"} {
		r, readErr := s.Run(t.Context(), h.RunID)
		compositionOK(t, readErr)
		q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, NodeID: n.ID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: op, NativeUID: r.Origin.NativeUID(), Generation: 1}}
		if op == "exec" {
			q.Argv, q.TimeoutS = []string{"repair"}, 60
		}
		if op == "checkpoint" {
			q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64), Files: []string{"source.txt"}, Size: 1}
		}
		compositionOK(t, s.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q))
	}
	cache := &nativefake.Cache{WorkflowObject: w} // Pod informer briefly has no row.
	c.Cache = cache
	c.Reporter = &reportSpy{HoldResultFunc: svc.ReconcileHold, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	e := argojob.New(c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	if gap {
		e.ProcessForTest(t.Context(), w.Name)
	}
	// The same physical Pod and generation subsequently supply a valid final receipt.
	n.Phase, n.FinishedAt, w.Status.Phase = wf.NodeSucceeded, meta.NewTime(compositionClock()), wf.WorkflowSucceeded
	seedTerminalReceipt(t, &n, h, "passed")
	w.Status.Nodes[n.ID] = n
	cache.PodObjects = []*core.Pod{pod}
	e.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	stats, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: start.Add(-time.Hour), Until: compositionClock().Add(time.Hour)})
	compositionOK(t, err)
	assertKnownHoldSavings(t, stats.Totals)
	if r.Status != stepmodel.RunPassed || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "passed" {
		t.Fatal("transient Pod cache gap poisoned the final hold receipt", r.Status, r.Assistance.Cycles)
	}
}

func assertKnownHoldSavings(t *testing.T, got model.AssistStatsCounts) {
	t.Helper()
	if got.ExecSessions != 1 || got.PatchesCaptured != 1 || got.Resumes != 1 || got.TimeSavedUnknown != 0 || got.TimeSavedResumes != 1 || got.TimeSavedSeconds == nil || *got.TimeSavedSeconds != 57 {
		t.Fatalf("hold/exec/patch/resume/pass lost known saved_i=57: %+v", got)
	}
	t.Logf("saved_i=%.0f seconds; known=%d; unknown=%d", *got.TimeSavedSeconds, got.TimeSavedResumes, got.TimeSavedUnknown)
}
