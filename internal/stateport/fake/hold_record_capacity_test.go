package fake

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldRecordStreamsBusyGeneration(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return at })
	q := stateport.HoldAction{RunID: "run", NodeID: "node", PodUID: "pod", Cycle: &stateport.AssistCycleChange{NativeUID: "native", Generation: 1, Operation: "exec"}}
	for i := range 4097 {
		f.data.appendAudit(model.AuditAction{Actor: "repairer", Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(q.Audit(""))})
		if i >= 4095 {
			record, err := f.HoldRecord(t.Context(), q)
			if err != nil || record.ExecCount != i+1 {
				t.Fatal(record, err)
			}
		}
	}
	q.Cycle.Generation++
	record, err := f.HoldRecord(t.Context(), q)
	if err != nil || record.ExecCount != 0 {
		t.Fatal("generation leaked", record, err)
	}
}

func TestFakeWaitDeliveryKeepsDistinctClients(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return at })
	a := stateport.Action{Actor: "operator"}
	q := stateport.HoldAction{RunID: "run", NodeID: "node", PodUID: "pod", Delivery: "wait",
		Cycle:       &stateport.AssistCycleChange{NativeUID: "native", Generation: 1, Operation: "told"},
		Participant: &model.HoldParticipant{Actor: a.Actor, Label: "repair", At: at}}
	for _, client := range []string{"", "", "first-client", "second-client", "second-client"} {
		q.Participant.ClientName = client
		if err := f.TellHold(t.Context(), a, q); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(f.Audits()); got != 3 {
		t.Fatal("unnamed client and two named clients should have one receipt each", got)
	}
}

func TestFakeFoldedRefusalsKeepBoundSubmissions(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return at })
	r := stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: "origin/team/repo", CreatedAt: at.Add(-time.Hour)},
		Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	f.SeedRun(r)
	a := stateport.Action{Actor: "operator"}
	c := &stateport.AssistCycleChange{NativeUID: "native", Generation: 1, Operation: "offer"}
	f.data.appendAudit(model.AuditAction{Action: "run.assist", ResourceType: "run", ResourceID: r.ID,
		Details: jsonValue(stateport.HoldAudit{Kind: "offer", Step: "build", NodeID: "node", PodUID: "pod", Cycle: c})})
	q := stateport.HoldRefusal{RunID: r.ID, Step: "build", Reason: "hold changed", NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: 1,
		Participant: &model.HoldParticipant{Actor: a.Actor, Label: "first", At: at}}
	for i, label := range []string{"first", "first", "second", "second", "second", "second"} {
		q.Resume, q.Participant.Label = i != 0, label
		if i >= 4 {
			q.Participant.ClientName = "other-client"
		}
		if err := f.RefuseHold(t.Context(), a, q); err != nil {
			t.Fatal(err)
		}
	}
	out, err := f.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt, Until: at.Add(time.Minute), RunID: r.ID})
	if err != nil || len(out.Totals.Agents) != 2 || out.Totals.HoldsWithPatchOrResume != 1 || out.Totals.RefusalCount != 1 || len(f.Audits()) != 5 {
		t.Fatal("folded reasons lost or duplicated submissions", out.Totals, err)
	}
}

func TestFakeChannelReplyAndAcknowledgmentAreDistinct(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return at })
	a := stateport.Action{Actor: "operator"}
	q := stateport.HoldAction{RunID: "run", NodeID: "node", PodUID: "pod",
		Cycle:       &stateport.AssistCycleChange{NativeUID: "native", Generation: 1, Operation: "told"},
		Participant: &model.HoldParticipant{Actor: a.Actor, Label: "repair", At: at, ToldVia: []string{"channel"}}}
	for _, delivery := range []string{"notice", "channel", "notice", "channel"} {
		q.Delivery = delivery
		if err := f.TellHold(t.Context(), a, q); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(f.Audits()); got != 2 {
		t.Fatal("notice and acknowledgment must each be retained once", got)
	}
	q.Delivery = "wait"
	if err := f.TellHold(t.Context(), a, q); err == nil {
		t.Fatal("accepted unrelated wait delivery for channel reply")
	}
}
