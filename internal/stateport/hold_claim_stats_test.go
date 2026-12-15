package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldClaimStatsCompareOnlyRecordedEnds(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, op := range []string{"resumed", "released", "expired"} {
		t.Run(op, func(t *testing.T) {
			a := newAssistAccumulator()
			claim := AssistStatsAudit{At: at, HoldAudit: HoldAudit{NodeID: "node", PodUID: "pod", Cycle: &AssistCycleChange{Operation: "claim", Generation: 1, NativeUID: "native"}, Participant: &model.HoldParticipant{Actor: "agent", Session: "one", At: at, ExpectedAt: new(at.Add(time.Minute))}}}
			end := model.HoldEnd{HeldNotice: model.HeldNotice{NodeID: "node", PodUID: "pod", Generation: 1}, At: at.Add(2 * time.Minute), Outcome: op}
			a.holdClaims(AssistStatsRun{Audits: []AssistStatsAudit{claim}})
			if a.counts.HoldClaims != 1 || a.counts.HoldsEndedOverExpected != 0 {
				t.Fatal(a.counts)
			}
			second := claim
			second.Participant = &model.HoldParticipant{Actor: "helper", Session: "two", At: at, ExpectedAt: new(at.Add(time.Minute))}
			a = newAssistAccumulator()
			a.holdClaims(AssistStatsRun{Audits: []AssistStatsAudit{claim, second}, HoldEnds: []model.HoldEnd{end, end}})
			if a.counts.HoldClaims != 2 || a.counts.HoldsEndedOverExpected != 1 {
				t.Fatal(a.counts)
			}
			end.At = at.Add(time.Minute)
			a = newAssistAccumulator()
			a.holdClaims(AssistStatsRun{Audits: []AssistStatsAudit{claim}, HoldEnds: []model.HoldEnd{end}})
			if a.counts.HoldsEndedOverExpected != 0 {
				t.Fatal("equal estimate counted overdue")
			}
		})
	}
}
