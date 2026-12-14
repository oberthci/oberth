package argojob

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type shutdownSealStore struct {
	*receiptMemory
	stop         context.CancelFunc
	onLoad       bool
	interrupted  bool
	writes       int
	finalContext error
}

func (s *shutdownSealStore) WorkflowTiming(ctx context.Context, id string) (stepmodel.NativeTiming, error) {
	if s.onLoad && !s.interrupted {
		s.interrupted = true
		s.stop()
		return stepmodel.NativeTiming{}, ctx.Err()
	}
	return s.receiptMemory.WorkflowTiming(ctx, id)
}

func (s *shutdownSealStore) SaveNativeTiming(ctx context.Context, batch stateport.NativeTimingBatch) error {
	s.writes++
	if !s.onLoad && !s.interrupted {
		s.interrupted = true
		s.stop()
		return ctx.Err()
	}
	s.finalContext = ctx.Err()
	return s.receiptMemory.SaveNativeTiming(ctx, batch)
}

func TestShutdownInterruptedSealReachesFinalDrain(t *testing.T) {
	for _, point := range []string{"load", "write"} {
		for _, finalFailure := range []bool{false, true} {
			name := point + map[bool]string{false: "/saved", true: "/failed"}[finalFailure]
			t.Run(name, func(t *testing.T) { checkShutdownInterruptedSeal(t, point, finalFailure) })
		}
	}
}

func checkShutdownInterruptedSeal(t *testing.T, point string, finalFailure bool) {
	t.Helper()
	e, _, memory, workflow := timingFixture(t)
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: e.config.Now(), Healthy: true, Synced: true, Object: workflow})
	e.Untrack(workflow.Name)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	store := &shutdownSealStore{receiptMemory: memory, stop: stop, onLoad: point == "load"}
	e.config.Timing = store
	if finalFailure {
		memory.failure = errors.New("final receipt write unavailable")
	}
	var output bytes.Buffer
	e.config.Logger = slog.New(slog.NewTextHandler(&output, nil))
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkFinalSeal(t, store, e)
	wantErrors := 0
	if finalFailure {
		wantErrors = 1
	}
	if got := strings.Count(output.String(), "level=ERROR"); got != wantErrors {
		t.Fatalf("final persistence failure visibility: errors=%d, want=%d, log=%q", got, wantErrors, output.String())
	}
}

func checkFinalSeal(t *testing.T, store *shutdownSealStore, e *Executor) {
	t.Helper()
	wantWrites := 2
	if store.onLoad {
		wantWrites = 1
	}
	if !store.interrupted || store.writes != wantWrites || store.finalContext != nil || len(store.receiptMemory.writes) != 1 || len(e.timings.owners) != 0 {
		t.Fatalf("final drain lost: interrupted=%v, attempts=%d, context=%v, finalWrites=%d, owners=%d", store.interrupted, store.writes, store.finalContext, len(store.receiptMemory.writes), len(e.timings.owners))
	}
	batch := store.receiptMemory.writes[0]
	if batch.Workflow.Cutoff == nil || !batch.Workflow.Incomplete || len(batch.Steps["build"].Attempts) != 1 {
		t.Fatal("final drain lost accepted timing evidence", batch)
	}
}
