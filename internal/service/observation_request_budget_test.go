package service_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type taskBudgetRuns struct {
	service.RunStore
	delay time.Duration
	calls int
}

func (r *taskBudgetRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	r.calls++
	if r.calls == 1 {
		<-time.NewTimer(r.delay).C
	}
	return r.RunStore.Run(ctx, id)
}

func TestTaskWaitUsesRemainingRequestBudget(t *testing.T) {
	for _, change := range []bool{false, true} {
		t.Run(map[bool]string{false: "quiet", true: "change"}[change], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTaskWaitRequestBudget(t, change) })
		})
	}
}

func checkTaskWaitRequestBudget(t *testing.T, change bool) {
	t.Helper()

	f, db, _, _ := realNoticeFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	runs := &taskBudgetRuns{RunStore: db, delay: 6 * time.Second}
	f.c.Runs = runs
	f.restart(t)
	start := rvNow()
	done := make(chan apicontract.Task, 1)
	go func() {
		out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	<-time.NewTimer(7 * time.Second).C
	synctest.Wait()
	initial := runs.calls
	if initial == 0 {
		t.Fatal("initial evaluation missing")
	}
	if change {
		if err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID}, Dedupe: "budget-wake"}}); err != nil {
			t.Fatal(err)
		}
	}
	out := <-done
	if elapsed := rvNow().Sub(start); elapsed != 9900*time.Millisecond || out.Status != "working" {
		t.Fatalf("request returned at %s: %s", elapsed, out.Status)
	}
	if !change && runs.calls != initial {
		t.Fatal("quiet expiry evaluated again", initial, runs.calls)
	}
	if change && runs.calls <= initial {
		t.Fatal("scoped change was not evaluated")
	}
}

func TestTaskWaitDefersLateChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := latencyFixture(t)
		start := rvNow()
		f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
		f.restart(t)
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
		changed := make(chan struct{})
		go func() {
			<-time.NewTimer(9950 * time.Millisecond).C
			finishTaskScope(t, f, "commit_wait")
			close(changed)
		}()
		first, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil || first.Status != "working" || rvNow().Sub(start) != 9900*time.Millisecond {
			t.Fatal("late change retained first read", first, err, rvNow().Sub(start))
		}
		<-time.NewTimer(time.Second).C
		<-changed
		next, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil || next.Status != "completed" || rvNow().Sub(start) != 10900*time.Millisecond {
			t.Fatal("next read lost late change", next, err)
		}
	})
}
