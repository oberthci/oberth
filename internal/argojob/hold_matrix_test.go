package argojob_test

import (
	"fmt"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Four independent DAG cells: the first holds at 10s; siblings end at 20/30/40s.
func heldMatrix(t *testing.T) (*liveResumeFixture, func(time.Duration)) {
	t.Helper()
	f := liveResume(t)
	for _, name := range []string{"other", "third", "fourth"} {
		nativeHeldSibling(t, f, name)
	}
	siblings := f.config.Pods.(heldSiblings)
	pods := append([]*core.Pod{siblings.second}, siblings.additional...)
	for _, p := range pods {
		p.Status.ContainerStatuses = nil
	}
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	f.request.Hold.HeldSince = now.Add(10 * time.Second)
	f.pods.ExecFunc = actionableTransport(f, 1)
	w := f.config.Workflows.(*fake.Workflows).Object
	return f, func(elapsed time.Duration) {
		now = compositionClock().Add(elapsed)
		var receipts []stateport.Node
		for i, p := range pods {
			if elapsed < time.Duration(20+i*10)*time.Second {
				continue
			}
			p.Status.Phase = core.PodSucceeded
			n := w.Status.Nodes[p.Annotations["workflows.argoproj.io/node-id"]]
			n.Phase, n.FinishedAt = wf.NodeSucceeded, meta.NewTime(now)
			w.Status.Nodes[n.ID] = n
			receipts = append(receipts, stateport.Node{NodeID: n.ID, PodUID: string(p.UID), Status: stepmodel.StepPassed})
		}
		f.config.Runs.(*statefake.Runs).SeedNodes(f.request.Binding.RunID, receipts)
	}
}

func TestHeldMatrixCountsActiveSteps(t *testing.T) {
	f, advance := heldMatrix(t)
	e := argojob.New(f.config)
	for _, seconds := range []int{10, 20, 30} {
		advance(time.Duration(seconds) * time.Second)
		rows, err := e.Holds(t.Context(), f.request.Binding)
		compositionOK(t, err)
		count := 4 - seconds/10
		suffix := "s"
		if count == 1 {
			suffix = ""
		}
		want := fmt.Sprintf("resume after %d active step%s", count, suffix)
		h := checkListedHold(t, rows, want)
		if h.Actionable || len(h.Reason) > 40 {
			t.Fatal("matrix offered an unsafe resume or exceeded reason budget", h)
		}
		err = e.HoldResume(t.Context(), f.request)
		if err == nil || publicerr.Classify(err).Reason() != want || f.writes != 0 || f.dispatches != 0 {
			t.Fatal("matrix resume lost its exact count or crossed acceptance", err, f.writes, f.dispatches)
		}
	}
	advance(40 * time.Second)
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.writes != 1 || f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("finished matrix did not permit one in-place resume", f.writes, f.dispatches, f.pods.Deletes)
	}
}

func TestHeldMatrixFirstResumable(t *testing.T) {
	f, advance := heldMatrix(t)
	e := argojob.New(f.config)
	var first time.Duration
	for _, elapsed := range []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second, 40 * time.Second} {
		advance(elapsed)
		rows, err := e.Holds(t.Context(), f.request.Binding)
		compositionOK(t, err)
		if len(rows) != 1 || rows[0].State != "held" {
			t.Fatal("matrix lost its first held cell", rows)
		}
		if rows[0].Actionable {
			first = elapsed
			break
		}
	}
	if first != 40*time.Second {
		t.Fatal("unexpected time to first resumable hold", first)
	}
	t.Logf("fixture clock: first hold=10s; first resumable=%s from start, %s after hold", first, first-10*time.Second)
}
