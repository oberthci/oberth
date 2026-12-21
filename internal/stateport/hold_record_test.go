package stateport

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldRecordSixteenDecemberCounts(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles, f.Audits = nil, nil
	// Synthetic actions pin the exec, sealed-patch or resume definition.
	// Repeated actions count once for each hold; identities are invented.
	actions := [][]string{
		{"pickup", "exec"},
		{"pickup", "checkpoint"},
		{"pickup", "resume"},
		{"pickup", "exec", "checkpoint"},
		{"pickup", "exec", "resume"},
		{"pickup", "checkpoint", "resume"},
		{"pickup", "exec", "checkpoint", "resume"},
		{"pickup", "exec", "exec"},
		{"pickup", "checkpoint", "checkpoint"},
		{"pickup", "resume", "resume"},
		{"pickup", "exec", "checkpoint", "resume", "exec"},
		// Execs remain attempts when the hold is later released.
		{"pickup", "exec", "abandon"},
		{"pickup", "exec", "exec", "abandon"},
		{"pickup", "claim", "exec", "abandon"},
		{"pickup"},
		{"pickup", "claim"},
		{"pickup", "abandon"},
		nil, // One hold was never opened.
	}
	for i, ops := range actions {
		c := model.AssistCycle{NodeID: fmt.Sprint("step-", i), PodUID: "pod", NativeUID: "native", Generation: 1, Outcome: "expired", Cause: "native deadline"}
		if len(ops) == 0 {
			c.Cause = "notice window"
		}
		f.Cycles = append(f.Cycles, c)
		ops = append([]string{"offer"}, ops...)
		for _, op := range ops {
			change := &AssistCycleChange{Operation: op, NativeUID: c.NativeUID, Generation: 1}
			if op == "checkpoint" {
				change.Patch = &model.AssistPatch{State: "sealed"}
			}
			a := AssistStatsAudit{HoldAudit: HoldAudit{NodeID: c.NodeID, PodUID: c.PodUID, Cycle: change}}
			f.Audits = append(f.Audits, a, a)
		}
	}
	counts, repos := aggregateStats(t, []AssistStatsRun{f})
	raw, err := json.Marshal(counts)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Attempts int                       `json:"holds_with_exec_patch_or_resume"`
		OpenOnly int                       `json:"holds_only_opened"`
		Reasons  []model.AssistReasonCount `json:"expired_hold_reasons"`
	}
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual([]int{counts.HoldsOpened, got.Attempts, got.OpenOnly, len(got.Reasons), len(repos)}, []int{17, 14, 3, 2, 1}) {
		t.Fatalf("counts=%s", raw)
	}
}

func TestHoldRecordFirstTimesByAction(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	var people []model.HoldParticipant
	for _, op := range []string{"pickup", "claim", "exec", "checkpoint", "resume", "abandon", "abandon_ack"} {
		for _, offset := range []time.Duration{time.Minute, 0, 2 * time.Minute} {
			people = MergeHoldParticipant(people, model.HoldParticipant{Actor: "worker", Label: "lane", At: at.Add(offset)}, op)
		}
	}
	if len(people) != 1 || len(people[0].Actions) != 6 {
		t.Fatal(people)
	}
	for _, first := range people[0].Actions {
		if !first.Equal(at) {
			t.Fatal(people)
		}
	}
}

func TestPatchOnlyRefusalRecordFromAudit(t *testing.T) {
	var audit HoldAudit
	if err := json.Unmarshal([]byte(`{"patch_only":true,"RefusalReason":"patch-only hold: exec disabled"}`), &audit); err != nil {
		t.Fatal(err)
	}
	var record model.HoldRecord
	ObserveHoldRecord(&record, audit, time.Unix(1, 0), "operator")
	if len(record.Refusals) != 1 || !record.Refusals[0].PatchOnly {
		t.Fatal("patch-only capability lost", record.Refusals)
	}
}
