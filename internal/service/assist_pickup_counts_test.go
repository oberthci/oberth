package service_test

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRefusedFixAfterPickupDoesNotCount(t *testing.T) {
	f, _ := pickupReadFixture(t)
	pickUpList(t, f)
	refusal := publicerr.New(publicerr.InvalidTransition, "fix refused", "Push for a full run.", nil)
	f.holds.Preflight = func() error { return refusal }
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
	if _, err = execute(t.Context(), call, err); !errors.Is(err, refusal) {
		t.Fatal(err)
	}
	abandon, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{Category: "outside-container", ID: runID, Reason: "cannot fix live"})
	if _, err = execute(t.Context(), abandon, err); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	out, err := execute(t.Context(), get, err)
	if err != nil || out.AssistCount != 0 || len(out.AssistCycles) != 1 || out.AssistCycles[0].Actor != "" || out.AssistCycles[0].Outcome != "abandoned" {
		t.Fatal("refused fix counted or lost pickup history", out, err)
	}
	if out.Steps[0].AssistCount != 0 || out.Steps[0].AssistState != "gave-up" || out.AssistanceExclusion.Reason == "" {
		t.Fatal("zero interventions lost the wrench or evidence exclusion", out)
	}
}

func TestPickupPagesUseSequenceInsteadOfInterventionCount(t *testing.T) {
	f, h := pickupReadFixture(t)
	for generation := int64(1); generation <= 3; generation++ {
		h.Generation = generation
		f.holds.setLive(runID, []model.LiveHold{h})
		pickUpList(t, f)
		abandon, err := f.s.PrepareRunHoldAbandon(t.Context(), workerCaller(), apicontract.RunHoldAbandonArgs{Category: "outside-container", ID: runID})
		if _, err = execute(t.Context(), abandon, err); err != nil {
			t.Fatal(err)
		}
	}
	for after := int64(0); after < 3; after++ {
		get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistAfter: after, AssistLimit: 1})
		out, err := execute(t.Context(), get, err)
		if err != nil || out.AssistCount != 0 || len(out.AssistCycles) != 1 || out.AssistCycles[0].Sequence != after+1 {
			t.Fatal("pickup page lost history or invented interventions", out, err)
		}
		if (out.NextAssistAfter != nil) != (after < 2) {
			t.Fatal("pickup page cursor used the intervention count", out)
		}
		if out.NextAssistAfter != nil && *out.NextAssistAfter != after+1 {
			t.Fatal("pickup page cursor used the intervention count", out)
		}
	}
}
