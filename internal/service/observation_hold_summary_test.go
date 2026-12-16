package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestTaskHoldSummaryKeepsLiveObservation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		tool     string
		args     any
		timedOut bool
	}{
		{"run_wait held", "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"}, false},
		{"run_wait finished", "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "finished", TimeoutS: 1}, true},
		{"commit_wait", "commit_wait", apicontract.WaitArgs{ID: runID, TimeoutS: 1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, db, _, h := realNoticeFixture(t)
			r, err := db.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			binding := nativebinding.RunBinding{RunID: r.ID, RepositoryID: r.RepositoryID, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest, Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "uid"}}
			if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: caller().Identity}, binding); err != nil {
				t.Fatal(err)
			}
			h.Actionable = true
			f.holds.setLive(runID, []model.LiveHold{{HeldNotice: h, PodName: "held-pod", State: "held"}})
			task := createObservation(t, f, tc.tool, tc.args)
			if tc.timedOut {
				f.offset.Store(int64(time.Second))
			}
			out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID))
			if out.Run == nil || out.Run.DisplayReason != "held for a fix" || len(out.Run.Steps) != 0 {
				t.Fatalf("observation summary lost its live hold: %+v", out.Run)
			}
			requireNextAdvice(t, *out.Run, "oberth log "+runID+" "+h.Step)
			if out.TimedOut != tc.timedOut {
				t.Fatalf("unexpected observation timeout: %+v", out)
			}
		})
	}
}
