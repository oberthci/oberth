package stateport

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldGapsMergeCLIAndBridge(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, reverse := range []bool{false, true} {
		bridge := model.HoldParticipant{Actor: "worker", Label: "lane", Host: "box", Session: "bridge", At: at}
		cli := model.HoldParticipant{Actor: "worker", Host: "box", At: at.Add(time.Minute)}
		var people []model.HoldParticipant
		if reverse {
			people = MergeHoldParticipant(people, cli, "exec")
			people = MergeHoldParticipant(people, bridge, "told")
		} else {
			people = MergeHoldParticipant(people, bridge, "told")
			people = MergeHoldParticipant(people, cli, "exec")
		}
		if len(people) != 1 || people[0].Label != "lane" || !people[0].Working || people[0].ToldAt == nil || !people[0].Actions["exec"].Equal(cli.At) {
			t.Fatalf("reverse=%v people=%+v", reverse, people)
		}
		another := bridge
		another.Label = "helper"
		another.Session = "other"
		people = MergeHoldParticipant(people, another, "claim")
		if len(people) != 2 {
			t.Fatal("different agents merged", people)
		}
	}
}

func TestHoldGapsToldOnlyOmitsUnknownActionTime(t *testing.T) {
	people := MergeHoldParticipant(nil, model.HoldParticipant{Actor: "reader", At: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}, "told")
	raw, err := json.Marshal(people)
	if err != nil || strings.Contains(string(raw), "0001-01-01") {
		t.Fatal(string(raw), err)
	}
}

func TestHoldGapsMinutesNotRepeated(t *testing.T) {
	f := savedStatsEvidence()
	c := f.Cycles[0]
	offer := AssistStatsAudit{At: c.StartedAt, HoldAudit: HoldAudit{Kind: "offer", NodeID: c.NodeID, PodUID: c.PodUID, HeldSince: f.Run.StartedAt.Add(30 * time.Minute), Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation}}}
	f.Audits = append(f.Audits, offer, offer)
	// The first offer receipt, rather than pickup or resume time, bounds repeated work.
	for _, outcome := range []string{"passed", "failed", "unknown"} {
		f.Cycles[0].Outcome = outcome
		counts, repos := aggregateStats(t, []AssistStatsRun{f})
		raw, _ := json.Marshal(counts)
		var got struct {
			Minutes *float64 `json:"minutes_not_repeated"`
			Samples int      `json:"minutes_not_repeated_samples"`
			Resumed int      `json:"holds_resumed"`
			Passed  int      `json:"holds_passed"`
		}
		_ = json.Unmarshal(raw, &got)
		if got.Resumed != 1 || len(repos) != 1 {
			t.Fatal(string(raw))
		}
		if outcome == "passed" {
			if got.Minutes == nil || *got.Minutes != 30 || got.Samples != 1 || got.Passed != 1 {
				t.Fatal(string(raw))
			}
		} else if got.Samples != 0 || got.Minutes != nil || got.Passed != 0 {
			t.Fatal(string(raw))
		}
	}
}

func TestHoldGapsRunCountsShareStatsRules(t *testing.T) {
	f := savedStatsEvidence()
	c := f.Cycles[0]
	for i := range 2 {
		other := c
		other.NodeID = string(rune('a' + i))
		other.PodUID = other.NodeID
		f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "offer", NodeID: other.NodeID, PodUID: other.PodUID, Cycle: &AssistCycleChange{Operation: "offer", NativeUID: other.NativeUID, Generation: 1}}})
		if i == 0 {
			other.Actor = "opener"
			other.Outcome = "expired"
			f.Cycles = append(f.Cycles, other)
		}
	}
	got, err := RunHoldCounts(t.Context(), f)
	if err != nil || got.Offered != 3 || got.Opened != 2 || got.ExecPatchOrResume != 1 || got.Resumed != 1 || got.Passed != 1 {
		t.Fatal(got, err)
	}
}

func TestHoldGapsMissingAndInconsistentMinutesStayUnknown(t *testing.T) {
	for _, kind := range []string{"missing-start", "missing-hold", "before-start", "after-pickup"} {
		t.Run(kind, func(t *testing.T) {
			f := savedStatsEvidence()
			c := f.Cycles[0]
			held := f.Run.StartedAt.Add(30 * time.Minute)
			switch kind {
			case "missing-start":
				f.Run.StartedAt = nil
			case "missing-hold":
				held = time.Time{}
			case "before-start":
				held = f.Run.StartedAt.Add(-time.Minute)
			case "after-pickup":
				held = c.StartedAt.Add(time.Minute)
			}
			f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "offer", NodeID: c.NodeID, PodUID: c.PodUID, HeldSince: held, Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation}}})
			got, _ := aggregateStats(t, []AssistStatsRun{f})
			if got.HoldsPassed != 1 || got.MinutesNotRepeated != nil || got.MinutesNotRepeatedSamples != 0 || got.MinutesNotRepeatedUnknown != 1 {
				t.Fatal(got)
			}
		})
	}
}
