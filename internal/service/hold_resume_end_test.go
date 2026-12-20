package service_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// Only the caller that was told of the resume goes without its end. Participants
// merge a caller without a label into a labelled one, and keep refused attempts.
func TestResumeEndReachesAllButItsCaller(t *testing.T) {
	lane, other, plain := holdHelper("lane", "box"), holdHelper("other", "box"), holdHelper("", "box")
	for _, tc := range []struct {
		name   string
		before func(*testing.T, *fixture, model.LiveHold)
		caller apicontract.Caller
		others []apicontract.Caller
	}{
		{"no label after a labelled claim", claimAs(lane), plain, []apicontract.Caller{lane}},
		{"label after a claim without one", claimAs(plain), lane, []apicontract.Caller{plain, holdHelper("lane", "laptop")}},
		{"both were refused before", refuseAs(lane, other), lane, []apicontract.Caller{other}},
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
				checkResumeEndReaders(t, f, tc.caller, tc.others)
			})
		})
	}
}

// The first caller's reply was lost. The second finds that rerun running.
func TestResumeEndReachesCallerWithLostReply(t *testing.T) {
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
		checkResumeEndReaders(t, f, second, []apicontract.Caller{first})
	})
}

func checkResumeEndReaders(t *testing.T, f *fixture, resumer apicontract.Caller, others []apicontract.Caller) {
	t.Helper()
	f.holds.setLive(runID, nil)
	q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
	if out := readSiblingWait(t, f, resumer, q); !out.TimedOut || out.HasHoldNotice() {
		t.Error("the resumer was told of its own resume", out)
	}
	if own := readSiblingTask(t, f, resumer, ""); own.Status != "working" {
		t.Error("the resumer's Task ended on its own resume", own)
	}
	for _, c := range others {
		requireOneHoldEnd(t, readSiblingWait(t, f, c, q), "resumed")
		out := observationPayload[apicontract.WaitResult](t, readSiblingTask(t, f, c, ""))
		requireOneHoldEnd(t, out, "resumed")
		if out.HoldEnds[0].Answered != nil {
			t.Error("the answer shows the journal's caller", out.HoldEnds[0].Answered)
		}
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
