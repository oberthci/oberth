package service_test

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestTaskWaitRechecksPendingHold(t *testing.T) {
	for _, until := range []string{"held", "any"} {
		for _, reason := range []string{"starting", "run is still finishing"} {
			t.Run(until+"/"+reason, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { checkTaskWaitRecovery(t, until, reason) })
			})
		}
	}
}

func checkTaskWaitRecovery(t *testing.T, until, reason string) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	start := rvNow()
	f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
	f.restart(t)
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, first.TaskID), h.HeldNotice)
	h.Actionable, h.Reason = false, reason
	f.holds.setLive(runID, []model.LiveHold{h})
	args := apicontract.RunWaitArgs{ID: runID, Until: until, TimeoutS: 30}
	if until == "held" {
		args.AfterTask = first.TaskID
	}
	task := createObservation(t, f, "run_wait", args)
	done := make(chan apicontract.Task, 1)
	go func() {
		out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	synctest.Wait()
	<-time.NewTimer(2500 * time.Millisecond).C
	synctest.Wait()
	if len(done) != 0 {
		t.Fatal("pending hold ended the wait")
	}
	recovered := rvNow()
	h.Actionable, h.Reason = true, ""
	f.holds.setLive(runID, []model.LiveHold{h})
	out := <-done
	if out.Status != "completed" || rvNow().Sub(recovered) > time.Second {
		t.Fatal("recovery delivery was late", out.Status, rvNow().Sub(recovered))
	}
	if until == "held" {
		requireObservationHold(t, out, h.HeldNotice)
		requireObservationDeliveries(t, db, task.TaskID, 1)
		next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
		if got, err := f.s.WaitTask(t.Context(), workerCaller(), next.TaskID); err != nil || got.Status != "working" {
			t.Fatal("recovered hold repeated", got, err)
		}
	}
}

func TestTaskWaitWithoutPendingHoldDoesNotPoll(t *testing.T) {
	for _, mode := range []string{"no hold", "any", "delivered", "refused", "disappeared", "finished"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTaskWaitNoPolling(t, mode) })
		})
	}
}

func checkTaskWaitNoPolling(t *testing.T, mode string) {
	t.Helper()
	f, _, h := observationHoldFixture(t)
	start := rvNow()
	f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
	f.restart(t)
	task, h := taskQuietWait(t, f, h, mode)
	var reads atomic.Int64
	var disappeared atomic.Bool
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		reads.Add(1)
		if mode == "no hold" || mode == "any" || mode == "disappeared" && disappeared.Load() {
			return nil, nil
		}
		return []model.LiveHold{h}, nil
	}
	done := make(chan apicontract.Task, 1)
	go func() {
		out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	synctest.Wait()
	if mode == "disappeared" {
		disappeared.Store(true)
		<-time.NewTimer(time.Second).C
		synctest.Wait()
	}
	before, holdReads := f.store.Calls(), reads.Load()
	out := <-done
	if out.Status != "working" || rvNow().Sub(start) != 9*time.Second || reads.Load() != holdReads || !reflect.DeepEqual(before, f.store.Calls()) {
		t.Fatal("quiet wait added reads or ended early", out.Status, before, f.store.Calls(), holdReads, reads.Load())
	}
	t.Logf("quiet request: additional store and hold reads=0; initial hold reads=%d", holdReads)
}

func taskQuietWait(t *testing.T, f *fixture, h model.LiveHold, mode string) (apicontract.Task, model.LiveHold) {
	t.Helper()
	args := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 60}
	switch mode {
	case "no hold", "any":
		f.holds.setLive(runID, nil)
		if mode == "any" {
			args.Until = "any"
		}
	case "refused":
		h.Actionable, h.Reason = false, "native deadline too soon"
		f.holds.setLive(runID, []model.LiveHold{h})
	case "disappeared", "finished":
		h.Actionable, h.Reason = false, "starting"
		f.holds.setLive(runID, []model.LiveHold{h})
		args.Until = "any"
		if mode == "finished" {
			args.Until = "finished"
		}
	}
	if mode == "delivered" || mode == "refused" {
		return taskQuietContinuation(t, f, args, h), h
	}
	return createObservation(t, f, "run_wait", args), h
}

func taskQuietContinuation(t *testing.T, f *fixture, args apicontract.RunWaitArgs, h model.LiveHold) apicontract.Task {
	t.Helper()
	task := createObservation(t, f, "run_wait", args)
	out, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	requireObservationHold(t, out, h.HeldNotice)
	result := observationPayload[apicontract.WaitResult](t, out)
	if !h.Actionable && (result.Run == nil || result.Run.DisplayReason != h.Reason) {
		t.Fatal("lasting refusal lost reason", result)
	}
	args.AfterTask = task.TaskID
	return createObservation(t, f, "run_wait", args)
}

func TestTaskWaitDeadlineThroughBridge(t *testing.T) {
	for _, seconds := range []int{2, 3, 5, 8} {
		t.Run(fmt.Sprint(seconds), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, _, _ := realNoticeFixture(t)
				start := rvNow()
				since := func() time.Duration { return rvNow().Sub(start) }
				f.c.Now = func() time.Time { return at().Add(since()) }
				f.restart(t)
				task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: seconds})
				who := workerCaller()
				who.CredentialID = "deadline-observer"
				server := serviceHTTPServer(t, f, apifake.NewAuth(who))
				requests := 0
				rt, _ := latencyExchange(t, server.Handler(), latencyTrace{since, &requests})
				exchange := latencyBridge(t, rt, f.c.Now)
				out := round3Reply(t, exchange(rvTaskWire("tasks/get", map[string]any{"taskId": task.TaskID})))
				if out.Status != "completed" || since() != time.Duration(seconds)*time.Second || !observationPayload[apicontract.WaitResult](t, out).TimedOut {
					t.Fatal("bridge missed wait deadline", out, since())
				}
			})
		})
	}
}
