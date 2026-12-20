package service_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestHelpersReceiveResumeResultOnceOnDirectWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := observationHoldFixture(t)
		resumer, sibling := holdWorker(), holdWorker()
		sibling.Agent = "sibling"
		if err := resumeHoldAction(t.Context(), f, h, resumer); err != nil {
			t.Fatal(err)
		}
		observeResult(t, f, h, "passed")
		for _, c := range []apicontract.Caller{resumer, sibling} {
			q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
			out := readSiblingWait(t, f, c, q)
			requireOneHoldEnd(t, out, "resumed, passed")
			q.AfterHolds, q.HoldEndCursor = out.AfterHolds, out.HoldEndCursor
			if out = readSiblingWait(t, f, c, q); !out.TimedOut || out.HasHoldNotice() {
				t.Fatal("helper was notified twice", out)
			}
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

func TestHelpersReceiveResumeResultOnceOnTask(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	resumer, sibling := holdWorker(), holdWorker()
	sibling.Agent = "sibling"
	if err := resumeHoldAction(t.Context(), f, h, resumer); err != nil {
		t.Fatal(err)
	}
	observeResult(t, f, h, "passed")
	for _, c := range []apicontract.Caller{resumer, sibling} {
		next := readSiblingTask(t, f, c, "")
		requireOneHoldEnd(t, observationPayload[apicontract.WaitResult](t, next), "resumed, passed")
		if replay := readSiblingTask(t, f, c, next.TaskID); replay.Status != "working" {
			t.Fatal("helper was notified twice", replay)
		}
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
