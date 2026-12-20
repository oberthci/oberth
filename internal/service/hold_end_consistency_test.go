package service_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func readHoldRun(t *testing.T, f *fixture) apicontract.RunRecord {
	t.Helper()
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	view, err := execute(t.Context(), get, err)
	if err != nil || len(view.Steps) < 1 {
		t.Fatal("hold run view missing", err)
	}
	return view
}
func readHoldTotals(t *testing.T, f *fixture) model.AssistStatsCounts {
	t.Helper()
	f.offset.Add(int64(time.Minute))
	q, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{Since: "7d", View: "full"})
	stats, err := execute(t.Context(), q, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats.Totals
}

type releaseRetryCase struct {
	name, category, reason, retryCategory, retryReason string
	claim                                              bool
}

func TestPendingReleaseIsNotAnEnding(t *testing.T) {
	for _, tc := range []releaseRetryCase{
		{"claimed", "other", "first", "other", "second", true},
		{"unclaimed", "logs", "", "infra", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) { checkReleaseRetryEnding(t, tc) })
	}
}

func checkReleaseRetryEnding(t *testing.T, tc releaseRetryCase) {
	t.Helper()
	f, db, h := endingFixture(t)
	if tc.claim {
		if _, err := claimHold(t, f, holdWorker(), nil); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("helper unavailable")
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { return failure }
	if err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: tc.category, Reason: tc.reason}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	f.restart(t)
	page := participationPage(t, t.Context(), f)
	view := readHoldRun(t, f)
	stats := readHoldTotals(t, f)
	if len(page.Holds) != 1 || page.Holds[0].Reason != model.HoldReleasePendingReason || len(page.HoldEnds) != 0 {
		t.Fatal("pending guidance or journal", page)
	}
	if view.Steps[0].AssistState == "released" || len(view.AssistCycles) != 0 && view.AssistCycles[0].Outcome == "released" || stats.ReleasedHolds != 0 {
		t.Error("counted an unconfirmed release", view.AssistCycles, stats.ReleasedHolds)
	}
	f.offset.Store(int64(2 * time.Minute))
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { f.holds.setLive(runID, nil); return nil }
	if err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: tc.retryCategory, Reason: tc.retryReason}); err != nil {
		t.Fatal(err)
	}
	checkReleaseConfirmation(t, f, tc)
	checkReleaseRetryAudit(t, db, tc)
}

func endingFixture(t *testing.T) (*fixture, *store.Store, model.LiveHold) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	return f, db, h
}

func releaseEnding(t *testing.T, f *fixture, q apicontract.RunHoldReleaseArgs) error {
	t.Helper()
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
	_, err = execute(t.Context(), call, err)
	return err
}

func checkReleaseRetryAudit(t *testing.T, db *store.Store, tc releaseRetryCase) {
	t.Helper()
	rows, _, err := db.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ResourceID != runID || row.Action != "run.assist" {
			continue
		}
		var a stateport.HoldAudit
		if err := json.Unmarshal([]byte(row.Details), &a); err != nil {
			t.Fatal(err)
		}
		if a.Cycle != nil && a.Cycle.Operation == "abandon_ack" && a.Category == tc.retryCategory && a.Reason == tc.retryReason {
			return
		}
	}
	t.Error("missing the acknowledged retry audit")
}

func checkReleaseConfirmation(t *testing.T, f *fixture, tc releaseRetryCase) {
	t.Helper()
	page := participationPage(t, t.Context(), f)
	view := readHoldRun(t, f)
	stats := readHoldTotals(t, f)
	category, reason := tc.category, tc.reason
	wantStat := category
	if category == "other" {
		wantStat += ": " + reason
	}
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Category != category || page.HoldEnds[0].Reason != reason {
		t.Error("release lost first intent", page)
	}
	if view.Steps[0].AssistState != "released" {
		t.Error("missing confirmed release", view.Steps)
	}
	if tc.claim {
		checkReleaseCycle(t, view, tc)
	}
	if stats.ReleasedHolds != 1 || len(stats.ReleaseReasons) != 1 || stats.ReleaseReasons[0] != (model.AssistReasonCount{Reason: wantStat, Count: 1}) {
		t.Error("release total lost first intent", stats.ReleasedHolds, stats.ReleaseReasons)
	}
}

func checkReleaseCycle(t *testing.T, view apicontract.RunRecord, tc releaseRetryCase) {
	t.Helper()
	if len(view.AssistCycles) != 1 {
		t.Fatal("missing release cycle", view.AssistCycles)
	}
	cycle := view.AssistCycles[0]
	if cycle.Outcome != "released" || cycle.Cause != cmp.Or(tc.reason, tc.category) {
		t.Error("release cycle lost first intent", cycle)
	}
}

func TestResumedHoldSurvivesLaterRunOutcome(t *testing.T) {
	for _, state := range []string{"lost", "unknown", "cancelled", "expired"} {
		t.Run(state, func(t *testing.T) { checkResumedHoldEnding(t, state) })
	}
}

func checkResumedHoldEnding(t *testing.T, state string) {
	t.Helper()
	f, db, h := endingFixture(t)
	endHoldAction(t, f, h, "resumed")
	first := participationPage(t, t.Context(), f)
	if len(first.HoldEnds) != 1 {
		t.Fatal("missing initial resume receipt", first)
	}
	f.holds.setLive(runID, nil)
	h.State = state
	observeLaterHoldOutcome(t, f, db, h)
	page := participationPage(t, t.Context(), f)
	view := readHoldRun(t, f)
	stats := readHoldTotals(t, f)
	if len(page.HoldEnds) != 1 || len(view.AssistCycles) != 1 {
		t.Fatal("missing receipt or cycle")
	}
	end := page.HoldEnds[0]
	checkResumedHoldProjections(t, end, view, stats)
	if page.HoldEndCursor != first.HoldEndCursor || !end.At.Equal(first.HoldEnds[0].At) {
		t.Fatal("resume receipt moved", first, page)
	}
	checkHoldEndEventWord(t, f, h.Generation, "resumed")
}

func checkResumedHoldProjections(t *testing.T, end model.HoldEnd, view apicontract.RunRecord, stats model.AssistStatsCounts) {
	t.Helper()
	if end.Outcome != "resumed" || view.Steps[0].AssistState != "resumed" || view.AssistCycles[0].Outcome != "resumed" {
		t.Error("same generation disagrees", end.Outcome, view.Steps[0].AssistState, view.AssistCycles[0].Outcome)
	}
	if stats.HoldsResumed != 1 || stats.ExpiredHolds != 0 || stats.CancelledWhileHeld != 0 || stats.HoldsPassed != 0 || stats.HoldsFailed != 0 {
		t.Error("resume totals acquired a second ending", stats)
	}
}

func observeLaterHoldOutcome(t *testing.T, f *fixture, db *store.Store, h model.LiveHold) {
	t.Helper()
	if h.State == "cancelled" {
		r, err := db.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: runID, Revision: r.Revision}); err != nil {
			t.Fatal(err)
		}
		return
	}
	h.Actionable = false
	if h.State == "lost" {
		h.PodUID, h.Generation = "", 0
	}
	if h.State == "expired" {
		h.ClockReason = "native deadline"
	}
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
}

func TestResumeWithoutDispatchHasNoEnding(t *testing.T) {
	f, _, h := endingFixture(t)
	failure := errors.New("transport unavailable")
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		return failure
	}
	call, err := f.s.PrepareRunResume(t.Context(), holdWorker(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	if _, err = execute(t.Context(), call, err); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	page := participationPage(t, t.Context(), f)
	view := readHoldRun(t, f)
	stats := readHoldTotals(t, f)
	if len(view.AssistCycles) != 1 {
		t.Fatal("missing cycle")
	}
	t.Logf("live=%d ends=%d step=%q cycle=%q holds_resumed=%d", len(page.Holds), len(page.HoldEnds), view.Steps[0].AssistState, view.AssistCycles[0].Outcome, stats.HoldsResumed)
	if len(page.HoldEnds) != 0 || len(page.Holds) != 1 || view.Steps[0].AssistState != "" || view.AssistCycles[0].Outcome != "open" || stats.HoldsResumed != 0 {
		t.Error("no dispatch counted as resume")
	}
}

// Commit cancellation after the counts snapshot and before the cycle page.
type cancelAfterHoldCounts struct {
	service.HoldStore
	f *fixture
}

func (s cancelAfterHoldCounts) HoldCounts(ctx context.Context, id string) (*model.HoldCounts, error) {
	counts, err := s.HoldStore.HoldCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	return counts, cancelEndingRun(ctx, s.f)
}

func TestHoldCancelledBetweenDetailReads(t *testing.T) {
	for _, backend := range []string{"sqlite", "fake"} {
		t.Run(backend, func(t *testing.T) {
			f, h := unopenedHoldFixture(t, backend)
			observeEndingHold(t, f, h)
			claimEndingHold(t, f)
			f.c.HoldStore = cancelAfterHoldCounts{HoldStore: f.c.HoldStore, f: f}
			f.restart(t)
			view := readHoldRun(t, f)
			if view.HoldCounts == nil || len(view.AssistCycles) != 1 {
				t.Fatal("expected counts and one cycle")
			}
			step, cycle := view.Steps[0].AssistState, view.AssistCycles[0].Outcome
			if step != "cancelled" || cycle != step {
				t.Errorf("step = %q, cycle = %q, want both cancelled", step, cycle)
			}
		})
	}
}
