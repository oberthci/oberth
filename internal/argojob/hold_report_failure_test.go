package argojob_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestHoldReportFailureDoesNotBlockNativeProgress(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	f.config.Cache.(*fake.Cache).PodObjects = nil
	writes := 0
	owner := f.config.Runs.(*statefake.Runs)
	f.config.Progress = &progressProbe{Runs: owner, save: func(ctx context.Context, id string, p stateport.Progress) error {
		writes++
		return owner.SaveProgress(ctx, id, p)
	}}
	reports := map[string]int{}
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		reports[h.NodeID]++
		return errors.New("hold result write unavailable")
	}
	e := argojob.New(f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
	steps, err := f.config.Runs.Steps(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if len(steps) == 0 || writes == 0 {
		t.Fatal("hold result refusal blocked native step progress")
	}
	if reports[f.request.Hold.NodeID] != 1 || reports[second.NodeID] != 1 {
		t.Fatal("one hold refusal blocked another hold's report", reports)
	}
}
