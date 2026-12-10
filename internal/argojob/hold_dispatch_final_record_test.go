package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"k8s.io/utils/clock"
)

func TestResumeDurableResultDuringNativeRecovery(t *testing.T) {
	for _, code := range []int{0, 7} {
		for _, nativeResult := range []string{"pending", "read failure", "missing receipt"} {
			t.Run(fmt.Sprintf("exit%d/%s", code, nativeResult), func(t *testing.T) {
				checkDurableResultDuringRecovery(t, code, nativeResult)
			})
		}
	}
}

func checkDurableResultDuringRecovery(t *testing.T, code int, nativeResult string) {
	t.Helper()
	f, native := laggedDispatch(t, code, 0)
	native.onRead = func() {
		// The dispatched process finishes while the controller still exposes
		// the pre-dispatch node. The observer retains its final cycle first.
		compositionOK(t, finishInstantDispatch(t, f, t.Context(), code))
		native.onRead = nil
		w := native.Workflows.(*fake.Workflows)
		switch nativeResult {
		case "read failure":
			w.GetError = errors.New("controller unavailable")
		case "missing receipt":
			n := w.Object.Status.Nodes[f.request.Hold.NodeID]
			n.Phase, n.Outputs = wf.NodeSucceeded, nil
			w.Object.Status.Nodes[n.ID] = n
		}
	}
	e := argojob.New(f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := (clock.RealClock{}).Now()
		if err := e.HoldResume(ctx, f.request); err != nil {
			t.Fatal("durable result lost during native recovery", err)
		}
		if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed > 9*time.Second || ctx.Err() != nil {
			t.Fatal("recovery consumed checkpoint reserve", elapsed, ctx.Err())
		}
	})
	if native.onRead != nil || f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("completion not observed or dispatch replayed", f.dispatches, f.writes, f.pods.Deletes)
	}
}
