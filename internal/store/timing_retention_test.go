package store

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingRetentionExpiresOnlyOldTerminalReceipts(t *testing.T) {
	for _, tc := range []struct {
		id     string
		status stepmodel.RunStatus
		age    time.Duration
		remove bool
	}{
		{"passed", stepmodel.RunPassed, nativeTimingRetention + time.Second, true},
		{"failed", stepmodel.RunFailed, nativeTimingRetention + time.Second, true},
		{"cancelled", stepmodel.RunCancelled, nativeTimingRetention + time.Second, true},
		{"boundary", stepmodel.RunPassed, nativeTimingRetention, false},
		{"recent", stepmodel.RunPassed, time.Hour, false},
		{"active", stepmodel.RunRunning, nativeTimingRetention + time.Hour, false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now.Add(-tc.age) }
			r := timingRun(t, s, tc.id)
			v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
			batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{"build": v}, Details: []stateport.NativeDetail{stateport.BoundNativeDetail("private diagnostic")}}
			requireOK(t, s.SaveNativeTiming(t.Context(), batch))
			if tc.status != stepmodel.RunRunning {
				requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: tc.status}))
			}
			s.options.Clock = func() time.Time { return now }
			before, err := s.Run(t.Context(), r.ID)
			requireOK(t, err)
			head := independentHead(t, s.readers)
			requireOK(t, s.RetainNativeTiming(t.Context()))
			var count int
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing WHERE run_id=?`, r.ID).Scan(&count))
			want := 3
			if tc.remove {
				want = 0
			}
			if count != want {
				t.Fatalf("timing rows=%d, want %d", count, want)
			}
			after, err := s.Run(t.Context(), r.ID)
			requireOK(t, err)
			if !reflect.DeepEqual(before, after) || independentHead(t, s.readers) != head {
				t.Fatal("observational expiry changed durable run or audit")
			}
			if tc.remove {
				assertTimingDoesNotResurrect(t, s, batch)
			}
		})
	}
}

func assertTimingDoesNotResurrect(t *testing.T, s *Store, batch stateport.NativeTimingBatch) {
	t.Helper()
	page, err := s.RunTiming(t.Context(), batch.RunID, []string{"build"})
	requireOK(t, err)
	if page.Workflow.WorkflowUID != "" || len(page.Steps) != 0 {
		t.Fatal("expired page retained receipts", page)
	}
	// A delayed collector must not resurrect any expired row kind.
	batch.Workflow.Sequence++
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing WHERE run_id=?`, batch.RunID).Scan(&count))
	if count != 0 {
		t.Fatal("late timing batch resurrected expired rows", count)
	}
}

func TestNativeTimingRetentionBatchesReleaseWriter(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "batch")
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	b := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{}}
	for i := range 1024 {
		b.Steps[fmt.Sprintf("step-%04d", i)] = v
	}
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	now := s.options.Clock().Add(nativeTimingRetention + time.Second)
	s.options.Clock = func() time.Time { return now }
	second, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, second.Close()) }()
	count, err := s.pruneNativeTiming(t.Context(), r.ID, s.nativeTimingCutoff())
	requireOK(t, err)
	if count != 512 {
		t.Fatal("unbounded timing batch", count)
	}
	_, err = second.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "write between timing batches"})
	requireOK(t, err)
	requireOK(t, s.RetainNativeTiming(t.Context()))
	var left int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing`).Scan(&left))
	if left != 0 {
		t.Fatal("maintenance stopped before the final timing batch", left)
	}
	plan := queryPlan(t, s, strings.NewReplacer("$after", "'batch'", "$before", "'2026-01-01'").Replace(nextNativeTimingRunSQL))
	if !strings.Contains(plan, "SEARCH t USING PRIMARY KEY") {
		t.Fatal("timing retention scans lifetime rows", plan)
	}
}

func TestNativeTimingRetentionRechecksStaleCandidate(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "stale")
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: v}))
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	now := s.options.Clock().Add(nativeTimingRetention + time.Hour)
	s.options.Clock = func() time.Time { return now }
	var id string
	var expired bool
	requireOK(t, s.readers.QueryRowContext(t.Context(), nextNativeTimingRunSQL, sql.Named("after", ""), sql.Named("before", s.nativeTimingCutoff())).Scan(&id, &expired))
	if !expired || id != r.ID {
		t.Fatal("fixture did not select expired candidate", id, expired)
	}
	// The candidate snapshot is advisory; the current completion time owns expiry.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.finished_at',?) WHERE id=?`, now.UTC().Format(time.RFC3339Nano), r.ID)
	requireOK(t, err)
	count, err := s.pruneNativeTiming(t.Context(), id, s.nativeTimingCutoff())
	requireOK(t, err)
	if count != 0 {
		t.Fatal("stale candidate deleted current timing", count)
	}
	timing, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	if timing.WorkflowUID != v.WorkflowUID {
		t.Fatal("stale candidate erased receipt", timing)
	}
}

func TestNativeTimingRetentionWriterWaitDoesNotResurrectExpiredRows(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "queued-writer")
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	b := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{"build": v}, Details: []stateport.NativeDetail{stateport.BoundNativeDetail("diagnostic")}}
	requireOK(t, s.SaveNativeTiming(t.Context(), b))
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	finished := s.options.Clock()
	var now atomic.Value
	now.Store(finished.Add(nativeTimingRetention - time.Second))
	opts := s.options
	opts.Clock = func() time.Time { return now.Load().(time.Time) }
	other, err := Open(t.Context(), s.path, opts)
	requireOK(t, err)
	defer func() { requireOK(t, other.Close()) }()
	sampled := make(chan struct{})
	var once atomic.Bool
	s.options.Clock = func() time.Time {
		at := now.Load().(time.Time)
		if once.CompareAndSwap(false, true) {
			close(sampled)
		}
		return at
	}
	// An independent handle can perform maintenance while this handle's writer is occupied.
	s.writes <- struct{}{}
	held := true
	defer func() {
		if held {
			<-s.writes
		}
	}()
	done := make(chan error, 1)
	b.Workflow.Sequence++
	go func() { done <- s.SaveNativeTiming(t.Context(), b) }()
	select {
	case <-sampled:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not start")
	}
	now.Store(finished.Add(nativeTimingRetention + time.Second))
	requireOK(t, other.RetainNativeTiming(t.Context()))
	var count int
	requireOK(t, other.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing WHERE run_id=?`, r.ID).Scan(&count))
	if count != 0 {
		t.Fatalf("maintenance did not remove rows: %d", count)
	}
	<-s.writes
	held = false
	requireOK(t, <-done)
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing WHERE run_id=?`, r.ID).Scan(&count))
	if count != 0 {
		t.Fatalf("queued timing writer resurrected %d expired rows", count)
	}
}
