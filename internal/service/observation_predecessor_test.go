package service_test

import (
	"crypto/rand"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRV1PredecessorDoesNotRevealForeignOwnerExistence(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID, Until: "held"})
	foreign, err := f.s.CreateTask(t.Context(), adminCaller(), "run_wait", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ReadTask(t.Context(), adminCaller(), foreign.TaskID, false); err != nil {
		t.Fatal(err)
	}
	var first *apicontract.WaitResult
	var refusal string
	for _, id := range []string{foreign.TaskID, rand.Text()} {
		_, err := db.PredecessorObservation(t.Context(), workerCaller().Actor.Identity, id)
		requireCode(t, err, publicerr.NotFound)
		if refusal != "" && refusal != err.Error() {
			t.Fatal("foreign and absent predecessor refusals differ")
		}
		refusal = err.Error()
		next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: id})
		out := withoutOwnTaskNext(t, observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID)), next.TaskID)
		if !out.SnapshotNeeded || len(out.HeldNotices) != 1 {
			t.Fatal("continuation imported foreign delivery state or certified completeness", out)
		}
		if first != nil && !reflect.DeepEqual(*first, out) {
			t.Fatal("foreign predecessor existence changes the continuation", *first, out)
		}
		first = &out
	}
}

// Each Task names itself as the next continuation; the rest must not differ.
func withoutOwnTaskNext(t *testing.T, out apicontract.WaitResult, taskID string) apicontract.WaitResult {
	t.Helper()
	if out.Run == nil || out.Run.Next == nil || out.Run.Next.Arguments["after_task"] != taskID {
		t.Fatal("continuation does not name its own Task", out.Run)
	}
	out.Run.Next = nil
	return out
}

func TestPredecessorStillRefusesSameOwnerWrongRun(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	old := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	row, err := db.PredecessorObservation(t.Context(), workerCaller().Actor.Identity, old.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	row.ID, row.Target = rand.Text(), strings.Repeat("e", 32)
	if err := db.InsertObservation(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: row.ID})
	_, err = f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
	requireCode(t, err, publicerr.InvalidInput)
}
