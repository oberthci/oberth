package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type holdReadPort interface{ argojob.Runs }

type holdReadRuns struct {
	holdReadPort
	binds int
}

func (s *holdReadRuns) BindWorkflow(context.Context, stateport.Action, nativebinding.RunBinding) error {
	s.binds++
	return errors.New("hold read took the writer")
}

func TestLiveHoldReadsUseRecordedBinding(t *testing.T) {
	for _, projection := range []bool{false, true} {
		for _, status := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed} {
			t.Run(fmt.Sprintf("%s/history=%t", status, projection), func(t *testing.T) {
				checkRecordedHoldReads(t, status, projection)
			})
		}
	}
}

func checkRecordedHoldReads(t *testing.T, status stepmodel.RunStatus, projection bool) {
	t.Helper()
	f := liveResume(t)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Status = status
	f.config.Runs.(*statefake.Runs).SeedRun(r)
	if status == stepmodel.RunFailed {
		w := f.config.Workflows.(*fake.Workflows).Object
		w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, nil
	}
	if projection {
		r.Admission = admissioncontract.PreparedView{}
	}
	store := &holdReadRuns{holdReadPort: f.config.Runs}
	f.config.Runs = store
	native := f.config.Workflows.(*fake.Workflows)
	before := native.Gets
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	for range 3 {
		rows, err := e.LiveHolds(t.Context(), r)
		compositionOK(t, err)
		if status == stepmodel.RunRunning {
			checkListedHold(t, rows, "")
		} else if len(rows) != 0 {
			t.Fatal("terminal run invented a hold", rows)
		}
	}
	if native.Gets != before || store.binds != 0 {
		t.Fatal("cached read used live discovery or binding writer", native.Gets-before, store.binds)
	}
}

func TestLiveHoldReadStillVerifiesNativeOwnership(t *testing.T) {
	f := liveResume(t)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	w := f.config.Workflows.(*fake.Workflows)
	w.Object.UID = "replacement"
	_, err = e.LiveHolds(t.Context(), r)
	var refusal *nativebinding.Refusal
	if !errors.As(err, &refusal) {
		t.Fatal("read accepted a replacement Workflow")
	}
}

func TestLiveHoldReadCacheMissDistinguishesAbsenceAndOutage(t *testing.T) {
	for _, mode := range []string{"present", "absent", "outage"} {
		t.Run(mode, func(t *testing.T) {
			f := liveResume(t)
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			f.config.Cache.(*fake.Cache).WorkflowObject = nil
			native := f.config.Workflows.(*fake.Workflows)
			store := &holdReadRuns{holdReadPort: f.config.Runs}
			f.config.Runs = store
			e := newTestExecutor(t, f.config)
			switch mode {
			case "present":
				compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			case "absent":
				native.Object = nil
			case "outage":
				native.GetError = errors.New("native API unavailable")
			}
			rows, err := e.LiveHolds(t.Context(), r)
			if mode == "outage" {
				if !errors.Is(err, native.GetError) {
					t.Fatal("API outage became absence", rows, err)
				}
			} else {
				compositionOK(t, err)
				if mode == "present" {
					checkListedHold(t, rows, "")
				} else if len(rows) != 0 {
					t.Fatal("missing Workflow invented a hold", rows)
				}
			}
			if store.binds != 0 {
				t.Fatal("cache miss recovered a binding", store.binds)
			}
		})
	}
}

func TestTerminalHoldReadDoesNotRestartObservation(t *testing.T) {
	f := liveResume(t)
	synctest.Test(t, func(t *testing.T) {
		r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
		compositionOK(t, err)
		r.Status = stepmodel.RunFailed
		f.config.Runs.(*statefake.Runs).SeedRun(r)
		w := f.config.Workflows.(*fake.Workflows).Object
		w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, nil
		reports := 0
		f.config.Reporter = &reportSpy{FinishedFunc: func(context.Context, string, argojob.Observation) error {
			reports++
			return nil
		}}
		e := newTestExecutor(t, f.config)
		_, err = e.LiveHolds(t.Context(), r)
		compositionOK(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if reports != 0 {
			t.Fatal("terminal read restarted native observation", reports)
		}
	})
}

func TestLiveHoldReadWithoutCandidatesSkipsNativeAndStore(t *testing.T) {
	f := liveResume(t)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	cache := f.config.Cache.(*fake.Cache)
	cache.WorkflowObject, cache.PodObjects = nil, nil
	native := f.config.Workflows.(*fake.Workflows)
	native.GetError = errors.New("native API must not be used")
	before := native.Gets
	f.config.Runs = nil
	rows, err := newTestExecutor(t, f.config).LiveHolds(t.Context(), r)
	if err != nil || len(rows) != 0 || native.Gets != before {
		t.Fatal("candidate-free read reached a dependency", rows, err, native.Gets-before)
	}
}
