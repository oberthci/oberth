package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func namedHoldFixture(t *testing.T) (*fixture, model.LiveHold) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(runID)
	h.Step, h.PatchOnly = "[0].verify", true
	r.Admission.Plan.Entries[0].Path, r.Admission.Plan.Entries[0].Name = h.Step, "verify"
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: h.Step}
	f.store.native.SeedRun(r)
	steps, err := f.store.native.Steps(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	steps[0].Path, steps[0].Name = h.Step, "verify"
	f.store.native.SeedSteps(runID, steps)
	f.holds.setLive(runID, []model.LiveHold{h})
	return f, h
}

func checkNamedHoldHeader(t *testing.T, got apicontract.RunRecord, h model.LiveHold) {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Header struct {
			Reason, Step string
			StepName     string `json:"step_name"`
		} `json:"assistance_header"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || wire.Header.Reason != model.AssistanceHeld || wire.Header.Step != h.Step || wire.Header.StepName != "verify" {
		t.Fatalf("header lost its display name or selector: %s (%v)", raw, err)
	}
	if len(got.Holds) != 1 || got.Holds[0].Step != h.Step || !got.Holds[0].PatchOnly {
		t.Fatal("display changed the hold selector", got.Holds)
	}
}

func TestActionableHoldHeaderNameBeforePagination(t *testing.T) {
	for _, offset := range []int{0, 1} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			f, h := namedHoldFixture(t)
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: offset, Limit: 1})
			if err != nil {
				t.Fatal(err)
			}
			checkNamedHoldHeader(t, got, h)
			if got.AssistanceExclusion != (model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: h.Step}) {
				t.Fatal("display changed frozen identity", got.AssistanceExclusion)
			}
			for _, held := range []bool{false, true} {
				page, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: held})
				if err != nil || len(page.Runs) != 1 {
					t.Fatal("list lost held run", page, err)
				}
				checkNamedHoldHeader(t, page.Runs[0], h)
			}
		})
	}
}

func TestActionableHoldHeaderSelectorExecAndResume(t *testing.T) {
	for _, action := range []string{"exec", "resume"} {
		t.Run(action, func(t *testing.T) {
			f, h := namedHoldFixture(t)
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil {
				t.Fatal(err)
			}
			checkNamedHoldHeader(t, got, h)
			selected := false
			f.holds.Execute = func(_ context.Context, _ stateport.Run, held model.LiveHold, q apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
				selected = held.Step == h.Step && q.Step == h.Step && held.PodUID == h.PodUID
				return apicontract.ExecResult{}, nil
			}
			f.holds.ResumeFunc = func(_ context.Context, _ stateport.Run, held model.LiveHold, _ service.HoldResumption) error {
				selected = held.Step == h.Step && held.PodUID == h.PodUID
				return nil
			}
			if action == "exec" {
				call, prepareErr := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: got.Holds[0].Step, Argv: []string{"true"}})
				_, err = execute(t.Context(), call, prepareErr)
			} else {
				call, prepareErr := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: got.Holds[0].Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
				_, err = execute(t.Context(), call, prepareErr)
			}
			if err != nil || !selected {
				t.Fatal("shown selector did not reach the held Pod", selected, err)
			}
		})
	}
}

func TestActionableHoldHeaderListReportsStepReadFailure(t *testing.T) {
	f, _ := namedHoldFixture(t)
	cause := errors.New("step reader unavailable")
	before := f.store.native.Before
	f.store.native.Before = func(name string, write bool) error {
		if name == "Steps" {
			return cause
		}
		return before(name, write)
	}
	_, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if !errors.Is(err, cause) {
		t.Fatal("step read failure became a misleading header", err)
	}
}
