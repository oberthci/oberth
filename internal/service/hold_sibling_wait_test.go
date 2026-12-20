package service_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestSiblingHelperReceivesResumeOnDirectWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := observationHoldFixture(t)
		resumer, sibling := holdWorker(), holdWorker()
		sibling.Agent = "sibling"
		if err := resumeHoldAction(t.Context(), f, h, resumer); err != nil {
			t.Fatal(err)
		}
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
		out := readSiblingWait(t, f, resumer, q)
		if !out.TimedOut || out.HasHoldNotice() {
			t.Fatal("resumer was notified", out)
		}
		out = readSiblingWait(t, f, sibling, q)
		if out.TimedOut || len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != "resumed" || len(out.HeldNotices) != 0 {
			t.Fatal("sibling did not receive exactly one end", out)
		}
		q.AfterHolds, q.HoldEndCursor = out.AfterHolds, out.HoldEndCursor
		out = readSiblingWait(t, f, sibling, q)
		if !out.TimedOut || out.HasHoldNotice() {
			t.Fatal("sibling was notified twice", out)
		}
	})
}

func readSiblingWait(t *testing.T, f *fixture, c apicontract.Caller, q apicontract.RunWaitArgs) apicontract.WaitResult {
	t.Helper()
	call, err := f.s.PrepareRunWait(t.Context(), c, q)
	out, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSiblingHelperReceivesResumeOnTask(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	resumer, sibling := holdWorker(), holdWorker()
	sibling.Agent = "sibling"
	if err := resumeHoldAction(t.Context(), f, h, resumer); err != nil {
		t.Fatal(err)
	}
	own := readSiblingTask(t, f, resumer, "")
	if own.Status != "working" {
		t.Fatal("resumer's Task completed on its own resume", own)
	}
	next := readSiblingTask(t, f, sibling, "")
	out := observationPayload[apicontract.WaitResult](t, next)
	if out.TimedOut || len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != "resumed" || len(out.HeldNotices) != 0 {
		t.Fatal("sibling did not receive exactly one end", out)
	}
	if replay := readSiblingTask(t, f, sibling, next.TaskID); replay.Status != "working" {
		t.Fatal("sibling was notified twice", replay)
	}
	f.offset.Store(int64(2 * time.Second))
	if finished := readObservation(t, f, own.TaskID); observationPayload[apicontract.WaitResult](t, finished).HasHoldNotice() {
		t.Fatal("resumer's timed-out Task contained a hold", finished)
	}
}

func readSiblingTask(t *testing.T, f *fixture, c apicontract.Caller, after string) apicontract.Task {
	t.Helper()
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: after, TimeoutS: 1})
	task, err := f.s.CreateTask(t.Context(), c, "run_wait", raw)
	if err != nil {
		t.Fatal(err)
	}
	task, err = f.s.ReadTask(t.Context(), c, task.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	return task
}
