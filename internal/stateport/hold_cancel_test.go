package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestCancelHoldSnapshotRetainsLatestIdentity(t *testing.T) {
	var snapshot CancelHoldSnapshot
	for generation := int64(1); generation <= 4096; generation++ {
		c := model.AssistCycle{NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: generation, Outcome: "open"}
		snapshot.AddCycle(c)
		snapshot.AddCycle(model.AssistCycle{NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: generation - 1, Outcome: "expired"})
	}
	if len(snapshot.holds) != 1 {
		t.Fatal("snapshot retained historical generations", len(snapshot.holds))
	}
	got, err := snapshot.Holds(t.Context())
	if err != nil || len(got) != 1 || got[0].Cycle.Generation != 4096 {
		t.Fatal("older cycle replaced current open hold", got, err)
	}
}

func TestCancelHoldOffersIdentityAndClosure(t *testing.T) {
	for _, operation := range []string{"exec", "resume", "abandon", "abandon_ack"} {
		t.Run(operation, func(t *testing.T) {
			f := AssistStatsRun{}
			f.Run.Origin.WorkflowUID = "native"
			for _, generation := range []int64{2, 1} { // Input ordering carries no meaning.
				f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "offer", NodeID: "node", PodUID: "pod", Cycle: &AssistCycleChange{Operation: "offer", NativeUID: "native", Generation: generation}}})
			}
			f.Cycles = []model.AssistCycle{{NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: 1, Outcome: "expired"}}
			for _, identity := range []AssistCycleChange{
				{NativeUID: "native", Generation: 1},
				{NativeUID: "other", Generation: 2},
			} {
				identity.Operation = operation
				f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "cycle", NodeID: "node", PodUID: "pod", Cycle: &identity}})
			}
			got, err := cancelSnapshotForTest(f).Holds(t.Context())
			if err != nil || len(got) != 1 || got[0].Cycle.Generation != 2 || got[0].Cycle.NativeUID != "native" {
				t.Fatal("other identity or older generation closed latest hold", got, err)
			}
			f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "cycle", NodeID: "node", PodUID: "pod", Cycle: &AssistCycleChange{Operation: operation, NativeUID: "native", Generation: 2}}})
			got, err = cancelSnapshotForTest(f).Holds(t.Context())
			want := 0
			if operation == "exec" || operation == "abandon" {
				want = 1
			}
			if err != nil || len(got) != want {
				t.Fatal("inspection or release changed cancellation eligibility", got, err)
			}
		})
	}
}

func cancelSnapshotForTest(f AssistStatsRun) *CancelHoldSnapshot {
	var snapshot CancelHoldSnapshot
	for _, a := range f.Audits {
		snapshot.AddAudit(a.HoldAudit, f.Run.Origin.NativeUID())
	}
	for _, c := range f.Cycles {
		snapshot.AddCycle(c)
	}
	for _, a := range f.Audits {
		snapshot.Close(a.HoldAudit)
	}
	return &snapshot
}
