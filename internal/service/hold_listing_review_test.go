package service_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestReviewUnrequestedRunNeverListsHolds(t *testing.T) {
	t.Parallel()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.AssistRequested = false
	f.store.native.SeedRun(r)
	calls := 0
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		calls++
		return []model.LiveHold{fixtureHold(runID)}, nil
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	out, err := call(t.Context())
	if err != nil || len(out.Holds) != 0 || calls != 0 {
		t.Fatal(out, err, calls)
	}
}
func TestReviewHeldListWindowAndPerRunFailure(t *testing.T) {
	t.Parallel()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	old := r.Clone()
	old.ID = "old-run"
	old.Sequence = 0
	old.Status = stepmodel.RunFailed
	ended := at().Add(-5 * time.Hour)
	old.FinishedAt = &ended
	f.store.native.SeedRun(old)
	unreadable := r.Clone()
	unreadable.ID = "unreadable-run"
	unreadable.Sequence = 0
	f.store.native.SeedRun(unreadable)
	seen := map[string]bool{}
	f.holds.Listing = func(_ context.Context, row stateport.Run) ([]model.LiveHold, error) {
		seen[row.ID] = true
		if row.ID == unreadable.ID {
			return nil, errors.New("native unavailable")
		}
		return []model.LiveHold{fixtureHold(row.ID)}, nil
	}
	out, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: true, Limit: 50})
	// Compare hold observations by run ID.
	reasons := map[string]string{}
	for _, run := range out.Runs {
		reasons[run.ID] = run.DisplayReason
	}
	reason, listed := reasons[unreadable.ID]
	_, current := reasons[runID]
	if err != nil || len(out.Runs) != 2 || !listed || reason != "hold state unknown" || !current || seen[old.ID] || !seen[unreadable.ID] {
		t.Fatal(out, err, seen)
	}
}
func TestReviewHeldListWindowBoundary(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		status stepmodel.RunStatus
		age    time.Duration
		want   int
	}{{stepmodel.RunFailed, 4*time.Hour + time.Minute, 1}, {stepmodel.RunFailed, 4*time.Hour + time.Minute + time.Nanosecond, 0}, {stepmodel.RunRunning, 5 * time.Hour, 1}} {
		f := heldFixture(t)
		r, err := f.store.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		r.Status = test.status
		end := at().Add(-test.age)
		r.FinishedAt = &end
		f.store.native.SeedRun(r)
		out, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: true, Limit: 50})
		if err != nil || len(out.Runs) != test.want {
			t.Fatal(test, out, err)
		}
	}
}

func TestHoldObservationReportsIncompleteLiveRead(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprint("availability_unknown=", unknown), func(t *testing.T) {
			f, db, _, _ := realNoticeFixture(t)
			r, err := db.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "uid"}}
			if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: caller().Identity}, binding); err != nil {
				t.Fatal(err)
			}
			f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
				if unknown {
					h := fixtureHold(runID)
					h.AvailabilityUnknown = true
					return []model.LiveHold{h}, nil
				}
				return nil, errors.New("native read unavailable")
			}
			v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
			if got := readObservation(t, f, v.TaskID); got.Status != "working" {
				t.Fatal("incomplete live read ended a healthy wait", got.Status)
			}
			f.offset.Store(int64(time.Second))
			out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, v.TaskID))
			if !out.SnapshotNeeded || out.HoldsDrained {
				t.Fatal("incomplete live read certified completion", out)
			}
		})
	}
}
