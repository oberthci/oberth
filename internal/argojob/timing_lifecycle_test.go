package argojob

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/model"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeReceiptDrainSurvivesRetirementWithinExistingGrace(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	e.config.Now = func() time.Time { return now }
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: now, Healthy: true, Synced: true, Object: w})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	tr.completed, tr.evidenceUntil = true, now.Add(time.Minute)
	e.timingDeadline(tr)
	if err := e.sealTiming(t.Context(), tr); err != nil {
		t.Fatal(err)
	}
	e.retire(tr)
	if e.tracked[w.Name] != nil || !e.timings.owners[w.Name].receiptOnly {
		t.Fatal("archive retirement dropped receipt ownership")
	}
	now = now.Add(2 * time.Second)
	node := w.Status.Nodes["n"]
	node.FinishedAt = meta.NewTime(now)
	w.Status.Nodes["n"] = node
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 2, At: now, Healthy: true, Synced: true, Object: w})
	if !e.drainTiming(t.Context(), w.Name) {
		t.Fatal("retired receipt had no drain owner")
	}
	wantFinish := now
	now = tr.evidenceUntil.Add(time.Second)
	node.FinishedAt = meta.NewTime(now)
	w.Status.Nodes["n"] = node
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 3, At: now, Healthy: true, Synced: true, Object: w})
	e.drainTiming(t.Context(), w.Name)
	last := m.writes[len(m.writes)-1]
	if last.Workflow.Cutoff == nil || !last.Workflow.Cutoff.Equal(tr.evidenceUntil) || e.timings.owners[w.Name] != nil {
		t.Fatal("receipt drain extended the grace", last.Workflow)
	}
	if finish := last.Steps["build"].Attempts[0].ControllerFinished; finish == nil || !finish.Equal(wantFinish) {
		t.Fatal("post-cutoff object replaced trusted evidence", finish, wantFinish)
	}
}

func TestNativeReceiptUntrackSealsItsAcceptedPrefix(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	e.Untrack(w.Name)
	if !e.drainTiming(t.Context(), w.Name) || e.timings.owners[w.Name] != nil {
		t.Fatal("untracked receipt was not sealed")
	}
	if !m.writes[len(m.writes)-1].Workflow.Incomplete {
		t.Fatal("untrack invented complete coverage")
	}
}

type timingReporter struct{ finished int }

func (r *timingReporter) Finished(context.Context, string, Observation) error {
	r.finished++
	return nil
}
func (*timingReporter) HoldResult(context.Context, model.LiveHold) error { return nil }
func (*timingReporter) Held(context.Context, model.HeldNotice) error     { return nil }

func TestNativeReceiptFailureDoesNotFailExecutionObservation(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: e.config.Now(), Healthy: true, Synced: true, Object: w})
	m.failure = errors.New("receipt store unavailable")
	reporter := &timingReporter{}
	e.config.Reporter = reporter
	tr.lost = true
	if err := e.observe(t.Context(), tr); err != nil {
		t.Fatal("timing entered the execution refusal path", err)
	}
	if reporter.finished != 1 || !tr.completed || !e.timings.owners[w.Name].changed {
		t.Fatal("receipt failure changed terminal publication or acknowledged dirty facts", reporter.finished, tr.completed)
	}
}

func TestNativeReceiptQueueNeverRefreshesExecution(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: e.config.Now(), Healthy: true, Synced: true, Object: w})
	// There is no native client or cache in this fixture. A receipt dispatch must
	// persist the accepted prefix without entering execution observation.
	e.process(t.Context(), timingQueueKey(w.Name))
	if len(m.writes) != 1 || tr.previous != nil || tr.completed {
		t.Fatal("receipt dispatch refreshed execution", len(m.writes), tr.completed)
	}
}
