package service_test

import (
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestOwnAssistedWaitDefault(t *testing.T) {
	for _, tc := range []struct {
		name, until, owner   string
		assist, commit, held bool
	}{
		{"own", "", caller().Identity, true, false, true},
		{"assist off", "", caller().Identity, false, false, false},
		{"other pusher", "", "another-pusher", true, false, false},
		{"explicit finished", "finished", caller().Identity, true, false, false},
		{"explicit held", "held", caller().Identity, true, false, true},
		{"commit wait", "", caller().Identity, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := heldFixture(t)
				r, err := f.store.Run(t.Context(), runID)
				if err != nil {
					t.Fatal(err)
				}
				r.Origin.Actor, r.Origin.AssistRequested = tc.owner, tc.assist
				f.store.native.SeedRun(r)
				q := apicontract.RunWaitArgs{ID: runID, TimeoutS: 1, Until: tc.until}
				call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
				if tc.commit {
					call, err = f.s.Service.PrepareWait(t.Context(), workerCaller(), apicontract.WaitArgs{ID: runID, TimeoutS: 1})
				}
				out, err := execute(t.Context(), call, err)
				if err != nil || out.TimedOut == tc.held || (len(out.HeldNotices) > 0) != tc.held {
					t.Fatalf("result=%+v err=%v", out, err)
				}
				if tc.held && len(out.AfterHolds) != 1 {
					t.Fatal("missing continuation", out)
				}
			})
		})
	}
}

func TestOwnAssistedWaitDefaultContinuation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		q := apicontract.RunWaitArgs{ID: runID, TimeoutS: 1}
		call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		out, err := execute(t.Context(), call, err)
		if err != nil || len(out.HeldNotices) != 1 {
			t.Fatal(out, err)
		}
		q.AfterHolds, q.HoldEndCursor = out.AfterHolds, out.HoldEndCursor
		call, err = f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		next, err := execute(t.Context(), call, err)
		if err != nil || !next.TimedOut || len(next.HeldNotices) != 0 {
			t.Fatal("default wait repeated a hold", next, err)
		}
	})
}

func TestOwnAssistedNextWait(t *testing.T) {
	for _, mode := range []string{"own", "assist off", "other pusher", "unknown owner"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunRunning)
			r.Origin.AssistRequested, r.Origin.Actor = true, caller().Identity
			if mode == "assist off" {
				r.Origin.AssistRequested = false
			}
			if mode == "other pusher" {
				r.Origin.Actor = "another-pusher"
			}
			if mode == "unknown owner" {
				r.Origin.Actor = ""
			}
			f.store.native.SeedRun(r)
			want := "oberth run wait " + runID
			if mode == "own" {
				want += " --until held"
			}
			for _, v := range readNextViews(t, f, r) {
				requireNextAdvice(t, v, want)
			}
		})
	}
}

func TestOwnAssistedTaskWaitDefault(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	result := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
	if len(result.HeldNotices) != 1 || result.TimedOut {
		t.Fatal("task missed own hold", result)
	}
	// Tasks still use their 24-hour default and their own continuation.
	row, err := db.Observation(t.Context(), caller().Identity, task.TaskID)
	if err != nil || row.Deadline.Sub(row.Created) != 24*time.Hour {
		t.Fatal(row, err)
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, AfterTask: task.TaskID})
	if got := readObservation(t, f, next.TaskID); got.Status != "working" {
		t.Fatal("task repeated hold", got)
	}
}

func TestOwnBlockingDefaultTimeoutComposed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		r := f.seed(stepmodel.RunRunning)
		r.Origin.AssistRequested = true
		f.store.native.SeedRun(r)
		who := workerCaller()
		who.CredentialID = "blocking-proof"
		server := serviceHTTPServer(t, f, apifake.NewAuth(who))
		start := time.Now() //nolint:forbidigo // synctest owns this clock.
		w := scopedMCPRequest(server, "run_wait", `{"id":"`+runID+`"}`)
		elapsed := time.Since(start) //nolint:forbidigo // synctest owns this clock.
		if elapsed != 240*time.Second || w.Code != 200 || !strings.Contains(w.Body.String(), `"timed_out":true`) || !strings.Contains(w.Body.String(), "server wait limit reached; call again") {
			t.Fatal("blocking wait missed its limit", elapsed, w.Code, w.Body.String())
		}
	})
}
