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
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestTaskWaitCancellationAndAuthority(t *testing.T) {
	for _, mode := range []string{"request", "task", "authority", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkTaskWaitCancellation(t, mode)
			})
		})
	}
}

func TestTaskWaitDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, _, _ := realNoticeFixture(t)
		now := time.Now //nolint:forbidigo // synctest supplies the clock.
		start := now()
		f.c.Now = func() time.Time { return at().Add(now().Sub(start)) }
		f.restart(t)
		task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 1})
		out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if out.Status != "working" || now().Sub(start) != 9900*time.Millisecond {
			t.Fatal("quiet request did not return its first snapshot", out)
		}
		out, err = f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false)
		if err != nil {
			t.Fatal(err)
		}
		if !observationPayload[apicontract.WaitResult](t, out).TimedOut {
			t.Fatal("lost task deadline", out)
		}
	})
}

func checkTaskWaitCancellation(t *testing.T, mode string) {
	t.Helper()
	f, db, _, _ := realNoticeFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		out, err := f.s.WaitTask(ctx, workerCaller(), task.TaskID)
		if mode == "task" && out.Status != "cancelled" {
			t.Error("cancellation was not delivered", out)
		}
		done <- err
	}()
	synctest.Wait()
	select {
	case <-done:
		t.Fatal("working task did not wait")
	default:
	}
	interruptTaskWait(t, f, mode, taskWaitInterruption{cancel, task.TaskID})
	synctest.Wait()
	select {
	case err := <-done:
		if (err == nil) != (mode == "task") {
			t.Fatal("wrong wait result", err)
		}
	default:
		t.Fatal("wait retained after cancellation or authority loss")
	}
	row, err := db.Observation(t.Context(), caller().Identity, task.TaskID)
	if err != nil || mode != "task" && row.Status != "working" {
		t.Fatal("request changed durable task", err, row.Status)
	}
}

func interruptTaskWait(t *testing.T, f *fixture, mode string, stop taskWaitInterruption) {
	t.Helper()
	switch mode {
	case "request":
		stop.cancel()
	case "task":
		if _, err := f.s.ReadTask(t.Context(), workerCaller(), stop.id, true); err != nil {
			t.Fatal(err)
		}
	case "authority":
		f.store.mu.Lock()
		delete(f.store.Actors, caller().Fingerprint)
		f.store.mu.Unlock()
		if err := f.c.Events.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID}, Dedupe: "authority-wake"}}); err != nil {
			t.Fatal(err)
		}
	case "shutdown":
		if err := f.s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

type taskWaitInterruption struct {
	cancel context.CancelFunc
	id     string
}

func TestTaskWaitEventAndPromotionScopes(t *testing.T) {
	for _, tool := range []string{"events_wait", "promote_status", "commit_wait"} {
		t.Run(tool, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTaskWaitScope(t, tool) })
		})
	}
}

func checkTaskWaitScope(t *testing.T, tool string) {
	t.Helper()
	f, db, _, _ := realNoticeFixture(t)
	var args any = apicontract.WaitArgs{ID: runID}
	if tool == "events_wait" {
		args = apicontract.EventsWaitArgs{RunIDs: []string{runID}, Kinds: []string{"run.held"}}
	}
	if tool == "promote_status" {
		p := model.Promotion{ID: "observed-promotion", Repo: repository, Actor: caller().Identity, Caller: caller(), ResultSHA: head}
		if err := db.PreparePromotion(t.Context(), stateport.Action{Actor: caller().Identity}, p); err != nil {
			t.Fatal(err)
		}
		args = apicontract.PromoteStatusArgs{ID: p.ID}
	}
	task := createObservation(t, f, tool, args)
	done := make(chan apicontract.Task, 1)
	go func() {
		out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	synctest.Wait()
	select {
	case <-done:
		t.Fatal("task returned before a matching fact")
	default:
	}
	if err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: "unrelated"}, Dedupe: "unrelated"}}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	select {
	case <-done:
		t.Fatal("unrelated run completed task")
	default:
	}
	finishTaskScope(t, f, tool)
	synctest.Wait()
	select {
	case out := <-done:
		if out.Status != "completed" {
			t.Fatal("matching fact did not complete task", out)
		}
	default:
		t.Fatal("matching fact did not wake task")
	}
}

func finishTaskScope(t *testing.T, f *fixture, tool string) {
	t.Helper()
	if tool == "promote_status" {
		a := stateport.Action{Actor: caller().Identity, Events: []stateport.EventWrite{{Event: model.AgentEvent{Kind: "promotion.finished", Repo: repository, PromotionID: "observed-promotion"}, Dedupe: "promotion-finished"}}}
		if err := f.c.Promotions.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: "observed-promotion", Revision: 1, Status: model.PromotionFailed}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if tool == "events_wait" {
		if err := f.c.Events.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.held", Repo: repository, RunID: runID}, Dedupe: "held"}}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
}
