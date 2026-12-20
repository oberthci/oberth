package argojob_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldProbeColdTerminalReceiptWithStalePod(t *testing.T) {
	for _, view := range []string{"running", "gone", "restart", "replacement"} {
		for _, outcome := range []string{"expired", "passed", "unknown", "wrong Pod"} {
			for name := range probeDeadlineFailures() {
				t.Run(view+"/"+outcome+"/"+name, func(t *testing.T) {
					checkColdTerminalReceipt(t, view, outcome, name)
				})
			}
		}
	}
}

func checkColdTerminalReceipt(t *testing.T, view, outcome, name string) {
	t.Helper()
	failure := probeDeadlineFailures()[name]
	f, e, logs, now := probeActionFixture(t)
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects[0] = f.pods.Object.DeepCopy()
	setProbeTerminalReceipt(t, f, outcome)
	e.RVShutdownForTest()
	e = newTestExecutor(t, f.config)
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		setResumeProbePodState(f.pods, view)
		return failure
	}
	*now = now.Add(time.Second)
	logs.Reset()
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	want := "ERROR"
	if (view == "running" || view == "gone") && (outcome == "expired" || outcome == "passed") && name != "transport" {
		want = "DEBUG"
	}
	checkProbeRaceLog(t, logs.String(), want)
}

func TestCompletedHoldWithProbeFailureStaysOutOfLiveReads(t *testing.T) {
	f := liveResume(t)
	setProbeTerminalReceipt(t, f, "expired")
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		return context.DeadlineExceeded
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	holds, err := e.LiveHolds(t.Context(), r)
	if err != nil || len(holds) != 0 {
		t.Fatal("terminal receipt left an unavailable hold in live reads", holds, err)
	}
}

func TestHoldProbeObservedRerunFinishesBeforePod(t *testing.T) {
	failures := reviewRaceFailures()
	for name, failure := range probeDeadlineFailures() {
		failures[name] = failure
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			f, e, logs, now := probeActionFixture(t)
			var receipt model.LiveHold
			f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
				receipt = h
				return nil
			}
			recordProbeRaceAction(t, f, e, "resume")
			*now = now.Add(time.Second)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			h := f.request.Hold
			if receipt.State != "rerunning" || receipt.Generation != h.Generation || receipt.PodUID != h.PodUID || f.dispatches != 1 {
				t.Fatal("no confirmed rerun for the probed attempt")
			}
			compositionOK(t, finishInstantDispatch(t, f, t.Context(), 0))
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
			want := "DEBUG"
			if name == "transport" {
				want = "ERROR"
			}
			for _, gap := range []time.Duration{time.Second, 16 * time.Second} {
				*now = now.Add(gap)
				logs.Reset()
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
				checkProbeRaceLog(t, logs.String(), want)
			}
		})
	}
}

func TestHoldProbeGraphChangesDuringStatus(t *testing.T) {
	for _, storage := range []string{"inline", "compressed", "offloaded"} {
		for _, outcome := range []string{"passed", "open", "changing"} {
			for name, failure := range probeDeadlineFailures() {
				t.Run(storage+"/"+outcome+"/"+name, func(t *testing.T) {
					scenario := probeGraphScenario{storage: storage, outcome: outcome, transport: name == "transport"}
					checkProbeGraphChange(t, scenario, failure)
				})
			}
		}
	}
}

type probeGraphScenario struct {
	storage, outcome string
	transport        bool
}

func (s probeGraphScenario) logLevel(observation int) string {
	switch {
	case s.transport:
		return "ERROR"
	case s.outcome == "passed":
		return "DEBUG"
	case s.storage != "inline" && (observation == 0 || s.outcome == "changing" && observation == 1):
		return "DEBUG"
	default:
		return "ERROR"
	}
}

func checkProbeGraphChange(t *testing.T, scenario probeGraphScenario, failure error) {
	t.Helper()
	f := liveResume(t)
	w := f.config.Cache.(*fake.Cache).WorkflowObject
	var nodes wf.Nodes
	version := ""
	reads := 0
	f.config.OffloadedNodes = offloadedHoldNodes(func(_ context.Context, uid, requested string) (wf.Nodes, error) {
		if uid != string(w.UID) || requested != version {
			return nil, fmt.Errorf("unexpected offload locator %s/%s", uid, requested)
		}
		reads++
		return nodes.DeepCopy(), nil
	})
	e, logs, now := prepareProbeActionFixture(t, f)
	var receipt model.LiveHold
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		receipt = h
		return nil
	}
	recordProbeRaceAction(t, f, e, "resume")
	*now = now.Add(time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if receipt.State != "rerunning" {
		t.Fatal("no confirmed rerun")
	}
	calls := 0
	f.pods.ExecFunc = func(ctx context.Context, _ argojob.ExecRequest) error {
		calls++
		if calls == 1 || scenario.outcome == "changing" {
			if nodes != nil {
				w.Status.Nodes = nodes.DeepCopy()
			}
			nodes = scenario.publishGraph(ctx, t, f, calls)
			version = w.Status.OffloadNodeStatusVersion
		}
		return failure
	}
	for i, gap := range []time.Duration{time.Second, time.Second, 15 * time.Second} {
		*now = now.Add(gap)
		logs.Reset()
		receipt = model.LiveHold{}
		before := reads
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
		checkProbeRaceLog(t, logs.String(), scenario.logLevel(i))
		scenario.checkObservation(t, i, reads-before, logs.String())
		if i > 0 && scenario.outcome == "passed" {
			checkPassedProbeReceipt(t, f, receipt)
		}
	}
}

func (scenario probeGraphScenario) publishGraph(ctx context.Context, t *testing.T, f *liveResumeFixture, revision int) wf.Nodes {
	t.Helper()
	w := f.config.Cache.(*fake.Cache).WorkflowObject
	if scenario.outcome == "passed" {
		setProbeTerminalReceipt(t, f, "passed")
	} else {
		// Produce another version of the live graph with no terminal receipt.
		nodeID := f.request.Hold.NodeID
		n := w.Status.Nodes[nodeID]
		n.ID, n.Phase, n.Message = nodeID, wf.NodeRunning, fmt.Sprintf("still running %d", revision)
		w.Status.Nodes[nodeID] = n
	}
	nodes := w.Status.Nodes.DeepCopy()
	setProbeNodeStorage(ctx, t, w, scenario.storage)
	if scenario.storage == "offloaded" {
		w.Status.OffloadNodeStatusVersion = fmt.Sprintf("snapshot-%d", revision)
	}
	return nodes
}

func (s probeGraphScenario) checkObservation(t *testing.T, i, reads int, log string) {
	t.Helper()
	if s.storage == "offloaded" && reads != min(i, 1) {
		t.Fatalf("unexpected offload reads on observation %d: %d", i, reads)
	}
	if i == 0 && s.storage != "inline" && s.logLevel(i) == "DEBUG" && !strings.Contains(log, "hold probe end unconfirmed") {
		t.Fatal("an unexpanded graph did not yet prove the end", log)
	}
}

func checkPassedProbeReceipt(t *testing.T, f *liveResumeFixture, receipt model.LiveHold) {
	t.Helper()
	h := f.request.Hold
	if receipt.PodUID != h.PodUID || receipt.Generation != h.Generation || len(receipt.Results) != 1 ||
		receipt.Results[0].Outcome != "passed" || receipt.Results[0].ExitCode != 0 || f.dispatches != 1 {
		t.Fatal("next discovery did not report the same successful rerun")
	}
}
