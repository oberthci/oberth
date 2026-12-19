package stateport

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsPickupOutcomes(t *testing.T) {
	f := savedStatsEvidence()
	f.Run.Status = stepmodel.RunFailed
	f.Cycles, f.Audits = nil, nil
	for i, outcome := range []string{"", "expired", "canceled", "unknown", "expired", "canceled"} {
		c := model.AssistCycle{NodeID: "node", PodUID: "pod", NativeUID: "native", Generation: int64(i + 1), Outcome: outcome}
		a := AssistStatsAudit{HoldAudit: HoldAudit{Kind: "offer", NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation, Outcome: outcome}}}
		f.Audits = append(f.Audits, a, a) // Duplicate observations never inflate outcomes.
		if i >= 4 {
			f.Cycles = append(f.Cycles, c)
			pickup := a
			cycle := *a.Cycle
			cycle.Operation = "pickup"
			pickup.Cycle = &cycle
			f.Audits = append(f.Audits, pickup)
		}
	}
	release := f.Audits[0]
	cycle := *release.Cycle
	release.Kind, release.Cycle = "cycle", &cycle
	release.Cycle.Operation = "abandon_ack"
	f.Audits = append(f.Audits, release)
	counts, repos := aggregateStats(t, []AssistStatsRun{f})
	raw, err := json.Marshal(counts)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Picked    int                       `json:"holds_opened"`
		Unpicked  int                       `json:"holds_not_opened"`
		Cancelled int                       `json:"cancelled_while_held"`
		Reasons   []model.AssistReasonCount `json:"not_opened_reasons"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := []model.AssistReasonCount{{Reason: "cancelled", Count: 1}, {Reason: "expired", Count: 1}, {Reason: "outcome unknown", Count: 1}, {Reason: "released", Count: 1}}
	if !reflect.DeepEqual([]int{counts.HoldsOffered, counts.ExpiredHolds, got.Picked, got.Unpicked, got.Cancelled}, []int{6, 2, 2, 4, 2}) || !reflect.DeepEqual(got.Reasons, want) || len(repos) != 1 || !reflect.DeepEqual(repos[0].AssistStatsCounts, counts) {
		t.Fatal("pickup partition, terminal split or repo merge", string(raw), repos)
	}
	for _, reason := range got.Reasons {
		if len(reason.Reason) > 40 {
			t.Fatal("long reason", reason)
		}
	}
}
