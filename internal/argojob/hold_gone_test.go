package argojob_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	core "k8s.io/api/core/v1"
)

func TestGoneHoldActionsUseStatusRemedy(t *testing.T) {
	for _, change := range []string{"replaced Pod", "expired hold"} {
		t.Run(change, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = actionableTransport(f, 1)
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			f.request.Hold = checkListedHold(t, rows, "")
			// Discovery still has the old Pod when the live identity changes.
			cached := f.pods.Object.DeepCopy()
			f.config.Cache.(*fake.Cache).PodObjects = []*core.Pod{cached}
			switch change {
			case "replaced Pod":
				f.pods.Object.UID = "replacement-uid"
			case "expired hold":
				f.pods.Object.Status.Phase = core.PodFailed
				f.pods.Object.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 7}}}}
				cached.Status = f.pods.Object.Status
				f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
					_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"closed","generation":1,"reason":"hold expired"}`)
					return err
				}
			}
			rows, err = e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if len(rows) != 0 {
				t.Fatal("gone hold remains listed", rows)
			}
			assertHoldActionsRefuse(t, f, e, "List holds; if none remain, read the run status.")
		})
	}
}
