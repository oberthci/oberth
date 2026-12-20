package service_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestRefusedFixAfterPickupKeepsCount(t *testing.T) {
	f, _ := pickupReadFixture(t)
	claimCurrentHold(t, f)
	refusal := publicerr.New(publicerr.InvalidTransition, "fix refused", "Push for a full run.", nil)
	f.holds.Preflight = func() error { return refusal }
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
	if _, err = execute(t.Context(), call, err); !errors.Is(err, refusal) {
		t.Fatal(err)
	}
	abandon, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{Category: "outside-container", ID: runID, Reason: "cannot fix live"})
	if _, err = execute(t.Context(), abandon, err); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	out, err := execute(t.Context(), get, err)
	if err != nil || out.AssistCount != 1 || len(out.AssistCycles) != 1 || out.AssistCycles[0].Actor != caller().Identity || out.AssistCycles[0].Outcome != "released" || out.AssistCycles[0].Cause != "cannot fix live" {
		t.Fatal("refused fix counted or lost pickup history", out, err)
	}
	if out.Steps[0].AssistCount != 1 || out.Steps[0].AssistState != "released" || out.AssistanceExclusion.Reason == "" {
		t.Fatal("pickup lost the wrench or evidence exclusion", out)
	}
	assertAssistWireDetail(t, out, "held, claimed by worker, released without a patch")
	assertAssistWireDetail(t, out.Steps[0], "held, claimed by worker, released without a patch")
}

func TestPickupPagesUseSequence(t *testing.T) {
	f, h := pickupReadFixture(t)
	for generation := int64(1); generation <= 3; generation++ {
		h.Generation = generation
		f.holds.setLive(runID, []model.LiveHold{h})
		claimCurrentHold(t, f)
		abandon, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{Category: "outside-container", ID: runID})
		if _, err = execute(t.Context(), abandon, err); err != nil {
			t.Fatal(err)
		}
	}
	for after := int64(0); after < 3; after++ {
		get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistAfter: after, AssistLimit: 1})
		out, err := execute(t.Context(), get, err)
		if err != nil || out.AssistCount != 3 || len(out.AssistCycles) != 1 || out.AssistCycles[0].Sequence != after+1 {
			t.Fatal("pickup page lost history or count", out, err)
		}
		if (out.NextAssistAfter != nil) != (after < 2) {
			t.Fatal("pickup page cursor used the intervention count", out)
		}
		if out.NextAssistAfter != nil && *out.NextAssistAfter != after+1 {
			t.Fatal("pickup page cursor used the intervention count", out)
		}
	}
}

func TestAssistDetailSurvivesOlderCyclePages(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	claim, err := f.s.PrepareRunHoldClaim(t.Context(), holdWorker(), apicontract.RunHoldClaimArgs{Agent: "repair-agent", ID: runID, Step: h.Step, HoldGeneration: h.Generation})
	if _, err = execute(t.Context(), claim, err); err != nil {
		t.Fatal(err)
	}
	writeAssistDetailFixture(t, db, h, stateport.AssistCycleChange{Operation: "abandon"})
	assertAssistListAndPage(t, f, "", "open")
	writeAssistDetailFixture(t, db, h, stateport.AssistCycleChange{Operation: "abandon_ack"})
	f.holds.setLive(runID, nil)
	assertAssistListAndPage(t, f, "held, claimed by repair-agent, released without a patch", stepmodel.HoldReleased)
	edited := &model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64), Size: 1, Files: []string{"fixture.txt"}}
	empty := &model.AssistPatch{State: "sealed", Digest: strings.Repeat("b", 64)}
	for _, tc := range []struct {
		outcome, text string
		exit          int
		patch         *model.AssistPatch
	}{
		{"failed", "patched and resumed, failed again", 7, edited},
		{"passed", "patched and resumed, passed", 0, edited},
		{"failed", "resumed without a patch, failed again", 7, empty},
		{"passed", "resumed without a patch, passed", 0, empty},
	} {
		h.Generation++
		writeAssistDetailFixture(t, db, h, stateport.AssistCycleChange{Operation: "claim"})
		writeAssistDetailFixture(t, db, h, stateport.AssistCycleChange{Operation: "checkpoint", Patch: tc.patch})
		writeAssistDetailFixture(t, db, h, stateport.AssistCycleChange{Operation: "resume"})
		writeAssistDetailFixture(t, db, h, stateport.AssistCycleChange{Operation: "finish", Outcome: tc.outcome, Exit: &tc.exit})
		assertAssistListAndPage(t, f, tc.text, stepmodel.HoldReleased)
	}
}

func writeAssistDetailFixture(t *testing.T, db *store.Store, h model.LiveHold, change stateport.AssistCycleChange) {
	t.Helper()
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	change.NativeUID, change.Generation = r.Origin.NativeUID(), h.Generation
	q := stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Cycle: &change}
	if err = db.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(change.Operation, err)
	}
}

func assertAssistListAndPage(t *testing.T, f *fixture, want, firstOutcome string) {
	t.Helper()
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, StepLimit: 1, AssistLimit: 1})
	detail, err := execute(t.Context(), get, err)
	if err != nil || len(detail.Steps) != 1 || len(detail.AssistCycles) != 1 || detail.AssistCycles[0].Outcome != firstOutcome {
		t.Fatal(detail, err)
	}
	assertAssistWireDetail(t, detail, want)
	assertAssistWireDetail(t, detail.Steps[0], want)
	list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	assertAssistWireDetail(t, page.Runs[0], want)
}

func assertAssistWireDetail(t *testing.T, value any, want string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Detail string `json:"assist_detail"`
	}
	if err = json.Unmarshal(raw, &got); err != nil || got.Detail != want {
		t.Fatalf("assist detail %q, want %q (%v)", got.Detail, want, err)
	}
}
