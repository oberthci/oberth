package argojob

import (
	"errors"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/nativebinding"
)

func TestFailedExplicitStopWakesNativeObserver(t *testing.T) {
	for _, terminate := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			e := newTestExecutor(t, Config{Workflows: checkpointWorkflow{err: errors.New("cluster unavailable")}})
			defer e.queue.ShutDown()
			defer e.collector.queue.ShutDown()
			b := nativebinding.RunBinding{Workflow: nativebinding.Object{Name: "stopping-workflow"}}
			e.queue.Add(b.Workflow.Name)
			key, _ := e.queue.Get()
			var err error
			if terminate {
				err = e.Terminate(t.Context(), b)
			} else {
				err = e.Stop(t.Context(), b)
			}
			e.queue.Done(key)
			if err == nil || e.queue.Len() != 0 || e.queue.NumRequeues(stopQueuePrefix+b.Workflow.Name) != 1 {
				t.Fatal("failed cancellation lost its backoff wake-up", err, e.queue.Len(), e.queue.NumRequeues(stopQueuePrefix+b.Workflow.Name))
			}
		})
	}
}
