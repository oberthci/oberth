package contracttest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkResumeReservation(t *testing.T, f RunFixture) {
	r := assistCycleRun(t, f)
	q := cycleIntent(r, "build", 1)
	q.Cycle.Operation, q.Argv, q.TimeoutS = "reserve", nil, 0
	q.Note, q.FailedExit = "reviewed fix", new(7)
	r = writeCycle(t, f, "requester", q)
	if r.Assistance.Count != 0 || r.Assistance.StepCounts["build"] != 0 || r.Assistance.Cycles[0].Actor != "" {
		t.Fatal("reservation counted before dispatch", r.Assistance)
	}
	checkReservationBanner(t, f, q)
	q.Note, q.FailedExit = "", nil
	q.Cycle.Operation = "resume_refused"
	r = writeCycle(t, f, "requester", q)
	if r.Assistance.Count != 0 || r.Assistance.Cycles[0].Cause == "dispatch_unknown" {
		t.Fatal("refused after acceptance became an intervention", r.Assistance)
	}
	checkReservationAudit(t, f)
	q.Cycle.Operation = "resume"
	r = writeCycle(t, f, "dispatcher", q)
	if r.Assistance.Count != 1 || r.Assistance.Cycles[0].Actor != "dispatcher" || r.Assistance.Cycles[0].Cause != "" {
		t.Fatal("dispatch did not claim reservation or clear refusal", r.Assistance)
	}
}

func checkReservationBanner(t *testing.T, f RunFixture, q stateport.HoldAction) {
	t.Helper()
	_, banner, err := f.Port.(interface {
		AssistBanner(context.Context, stateport.HoldAction) (model.AssistCycle, string, error)
	}).AssistBanner(t.Context(), q)
	mustRun(t, err)
	if !strings.Contains(banner, "operator requester") || !strings.Contains(banner, "failed: exit 7") || !strings.Contains(banner, "reviewed fix") {
		t.Fatal("reservation lost pre-dispatch log metadata", banner)
	}
}

func checkReservationAudit(t *testing.T, f RunFixture) {
	t.Helper()
	found := false
	for _, row := range f.Audit(t) {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.Cycle != nil && audit.Cycle.Operation == "resume_refused" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing no-dispatch refusal audit")
	}
}
