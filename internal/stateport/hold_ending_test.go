package stateport

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldEndingUsesExactResumeResult(t *testing.T) {
	f := savedStatsEvidence()
	f.Run.Origin.WorkflowUID = "native"
	c := f.Cycles[0]
	f.HoldEnds = []model.HoldEnd{{HeldNotice: model.HeldNotice{
		RunID: f.Run.ID, Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation,
	}, Outcome: "resumed"}}
	for _, tc := range []struct {
		name   string
		change func(*model.AssistCycle)
	}{
		{"same generation", func(c *model.AssistCycle) { c.Outcome = "expired" }},
		{"other native binding", func(c *model.AssistCycle) { c.NativeUID = "other" }},
		{"other step", func(c *model.AssistCycle) { c.Step = "test" }},
		{"other node", func(c *model.AssistCycle) { c.NodeID = "other" }},
		{"other pod", func(c *model.AssistCycle) { c.PodUID = "other" }},
		{"other generation", func(c *model.AssistCycle) { c.Generation++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cycle := c
			cycle.Outcome = "expired"
			tc.change(&cycle)
			want := "expired"
			if tc.name == "same generation" {
				want = "resumed"
			}
			if got := f.holdEndReceipts().outcome(cycle); got != want {
				t.Fatalf("outcome = %q, want %q", got, want)
			}
		})
	}
	if got := f.holdEndReceipts().outcome(c); got != "resumed, passed" {
		t.Fatal(got)
	}
}

func TestHoldEndReceiptBoundsParticipantHistory(t *testing.T) {
	var people []model.HoldParticipant
	for i := range 96 {
		people = append(people, model.HoldParticipant{Label: fmt.Sprintf("lane-%d", i), Note: strings.Repeat("x", 80), Session: "private-session"})
	}
	record := model.HoldRecord{RefusalCount: 2, Refusals: []model.HoldRefusal{{Reason: "hold pod changed"}}}
	body, err := MarshalHoldEnd(model.HoldEnd{Outcome: "cancelled"}, record, people, time.Time{})
	if err != nil || len(body) > model.MaxEventDataBytes {
		t.Fatalf("receipt size %d: %v", len(body), err)
	}
	var end model.HoldEnd
	if err := json.Unmarshal(body, &end); err != nil {
		t.Fatal(err)
	}
	if end.RefusalCount != 2 || len(end.Participants) == 0 || len(end.Participants) >= len(people) || end.Participants[0].Label != "lane-0" || strings.Contains(string(body), "private-session") {
		t.Fatal("bounded receipt lost public history")
	}
}
