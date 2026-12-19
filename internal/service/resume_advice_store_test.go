package service_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailedRunResumeAdviceRealStore(t *testing.T) {
	t.Parallel()
	f, db, _, _ := realNoticeFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	bindDeadlineRun(t, db, r)
	steps := []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed, StartedAt: new(at().Add(-time.Minute)), FinishedAt: new(at())}}
	if err = db.SaveProgress(t.Context(), runID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	if err = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	r, err = db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	requireStoredResumeAdvice(t, f)
	fact := model.ResumeAvailability{UID: r.Origin.NativeUID(), Available: true, Until: at().Add(time.Hour)}
	if err = db.SaveProgress(t.Context(), runID, stateport.Progress{Resume: &fact}); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	requireStoredResumeAdvice(t, f)
	fact.Until = at().Add(-time.Hour)
	if err = db.SaveProgress(t.Context(), runID, stateport.Progress{Resume: &fact}); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	requireStoredResumeAdvice(t, f)
	fact.Until = at().Add(time.Hour)
	if err = db.SaveProgress(t.Context(), runID, stateport.Progress{Resume: &fact}); err != nil {
		t.Fatal(err)
	}
	for _, superseded := range []bool{false, true} {
		if superseded {
			b := batch(t)
			b.ReceiveID, b.Runs[0].Request.ReceiveID = "successor", "successor"
			id := "abcdef02000000000000000000000002"
			b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
			if _, err = db.AcceptBatch(t.Context(), b); err != nil {
				t.Fatal(err)
			}
			f.restart(t)
		}
		requireStoredResumeAdvice(t, f)
	}
}

func requireStoredResumeAdvice(t *testing.T, f *fixture) {
	t.Helper()
	// A failed-only list excludes the queued successor, but advice still
	// considers that newer run. The durable summary supplies failed counts.
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Status: stepmodel.RunFailed})
	if err != nil || len(page.Runs) != 1 || page.Runs[0].ID != runID {
		t.Fatal(page, err)
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	for i, record := range []apicontract.RunRecord{got, page.Runs[0]} {
		expected := "Hold outcome unavailable. Fix and push with -o oberth.run=1."
		if i == 1 {
			expected = "Hold outcome unavailable. Rerun for a full unassisted run."
		}
		wire, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(wire), "resume_availability") {
			t.Fatal("private observation leaked", string(wire))
		}
		var reply apicontract.RunRecord
		if err = json.Unmarshal(wire, &reply); err != nil || reply.Advisory != expected || reply.Status != stepmodel.RunFailed || reply.Failed != 1 {
			t.Fatalf("reply=%s want=%q err=%v", wire, expected, err)
		}
	}
}
