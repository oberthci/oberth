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

func TestHoldProbeEndEvidenceOrder(t *testing.T) {
	orders := probeEvidenceOrders()
	for _, history := range []string{"held", "cold-held", "rerunning", "cold-rerun"} {
		for _, storage := range []string{"inline", "compressed", "offloaded"} {
			for name := range probeDeadlineFailures() {
				t.Run(history+"/"+storage+"/"+name, func(t *testing.T) {
					checkProbeEvidenceOrders(t, orders, probeEvidenceObserver{history, storage, name})
				})
			}
		}
	}
	for _, storage := range []string{"inline", "compressed", "offloaded"} {
		for _, conflict := range []string{"AR", "IR", "IN", "IAR", "AP", "IPA"} {
			t.Run("conflict/"+storage+"/"+conflict, func(t *testing.T) {
				observer := probeEvidenceObserver{"cold-held", storage, "deadline"}
				observer.check(t, probeEvidenceOrder{duringStatus: "G" + conflict})
			})
		}
	}
}

type probeEvidenceOrder struct {
	beforeDiscovery, duringStatus, afterStatus string
}

func probeEvidenceOrders() map[string]probeEvidenceOrder {
	orders := map[string]probeEvidenceOrder{}
	for _, events := range []string{"GAI", "GIA", "AGI", "AIG", "IGA", "IAG"} {
		for cut := 0; cut <= len(events); cut++ {
			seen, later := events[:cut], events[cut:]
			orders[seen+"-status-"+later] = probeEvidenceOrder{duringStatus: seen, afterStatus: later}
		}
	}
	for _, seen := range []string{"", "A", "I", "AI", "IA"} {
		orders["graph-before-discovery/"+seen+"-status"] = probeEvidenceOrder{beforeDiscovery: "G", duringStatus: seen}
	}
	return orders
}

func (o probeEvidenceOrder) beforeNextDiscovery() (string, bool) {
	beforeInformer, _, _ := strings.Cut(o.afterStatus, "I")
	return beforeInformer, !strings.ContainsAny(o.duringStatus, "IRNP") &&
		strings.Contains(o.beforeDiscovery+o.duringStatus+beforeInformer, "G")
}

type probeEvidenceObserver struct {
	history, storage, failureName string
}

func checkProbeEvidenceOrders(t *testing.T, orders map[string]probeEvidenceOrder, observer probeEvidenceObserver) {
	t.Helper()
	for name, order := range orders {
		t.Run(name, func(t *testing.T) { observer.check(t, order) })
	}
}

func (o probeEvidenceObserver) check(t *testing.T, order probeEvidenceOrder) {
	t.Helper()
	failure := probeDeadlineFailures()[o.failureName]
	f := liveResume(t)
	cache := f.config.Cache.(*fake.Cache)
	w := cache.WorkflowObject
	cache.PodObjects[0] = f.pods.Object.DeepCopy()
	var nodes wf.Nodes
	reads := 0
	f.config.OffloadedNodes = offloadedHoldNodes(func(_ context.Context, uid, version string) (wf.Nodes, error) {
		if uid != string(w.UID) || version != "snapshot-1" {
			return nil, fmt.Errorf("unexpected graph %s/%s", uid, version)
		}
		reads++
		return nodes.DeepCopy(), nil
	})
	e, logs, now := prepareProbeActionFixture(t, f)
	outcome := "expired"
	if strings.Contains(o.history, "rerun") {
		outcome = "passed"
		recordProbeRaceAction(t, f, e, "resume")
		*now = now.Add(time.Second)
		compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	}
	if strings.HasPrefix(o.history, "cold-") {
		e.RVShutdownForTest()
		e = newTestExecutor(t, f.config)
	}
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	var receipt model.LiveHold
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		receipt = h
		return nil
	}
	publish := func() {
		setProbeTerminalReceipt(t, f, outcome)
		nodes = w.Status.Nodes.DeepCopy()
		setProbeNodeStorage(t.Context(), t, w, o.storage)
	}
	applyProbeEvidenceEvents(f, order.beforeDiscovery, publish)
	calls := 0
	f.pods.ExecFunc = func(ctx context.Context, request argojob.ExecRequest) error {
		if ctx.Err() != nil || request.Command[1] != "status" {
			t.Errorf("unexpected status probe: %v %v", ctx.Err(), request.Command)
		}
		calls++
		applyProbeEvidenceEvents(f, order.duringStatus, publish)
		return failure
	}
	*now = now.Add(time.Second)
	logs.Reset()
	e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
	if calls != 1 {
		t.Fatalf("first observation made %d probes, want 1", calls)
	}
	o.checkReads(t, reads, order.beforeDiscovery == "G")
	o.checkLog(t, logs.String(), order, failure)
	if order.beforeDiscovery == "G" {
		checkOrderedProbeReceipt(t, f, outcome, receipt)
	}
	beforeInformer, canProbe := order.beforeNextDiscovery()
	if !canProbe {
		return
	}
	applyProbeEvidenceEvents(f, beforeInformer, publish)
	// Discovery can verify a stored graph on its next pass with the bound Pod.
	*now = now.Add(16 * time.Second)
	logs.Reset()
	receipt = model.LiveHold{}
	before := reads
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return failure }
	e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
	o.checkReads(t, reads-before, true)
	o.checkLog(t, logs.String(), probeEvidenceOrder{beforeDiscovery: "G"}, failure)
	checkOrderedProbeReceipt(t, f, outcome, receipt)
}

// G publishes the graph. A and I update the two Pod views independently.
// R replaces the API Pod. N shows a restarted main and P a replacement in the informer.
func applyProbeEvidenceEvents(f *liveResumeFixture, events string, publish func()) {
	cache := f.config.Cache.(*fake.Cache)
	for _, event := range events {
		switch event {
		case 'G':
			publish()
		case 'A':
			setResumeProbePodState(f.pods, "gone")
		case 'I':
			cache.PodObjects = nil
		case 'R':
			f.pods.GetFunc = nil
			setResumeProbePodState(f.pods, "replacement")
		case 'N':
			p := f.pods.Object.DeepCopy()
			p.Status.ContainerStatuses[0].RestartCount++
			cache.PodObjects = append(cache.PodObjects, p)
		case 'P':
			p := f.pods.Object.DeepCopy()
			p.Name, p.UID = "replacement", "replacement"
			cache.PodObjects = append(cache.PodObjects, p)
		}
	}
}

func (o probeEvidenceObserver) checkReads(t *testing.T, reads int, stored bool) {
	t.Helper()
	want := boolInt(o.storage == "offloaded" && stored)
	if reads != want {
		t.Fatalf("observation made %d offload reads, want %d", reads, want)
	}
}

func (o probeEvidenceObserver) checkLog(t *testing.T, log string, order probeEvidenceOrder, failure error) {
	t.Helper()
	seen := order.beforeDiscovery + order.duringStatus
	cold := strings.HasPrefix(o.history, "cold-")
	gone := !cold && strings.Contains(seen, "A")
	switch {
	case o.failureName == "transport" || strings.ContainsAny(seen, "RNP"):
		checkProbeRaceLog(t, log, "ERROR")
	case gone, order.beforeDiscovery == "G", o.storage == "inline" && strings.Contains(seen, "G"):
		checkProbeRaceLog(t, log, "DEBUG")
		if !strings.Contains(log, "hold probe container ended") {
			t.Fatal("terminal evidence did not confirm the end", log)
		}
	case strings.Contains(seen, "G"):
		checkProbeRaceLog(t, log, "DEBUG")
		if !strings.Contains(log, "hold probe end unconfirmed") {
			t.Fatal("a newly stored graph should get bounded grace", log)
		}
	default:
		checkProbeRaceLog(t, log, "ERROR")
	}
	if !strings.Contains(log, failure.Error()) {
		t.Fatal("probe log lost its cause", log)
	}
}

func checkOrderedProbeReceipt(t *testing.T, f *liveResumeFixture, outcome string, receipt model.LiveHold) {
	t.Helper()
	if outcome == "passed" {
		checkPassedProbeReceipt(t, f, receipt)
		return
	}
	h := f.request.Hold
	if receipt.State != "expired" || receipt.NodeID != h.NodeID || receipt.PodUID != h.PodUID || receipt.Generation != h.Generation {
		t.Fatal("discovery did not report the same expired hold", receipt)
	}
}
