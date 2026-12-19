package fake

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAbandonStatsKeepAuditIdentity(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return at })
	r := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: "origin/team/repo", CreatedAt: at.Add(-time.Hour)}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	f.SeedRun(r)
	q := stateport.HoldAction{NodeID: "build", PodUID: "pod", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: "native", Generation: 1}}
	for _, category := range []string{"logs", "infra"} {
		q.Category = category
		f.data.appendAudit(model.AuditAction{Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(q.Audit(""))})
	}
	q.Cycle.Operation, q.Category = "abandon_ack", ""
	f.data.appendAudit(model.AuditAction{Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(q.Audit(""))})
	slices.Reverse(f.data.audits)
	got, err := f.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: at.Add(-24 * time.Hour), Until: at})
	if err != nil {
		t.Fatal(err)
	}
	want := []model.AssistReasonCount{{Reason: "logs", Count: 1}}
	if got.Totals.ReleasedHolds != 1 || !reflect.DeepEqual(got.Totals.AbandonReasons, want) {
		t.Fatal("first audit identity was not loaded", got)
	}
}
