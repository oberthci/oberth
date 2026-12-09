package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

type pausedCapturePods struct {
	Pods
	release <-chan struct{}
	entered chan<- struct{}
}

func (p pausedCapturePods) Exec(ctx context.Context, q ExecRequest) error {
	if q.Command[1] == "capture" {
		p.entered <- struct{}{}
		<-p.release

		if err := json.NewEncoder(q.Out).Encode(assistpatch.Capture{}); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"exit","generation":1,"operation_id":%q,"code":0}`, q.Command[7])
	return err
}

func TestFiveParallelResumeCaptures(t *testing.T) {
	memory := assistpatch.NewMemory()
	fixtures := make([]*patchFixture, 5)
	holds := make([]model.LiveHold, 5)
	for i := range fixtures {
		f := newPatchFixture(t)
		id := fmt.Sprintf("parallel-%d", i)
		current, err := f.runs.Run(t.Context(), "patch-run")
		if err != nil {
			t.Fatal(err)
		}
		h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: id, Step: "a", NodeID: "a", PodUID: "uid-a", Generation: 1}, PodName: "a", State: "held"}
		current.ID, f.binding.RunID = id, id
		current.Assistance.Cycles = []model.AssistCycle{{RunID: id, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, NativeUID: "native", Generation: 1, Sequence: 1, Outcome: "open"}}
		f.runs.SeedRun(current)
		f.e.patches = memory
		fixtures[i], holds[i] = f, h
	}
	synctest.Test(t, func(t *testing.T) {
		release, entered := make(chan struct{}), make(chan struct{}, 5)
		done := make(chan error, 5)
		for i, f := range fixtures {
			f.e.config.Pods = pausedCapturePods{Pods: f.pods, release: release, entered: entered}
			go func() { done <- f.fold(t, holds[i]) }()
		}
		synctest.Wait()
		count := len(entered)
		close(release)
		for range 5 {
			if err := <-done; err != nil {
				t.Error("parallel resume capture refused", err)
			}
		}
		if count != 5 {
			t.Fatal("not all five resumes reached capture", count)
		}
	})
}
