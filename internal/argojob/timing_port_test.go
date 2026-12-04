package argojob

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestTimingCollectionHandoffKeepsFR3Deadline(t *testing.T) {
	for _, settled := range []bool{false, true} {
		t.Run(fmt.Sprint(settled), func(t *testing.T) {
			e, tr, _, w := timingFixture(t)
			tr.completed, tr.settled = true, settled
			tr.evidenceUntil = e.config.Now().Add(time.Minute)
			e.timingDeadline(tr)
			e.collectFinished(tr)
			owner := e.timings.owners[w.Name]
			if (owner.owner == e.collector) != settled || !owner.until.Equal(tr.evidenceUntil) {
				t.Fatal("collection changed receipt ownership or the live grace", owner)
			}
			if !e.collector.tracked[w.Name].collectionUntil.IsZero() {
				t.Fatal("receipt handoff supplied the FR3 collection deadline")
			}
		})
	}
}

type timingHoldPods struct {
	Pods
	reply string
}

func (*timingHoldPods) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(ownerLogLine("oberth-hold-owner pid=1 start=1\n"))), nil
}

func (p *timingHoldPods) Exec(_ context.Context, q ExecRequest) error {
	_, err := fmt.Fprint(q.Err, p.reply)
	return err
}

type timingHoldReporter struct {
	timingReporter
	results []model.LiveHold
	notices []model.HeldNotice
}

func (r *timingHoldReporter) HoldResult(_ context.Context, h model.LiveHold) error {
	r.results = append(r.results, h)
	return nil
}

func (r *timingHoldReporter) Held(_ context.Context, h model.HeldNotice) error {
	r.notices = append(r.notices, h)
	return nil
}

type timingHoldRunStore = Runs

type timingHoldRuns struct{ timingHoldRunStore }

func (timingHoldRuns) Run(context.Context, string) (stateport.Run, error) {
	var r stateport.Run
	r.Status = stepmodel.RunFailed
	return r, nil
}

func TestTimingHoldsPreserveGenerationNotices(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	pod := ownedTimingPod(w)
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(at)}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: at, Healthy: true, Synced: true, Object: pod})
	pods, reporter := &timingHoldPods{Pods: &identityProbePods{uid: string(pod.UID)}}, &timingHoldReporter{}
	e.config.Pods, e.config.Reporter, e.config.Runs = pods, reporter, timingHoldRuns{}
	holds := []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: tr.binding.RunID, Step: "build", NodeID: "n", PodUID: string(pod.UID)}, PodName: pod.Name}}
	for _, generation := range []int{1, 1, 2} {
		pods.reply = fmt.Sprintf("oberth-hold: {\"owner\":{\"pid\":1,\"start\":1},\"t\":\"held\",\"generation\":%d,\"heldSince\":%q,\"ttl\":1200,\"remaining_ms\":60000}\n", generation, at.Add(time.Duration(generation)*time.Second).Format(time.RFC3339))
		reportTimingHold(t, e, tr, holds[0])
	}
	if len(reporter.results) != 3 || len(reporter.notices) != 2 || reporter.notices[1].Generation != 2 {
		t.Fatal("timing changed generation-bound reporting", reporter)
	}
	if len(m.writes) != 2 {
		t.Fatal("unchanged hold rewrote timing", len(m.writes))
	}
	container := m.writes[1].Steps["build"].Attempts[0].Containers[0]
	if container.CommandFinished == nil || !container.CommandFinished.Equal(at.Add(2*time.Second)) {
		t.Fatal("repeat hold lost its verified command endpoint", container)
	}
	pods.reply = "unavailable"
	reportTimingHold(t, e, tr, holds[0])
	if len(reporter.results) != 3 || len(m.writes) != 2 {
		t.Fatal("unknown hold became durable timing or a hold result")
	}
}

// reportTimingHold queries one hold and reports it as the observer would.
func reportTimingHold(t *testing.T, e *Executor, tr *tracking, h model.LiveHold) {
	t.Helper()
	if err := e.queryHold(t.Context(), &h); err != nil {
		t.Fatal(err)
	}
	if err := e.reportLiveHolds(t.Context(), tr, []model.LiveHold{h}); err != nil {
		t.Fatal(err)
	}
}
