package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// A resume ends nothing yet. Its result is news to everybody, also to the caller
// that resumed, under any label.
func TestResumeResultReachesEveryReader(t *testing.T) {
	lane, other, plain := holdHelper("lane", "box"), holdHelper("other", "box"), holdHelper("", "box")
	for _, tc := range []struct {
		name   string
		before func(*testing.T, *fixture, model.LiveHold)
		caller apicontract.Caller
	}{
		{"no label after a labelled claim", claimAs(lane), plain},
		{"label after a claim without one", claimAs(plain), lane},
		{"both were refused before", refuseAs(lane, other), lane},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, h := observationHoldFixture(t)
				h.RemainingMS, h.OpenBy = 1200000, at().Add(20*time.Minute)
				f.holds.setLive(runID, []model.LiveHold{h})
				tc.before(t, f, h)
				if err := resumeHoldAction(t.Context(), f, h, tc.caller); err != nil {
					t.Fatal(err)
				}
				checkResumeResultReaders(t, f, h, []apicontract.Caller{lane, other, plain, holdHelper("lane", "laptop")})
			})
		})
	}
}

// The first caller's reply was lost. The second finds that rerun running.
func TestResumeResultReachesCallerWithLostReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := observationHoldFixture(t)
		first, second := holdHelper("lane", "box"), holdHelper("other", "box")
		if err := brokenResumeAs(t, f, h, first); err == nil {
			t.Fatal("lost dispatch reply reported success")
		}
		f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
			_, err := q.BeforeResume(ctx)
			return err
		}
		if err := callResume(t, f, h, second); err != nil {
			t.Fatal(err)
		}
		checkResumeResultReaders(t, f, h, []apicontract.Caller{first, second})
	})
}

func checkResumeResultReaders(t *testing.T, f *fixture, h model.LiveHold, callers []apicontract.Caller) {
	t.Helper()
	q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
	f.holds.setLive(runID, nil)
	for _, c := range callers {
		if out := readSiblingWait(t, f, c, q); !out.TimedOut || out.HasHoldNotice() {
			t.Error("a resume without a result was news", c.Agent, out)
		}
		if own := readSiblingTask(t, f, c, ""); own.Status != "working" {
			t.Error("a resume without a result ended a Task", c.Agent, own)
		}
	}
	observeResult(t, f, h, "passed")
	for _, c := range callers {
		requireOneHoldEnd(t, readSiblingWait(t, f, c, q), "resumed, passed")
		requireOneHoldEnd(t, observationPayload[apicontract.WaitResult](t, readSiblingTask(t, f, c, "")), "resumed, passed")
	}
}

// observeResult reports the helper's saved receipt for the hold's open cycle.
func observeResult(t *testing.T, f *fixture, h model.LiveHold, outcome string) {
	t.Helper()
	cycle, err := f.c.HoldStore.OpenAssistCycle(t.Context(), h.RunID, h.NodeID)
	if err != nil || cycle.Sequence == 0 {
		t.Fatal("no open cycle", cycle, err)
	}
	receipt := model.HoldResult{Generation: h.Generation, OperationID: fmt.Sprintf("cycle-%d", cycle.Sequence), Outcome: outcome}
	if outcome == "failed" {
		receipt.ExitCode = 7
	}
	h.State, h.Actionable, h.Results = outcome, false, append(h.Results, receipt)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
}

func holdHelper(label, host string) apicontract.Caller {
	c := holdWorker()
	c.Agent, c.Host = label, host
	return c
}

func claimAs(c apicontract.Caller) func(*testing.T, *fixture, model.LiveHold) {
	return func(t *testing.T, f *fixture, h model.LiveHold) {
		t.Helper()
		call, err := f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation, ExpectS: new(int64(60))})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
		f.offset.Add(int64(time.Minute))
	}
}

func refuseAs(callers ...apicontract.Caller) func(*testing.T, *fixture, model.LiveHold) {
	return func(t *testing.T, f *fixture, h model.LiveHold) {
		t.Helper()
		for _, c := range callers {
			if err := brokenResumeAs(t, f, h, c); err == nil {
				t.Fatal("refused resume reported success")
			}
			f.offset.Add(int64(time.Minute))
		}
	}
}

func brokenResumeAs(t *testing.T, f *fixture, h model.LiveHold, c apicontract.Caller) error {
	t.Helper()
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		if err := q.BeforeDispatch(ctx); err != nil {
			return err
		}
		return errors.New("no confirmed dispatch")
	}
	return callResume(t, f, h, c)
}

func callResume(t *testing.T, f *fixture, h model.LiveHold, c apicontract.Caller) error {
	t.Helper()
	call, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	_, err = execute(t.Context(), call, err)
	return err
}
